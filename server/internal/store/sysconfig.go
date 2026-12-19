package store

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// SystemConfigID is the _id of the single document in base.config.
const SystemConfigID = "system"

// Defaults for a new database. purgeAllowed is always false at first, so a
// database can only become purgeable through a deliberate change.
const (
	DefaultMaxChildrenDad = 8
	DefaultMaxChildrenMum = 500
)

// SystemConfig is the document in base.config.
type SystemConfig struct {
	PurgeAllowed bool        `bson:"purgeAllowed"`
	MaxChildren  MaxChildren `bson:"maxChildren"`
	UpdatedAt    time.Time   `bson:"updatedAt"`
	UpdatedBy    string      `bson:"updatedBy"`
	Version      int64       `bson:"version"`
}

// MaxChildren holds the upper limits for Child processes.
type MaxChildren struct {
	Dad int `bson:"dad"`
	Mum int `bson:"mum"`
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

// seedSystemConfig creates the configuration document if it is missing. It
// uses $setOnInsert, so existing values are never touched.
func seedSystemConfig(ctx context.Context, db *mongo.Database) error {
	_, err := db.Collection(CollConfig).UpdateOne(ctx,
		bson.D{e("_id", SystemConfigID)},
		bson.D{e("$setOnInsert", bson.D{
			e("purgeAllowed", false),
			e("maxChildren", bson.D{
				e("dad", DefaultMaxChildrenDad),
				e("mum", DefaultMaxChildrenMum),
			}),
			e("updatedAt", time.Now().UTC()),
			e("updatedBy", "yawms dad (initial seed)"),
			e("version", 1),
		})},
		options.UpdateOne().SetUpsert(true))
	return err
}
