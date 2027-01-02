package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	// How long sys.logs keeps its entries, in minutes: of successful and of
	// failed transactions.
	DefaultLogKeepGoodMinutes  = 30
	DefaultLogKeepErrorMinutes = 9999
	// DefaultLogKeepChangeMinutes are 30 days.
	DefaultLogKeepChangeMinutes = 30 * 24 * 60
)

// SystemConfig is the document in base.config. Who changed it, and when, is
// recorded in base.config.history.
type SystemConfig struct {
	PurgeAllowed bool        `bson:"purgeAllowed"`
	MaxChildren  MaxChildren `bson:"maxChildren"`
	// PasswordMinLength is the minimum length of a new password, in characters.
	PasswordMinLength int `bson:"passwordMinLength"`
	// LogKeepGoodMinutes and LogKeepErrorMinutes are how long sys.logs keeps
	// the entries of successful and of failed transactions.
	LogKeepGoodMinutes  int64 `bson:"logKeepGoodMinutes"`
	LogKeepErrorMinutes int64 `bson:"logKeepErrorMinutes"`
	// LogKeepChangeMinutes is the same for transactions that changed records,
	// successful or not: the history of the records leads to them.
	LogKeepChangeMinutes int64     `bson:"logKeepChangeMinutes"`
	CreatedAt            time.Time `bson:"createdAt"`
	UpdatedAt            time.Time `bson:"updatedAt"`
	Version              int64     `bson:"version"`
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

// PurgeObjects deletes every document of the collections outside the
// configuration (base.*, the definitions and rankings of the locations),
// with their history: the master data, the locations, the workflow
// runs, the individual collections, comments, documents, files, views and the
// command history. The configuration, its history and the runtime state of
// the processes and sessions (sys.process, sys.session, sys.schedule) and the
// transaction log (sys.logs), which it writes all the time, stay, so a running
// instance goes on with the same users and logins. The collections, their
// validators and indexes stay too. Like PurgeDatabase it needs purgeAllowed:
// true, and callers must refuse when YAWMS_ENV=production. It returns the
// number of documents deleted per collection.
func PurgeObjects(ctx context.Context, db *mongo.Database) (map[string]int64, error) {
	c, err := LoadSystemConfig(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read purgeAllowed (%v)", ErrPurgeNotAllowed, err)
	}
	if !c.PurgeAllowed {
		return nil, fmt.Errorf("%w: %s has purgeAllowed: false", ErrPurgeNotAllowed, CollConfig)
	}
	names, err := db.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}
	deleted := map[string]int64{}
	for _, name := range names {
		if !PurgedByObjects(name) {
			continue
		}
		res, err := db.Collection(name).DeleteMany(ctx, bson.D{})
		if err != nil {
			return deleted, fmt.Errorf("purge %s: %w", name, err)
		}
		deleted[name] = res.DeletedCount
	}
	return deleted, nil
}

// PurgedByObjects reports whether PurgeObjects empties the collection name.
// The definitions and rankings of the locations are configuration too.
func PurgedByObjects(name string) bool {
	base, _ := strings.CutSuffix(name, historySuffix)
	switch {
	case strings.HasPrefix(name, "base."), strings.HasPrefix(name, "system."),
		name == CollProcess, name == CollSession, name == CollLogs, name == CollSchedule,
		base == CollLocationDefinition, base == CollLocationRanking:
		return false
	}
	return true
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
