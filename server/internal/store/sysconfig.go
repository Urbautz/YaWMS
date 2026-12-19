package store

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// SystemConfigID is the _id of the single document in base.config.
const SystemConfigID = "system"

// Defaults for a new database (see Bootstrap). purgeAllowed always starts as
// false.
const (
	DefaultMaxChildrenDad = 8
	DefaultMaxChildrenMum = 500
)

// SystemConfig is the document in base.config. Who changed it, and when, is
// recorded in base.config.history.
type SystemConfig struct {
	PurgeAllowed bool        `bson:"purgeAllowed"`
	MaxChildren  MaxChildren `bson:"maxChildren"`
	CreatedAt    time.Time   `bson:"createdAt"`
	UpdatedAt    time.Time   `bson:"updatedAt"`
	Version      int64       `bson:"version"`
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

// LoadSystemConfig reads base.config.
func LoadSystemConfig(ctx context.Context, db *mongo.Database) (SystemConfig, error) {
	var c SystemConfig
	err := db.Collection(CollConfig).FindOne(ctx, bson.D{e("_id", SystemConfigID)}).Decode(&c)
	if err != nil {
		return c, fmt.Errorf("load %s: %w", CollConfig, err)
	}
	return c, nil
}
