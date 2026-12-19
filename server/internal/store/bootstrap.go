package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/password"
)

// Initial master data that every installation needs.
// The admin user's initial password comes from the configuration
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

// Bootstrap creates the WEB device type, the ADMIN role and the admin user if
// they are missing. Existing documents are never changed, so edits by an
// administrator (a new password, extra roles …) are kept.
//
// adminPassword is used only when the admin user has to be created.
func Bootstrap(ctx context.Context, db *mongo.Database, adminPassword string) (BootstrapResult, error) {
	var res BootstrapResult
	now := time.Now().UTC()
	standard := func(fields ...bson.E) bson.D {
		return append(bson.D{e("createdAt", now), e("updatedAt", now), e("version", 1)}, fields...)
	}

	steps := []struct {
		coll   string
		filter bson.D
		label  string
		doc    func() (bson.D, error)
	}{
		{CollDeviceType, bson.D{e("code", WebDeviceType)}, "base.devicetype " + WebDeviceType, func() (bson.D, error) {
			return standard(
				e("code", WebDeviceType),
				e("name", "Web"),
				e("description", "Web client: browser on desktop, tablet or handheld; carries no load"),
				e("active", true),
			), nil
		}},
		{CollRole, bson.D{e("code", AdminRole)}, "base.role " + AdminRole, func() (bson.D, error) {
			return standard(
				e("code", AdminRole),
				e("name", "Administrator"),
				e("description", "Full access (created by YaWMS at first start)"),
				e("permissions", bson.A{"*"}),
				e("allowedDeviceTypes", bson.A{WebDeviceType}),
			), nil
		}},
		{CollUser, bson.D{e("username", AdminUsername)}, "base.user " + AdminUsername, func() (bson.D, error) {
			hash, err := password.Hash(adminPassword)
			if err != nil {
				return nil, fmt.Errorf("hash admin password: %w", err)
			}
			return standard(
				e("username", AdminUsername),
				e("displayName", "Administrator"),
				e("passwordHash", hash),
				e("mustChangePassword", true),
				e("roles", bson.A{AdminRole}),
				e("active", true),
			), nil
		}},
	}

	for _, s := range steps {
		created, err := insertIfMissing(ctx, db.Collection(s.coll), s.filter, s.doc)
		if err != nil {
			return res, fmt.Errorf("bootstrap %s: %w", s.label, err)
		}
		if created {
			res.Created = append(res.Created, s.label)
		}
	}

	var admin struct {
		PasswordHash string `bson:"passwordHash"`
	}
	err := db.Collection(CollUser).FindOne(ctx, bson.D{e("username", AdminUsername)},
		options.FindOne().SetProjection(bson.D{e("passwordHash", 1)})).Decode(&admin)
	if err != nil {
		return res, fmt.Errorf("read admin user: %w", err)
	}
	if res.AdminHasInitialPassword, err = password.Verify(adminPassword, admin.PasswordHash); err != nil {
		return res, fmt.Errorf("check admin password: %w", err)
	}
	return res, nil
}

// insertIfMissing inserts the document from doc unless one matching filter
// exists. doc is called only when needed, so the costly password hash is not
// computed on every start. A concurrent insert of the same document is not
// an error: the unique index decides the winner.
func insertIfMissing(ctx context.Context, coll *mongo.Collection, filter bson.D, doc func() (bson.D, error)) (bool, error) {
	n, err := coll.CountDocuments(ctx, filter, options.Count().SetLimit(1))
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
	if _, err := coll.InsertOne(ctx, d); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return false, nil
		}
		var we mongo.WriteException
		if errors.As(err, &we) {
			return false, fmt.Errorf("insert rejected by validator or index: %w", err)
		}
		return false, err
	}
	return true, nil
}
