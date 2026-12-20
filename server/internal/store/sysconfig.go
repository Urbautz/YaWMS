package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// SystemConfigID is the _id of the single document in base.config.
const SystemConfigID = "system"

// Defaults for a new database (see Bootstrap). purgeAllowed starts as false,
// except after a purge by test tooling (BootstrapOptions.PurgeAllowed).
const (
	DefaultMaxChildrenDad = 8
	DefaultMaxChildrenMum = 500
	// DefaultPasswordMinLength is the minimum length of a new password.
	DefaultPasswordMinLength = 5
)

// SystemConfig is the document in base.config. Who changed it, and when, is
// recorded in base.config.history.
type SystemConfig struct {
	PurgeAllowed bool        `bson:"purgeAllowed"`
	MaxChildren  MaxChildren `bson:"maxChildren"`
	// PasswordMinLength is the minimum length of a new password, in characters.
	PasswordMinLength int       `bson:"passwordMinLength"`
	CreatedAt         time.Time `bson:"createdAt"`
	UpdatedAt         time.Time `bson:"updatedAt"`
	Version           int64     `bson:"version"`
}

// MaxChildren holds the upper limits for Child processes.
type MaxChildren struct {
	Dad int `bson:"dad"`
	Mum int `bson:"mum"`
}

// SetPurgeAllowed changes purgeAllowed (versioned, with history). It returns
// the new document version, or the current one if nothing had to change.
func (s *Store) SetPurgeAllowed(ctx context.Context, allowed bool, actor string) (int64, error) {
	c, err := LoadSystemConfig(ctx, s.db)
	if err != nil {
		return 0, err
	}
	if c.PurgeAllowed == allowed {
		return c.Version, nil
	}
	return s.UpdateVersioned(ctx, CollConfig, SystemConfigID, c.Version, bson.D{e("purgeAllowed", allowed)}, actor)
}

// ErrPurgeNotAllowed means PurgeDatabase refused to drop a database.
var ErrPurgeNotAllowed = errors.New("purging this database is not allowed")

// PurgeDatabase drops db entirely, but only if its base.config says
// purgeAllowed: true. This check is the guard against deleting a production
// database by accident (a wrong .env, a wrong database name): a database is
// purgeable only after someone deliberately allowed it. A database without
// any collections has nothing to purge (purged = false, no error). A database
// with collections but without a readable base.config is refused, because
// its purgeAllowed cannot be verified.
//
// Callers must additionally refuse to purge when YAWMS_ENV=production.
func PurgeDatabase(ctx context.Context, db *mongo.Database) (purged bool, err error) {
	names, err := db.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		return false, fmt.Errorf("list collections: %w", err)
	}
	if len(names) == 0 {
		return false, nil
	}
	c, err := LoadSystemConfig(ctx, db)
	if err != nil {
		return false, fmt.Errorf("%w: cannot read purgeAllowed (%v)", ErrPurgeNotAllowed, err)
	}
	if !c.PurgeAllowed {
		return false, fmt.Errorf("%w: %s has purgeAllowed: false (allow it with `yawms config purge-allowed true`)", ErrPurgeNotAllowed, CollConfig)
	}
	if err := db.Drop(ctx); err != nil {
		return false, fmt.Errorf("drop database: %w", err)
	}
	return true, nil
}

// LoadSystemConfig reads base.config.
func LoadSystemConfig(ctx context.Context, db *mongo.Database) (SystemConfig, error) {
	var c SystemConfig
	err := db.Collection(CollConfig).FindOne(ctx, bson.D{e("_id", SystemConfigID)}).Decode(&c)
	if err != nil {
		return c, fmt.Errorf("load %s: %w", CollConfig, err)
	}
	return c, nil
}
