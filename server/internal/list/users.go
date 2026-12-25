package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// What the lists of users and roles need beyond their fields.

// newUserPassword gives a new user a temporary password, shown once to who
// created the user; the user must change it at the first login.
func newUserPassword() (bson.D, string, error) {
	code, set, err := store.TemporaryPassword()
	return set, code, err
}

// setTemporaryPassword is the action "Set password" of base.user.
func setTemporaryPassword(ctx context.Context, en *Engine, id bson.ObjectID, version int64, _ json.RawMessage, actor string) (string, error) {
	return en.s.SetTemporaryPassword(ctx, id, version, actor)
}

// ErrLastAdmin: the delete would leave no administrator (keepAdmin).
var ErrLastAdmin = errors.New("the last administrator cannot be deleted")

// ReasonLastAdmin: the change would leave no administrator (keepAdmin).
const ReasonLastAdmin = "lastAdmin"

// adminFields are the fields of base.user that make a user an administrator.
var adminFields = []string{"active", "roles", "warehouses"}

// isAdmin is the filter of the users who can sign in as administrators:
// active, with the ADMIN role and at least one warehouse to choose.
func isAdmin() bson.D {
	return bson.D{
		{Key: "active", Value: true},
		{Key: "roles", Value: store.AdminRole},
		{Key: "warehouses.0", Value: bson.D{{Key: "$exists", Value: true}}},
	}
}

// keepAdmin is the guard of base.user: a change (set) or the delete of the
// user id must leave at least one user who can sign in with the ADMIN role,
// else nobody could change users and roles any more. A refused change is a
// *ValidationError at the field (ReasonLastAdmin), a delete ErrLastAdmin.
//
// Like the reference checks, it runs before the write, not in its
// transaction: two administrators who take each other's role at the same
// moment are not caught.
func keepAdmin(ctx context.Context, db *mongo.Database, id bson.ObjectID, set bson.D, deleting bool) error {
	changed := slices.ContainsFunc(set, func(e bson.E) bool { return slices.Contains(adminFields, e.Key) })
	if !deleting && !changed {
		return nil
	}
	users := db.Collection(store.CollUser)
	var cur struct {
		Active     bool     `bson:"active"`
		Roles      []string `bson:"roles"`
		Warehouses []string `bson:"warehouses"`
	}
	err := users.FindOne(ctx, append(bson.D{{Key: "_id", Value: id}}, isAdmin()...),
		options.FindOne().SetProjection(bson.D{{Key: "active", Value: 1}, {Key: "roles", Value: 1}, {Key: "warehouses", Value: 1}})).Decode(&cur)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil // not an administrator now: nothing to lose
	}
	if err != nil {
		return fmt.Errorf("check the administrators: %w", err)
	}
	// What the change leaves of the user, and which field takes it away.
	field := ""
	for _, e := range set {
		switch e.Key {
		case "active":
			if v, _ := e.Value.(bool); !v && field == "" {
				field = e.Key
			}
		case "roles":
			if !slices.Contains(codeList(e.Value), any(store.AdminRole)) && field == "" {
				field = e.Key
			}
		case "warehouses":
			if len(codeList(e.Value)) == 0 && field == "" {
				field = e.Key
			}
		}
	}
	if !deleting && field == "" {
		return nil // still an administrator
	}
	n, err := users.CountDocuments(ctx, append(bson.D{{Key: "_id", Value: bson.D{{Key: "$ne", Value: id}}}}, isAdmin()...),
		options.Count().SetLimit(1))
	if err != nil {
		return fmt.Errorf("check the administrators: %w", err)
	}
	switch {
	case n > 0:
		return nil
	case deleting:
		return ErrLastAdmin
	}
	return &ValidationError{Fields: map[string]string{field: ReasonLastAdmin}}
}

// permissionOptions are the permissions offered for a role: everything, each
// standard right on all menu points, then per area each standard right on
// all its menu points, and every right of each of its menu points.
func permissionOptions(areas []auth.Area) []store.StatusValue {
	out := []store.StatusValue{{Value: "*", Title: "Everything"}}
	for _, r := range auth.StandardRights {
		out = append(out, store.StatusValue{Value: "*:" + r.Name, Title: "All: " + r.Title})
	}
	for _, a := range areas {
		if len(a.Items) == 0 {
			continue
		}
		for _, r := range auth.StandardRights {
			out = append(out, store.StatusValue{Value: a.ID + ".*:" + r.Name, Title: a.Title + " (all): " + r.Title})
		}
		for _, it := range a.Items {
			for _, r := range it.Rights() {
				out = append(out, store.StatusValue{Value: it.ID + ":" + r.Name, Title: it.Title + ": " + r.Title})
			}
		}
	}
	return out
}
