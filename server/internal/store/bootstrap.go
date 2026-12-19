package store

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/password"
)

// Initial master data that every installation needs. The admin user's
// initial password comes from the configuration
// (config.DefaultAdminInitialPassword unless overridden).
const (
	WebDeviceType = "WEB"
	AdminRole     = "ADMIN"
	AdminUsername = "admin"
)

// BootstrapResult reports what Bootstrap did.
type BootstrapResult struct {
	Created []string // e.g. "base.role ADMIN"
	// AdminHasInitialPassword is true while the admin user still has the
	// initial password, which is publicly known when it is the default.
	AdminHasInitialPassword bool
}

// Bootstrap creates the documents every installation needs, if they are
// missing: the system configuration, the WEB device type, the ADMIN role and
// the admin user. Existing documents are never changed, so an
// administrator's edits (a new password, extra roles …) are kept. All
// inserts are versioned, so each new document gets a "create" history entry.
//
// adminPassword is used only when the admin user has to be created.
func Bootstrap(ctx context.Context, s *Store, adminPassword string) (BootstrapResult, error) {
	var res BootstrapResult

	steps := []struct {
		coll   string
		filter bson.D
		label  string
		doc    func() (bson.D, error)
	}{
		{CollConfig, bson.D{e("_id", SystemConfigID)}, "base.config " + SystemConfigID, func() (bson.D, error) {
			return bson.D{
				e("_id", SystemConfigID),
				e("purgeAllowed", false), // a database becomes purgeable only through a deliberate change
				e("maxChildren", bson.D{
					e("dad", DefaultMaxChildrenDad),
					e("mum", DefaultMaxChildrenMum),
				}),
			}, nil
		}},
		{CollDeviceType, bson.D{e("code", WebDeviceType)}, "base.devicetype " + WebDeviceType, func() (bson.D, error) {
			return bson.D{
				e("code", WebDeviceType),
				e("name", "Web"),
				e("description", "Web client: browser on desktop, tablet or handheld; carries no load"),
				e("active", true),
			}, nil
		}},
		{CollRole, bson.D{e("code", AdminRole)}, "base.role " + AdminRole, func() (bson.D, error) {
			return bson.D{
				e("code", AdminRole),
				e("name", "Administrator"),
				e("description", "Full access (created by YaWMS at first start)"),
				e("permissions", bson.A{"*"}),
				e("allowedDeviceTypes", bson.A{WebDeviceType}),
			}, nil
		}},
		{CollUser, bson.D{e("username", AdminUsername)}, "base.user " + AdminUsername, func() (bson.D, error) {
			hash, err := password.Hash(adminPassword)
			if err != nil {
				return nil, fmt.Errorf("hash admin password: %w", err)
			}
			return bson.D{
				e("username", AdminUsername),
				e("displayName", "Administrator"),
				e("passwordHash", hash),
				e("mustChangePassword", true),
				e("roles", bson.A{AdminRole}),
				e("active", true),
			}, nil
		}},
	}

	for _, st := range steps {
		created, err := s.insertIfMissing(ctx, st.coll, st.filter, st.doc)
		if err != nil {
			return res, fmt.Errorf("bootstrap %s: %w", st.label, err)
		}
		if created {
			res.Created = append(res.Created, st.label)
		}
	}

	var admin struct {
		PasswordHash string `bson:"passwordHash"`
	}
	err := s.db.Collection(CollUser).FindOne(ctx, bson.D{e("username", AdminUsername)},
		options.FindOne().SetProjection(bson.D{e("passwordHash", 1)})).Decode(&admin)
	if err != nil {
		return res, fmt.Errorf("read admin user: %w", err)
	}
	if res.AdminHasInitialPassword, err = password.Verify(adminPassword, admin.PasswordHash); err != nil {
		return res, fmt.Errorf("check admin password: %w", err)
	}
	return res, nil
}

// insertIfMissing inserts (versioned) the document from doc unless one
// matching filter exists. doc is called only when needed, so the costly
// password hash is not computed on every start. A concurrent insert of the
// same document is not an error: the unique index decides the winner.
func (s *Store) insertIfMissing(ctx context.Context, coll string, filter bson.D, doc func() (bson.D, error)) (bool, error) {
	n, err := s.db.Collection(coll).CountDocuments(ctx, filter, options.Count().SetLimit(1))
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	d, err := doc()
	if err != nil {
		return false, err
	}
	if _, err := s.InsertVersioned(ctx, coll, d, ActorDad); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
