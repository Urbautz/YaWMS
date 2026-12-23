package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/auth"
)

// RoleRights are the rights of a role on one collection.
type RoleRights struct {
	Role    string `json:"role"` // code
	Name    string `json:"name"`
	Version int64  `json:"version"`
	// Rights are those granted for the collection itself.
	Rights []string `json:"rights"`
	// Inherited come from a permission for more than the collection
	// ("*", "ind.*:read"): they cannot be taken away here.
	Inherited []string `json:"inherited"`
}

// rightNames are the rights an individual collection has.
func rightNames() []string {
	out := make([]string, len(auth.StandardRights))
	for i, r := range auth.StandardRights {
		out[i] = r.Name
	}
	return out
}

type rolePermissions struct {
	ID          bson.ObjectID `bson:"_id"`
	Code        string        `bson:"code"`
	Name        string        `bson:"name"`
	Permissions []string      `bson:"permissions"`
	Version     int64         `bson:"version"`
}

func (s *Store) allRoles(ctx context.Context) ([]rolePermissions, error) {
	var roles []rolePermissions
	err := findAll(ctx, s.db, CollRole, bson.D{}, options.Find().SetSort(bson.D{e("code", 1)}).
		SetProjection(bson.D{e("code", 1), e("name", 1), e("permissions", 1), e("version", 1)}), &roles)
	return roles, err
}

// CollectionRights returns the rights of every role on the collection coll.
func (s *Store) CollectionRights(ctx context.Context, coll string) ([]RoleRights, error) {
	roles, err := s.allRoles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RoleRights, len(roles))
	for i, r := range roles {
		var own, other []string
		for _, p := range r.Permissions {
			if strings.HasPrefix(p, coll+":") {
				own = append(own, p)
			} else {
				other = append(other, p)
			}
		}
		out[i] = RoleRights{Role: r.Code, Name: r.Name, Version: r.Version, Rights: []string{}, Inherited: []string{}}
		mine, inherited := auth.NewPermissions(own), auth.NewPermissions(other)
		for _, right := range rightNames() {
			if inherited.Allows(coll, right) {
				out[i].Inherited = append(out[i].Inherited, right)
			}
			if mine.Allows(coll, right) {
				out[i].Rights = append(out[i].Rights, right)
			}
		}
	}
	return out, nil
}

// SetCollectionRights replaces the rights granted for the collection coll
// itself in the given roles, all or none. Errors: ErrVersionConflict,
// ErrNotFound (no such role), ErrInvalidRight, ErrLockedRole (a change of ADMIN).
func (s *Store) SetCollectionRights(ctx context.Context, coll string, changes []RoleRights, actor string) error {
	d, err := s.versioned(CollRole, actor)
	if err != nil {
		return err
	}
	for _, c := range changes {
		for _, r := range c.Rights {
			if !slices.Contains(rightNames(), r) || !auth.ValidPermission(coll+":"+r) {
				return fmt.Errorf("%w: %s:%s", ErrInvalidRight, coll, r)
			}
		}
	}
	return s.inTransaction(ctx, func(ctx context.Context) error {
		roles, err := s.allRoles(ctx)
		if err != nil {
			return err
		}
		for _, c := range changes {
			i := slices.IndexFunc(roles, func(r rolePermissions) bool { return r.Code == c.Role })
			if i < 0 {
				return ErrNotFound
			}
			perms := []string{}
			for _, p := range roles[i].Permissions {
				if !strings.HasPrefix(p, coll+":") {
					perms = append(perms, p)
				}
			}
			for _, right := range rightNames() { // in one order, each once
				if slices.Contains(c.Rights, right) {
					perms = append(perms, coll+":"+right)
				}
			}
			if slices.Equal(perms, roles[i].Permissions) {
				continue
			}
			if c.Role == AdminRole {
				return ErrLockedRole
			}
			if _, err := s.updateOne(ctx, d, roles[i].ID, c.Version, bson.D{e("permissions", perms)}, nil, nowMillis(), actor); err != nil {
				return fmt.Errorf("role %s: %w", c.Role, err)
			}
		}
		return nil
	})
}
