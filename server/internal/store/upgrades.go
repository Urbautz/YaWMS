package store

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// UpgradeFunc migrates existing data of one collection. It runs when Dad
// raises the collection's recorded version, after the new validator is in
// place (so it must leave every document valid), with from = the version
// recorded before (0 = none). It must be idempotent: if Dad stops halfway,
// the same upgrade runs again on the next start.
type UpgradeFunc func(ctx context.Context, db *mongo.Database, from int) error

// upgrades holds the data migrations that a schema file change needs.
// Schema files cannot contain code, so migrations live here, keyed by
// collection name. Only add one when existing documents must change (a new
// required field, a rename, a removed field, an index that must be dropped).
var upgrades = map[string]UpgradeFunc{
	CollConfig: upgradeConfig,
}

// upgradeConfig v2: add createdAt (taken from updatedAt), remove updatedBy.
func upgradeConfig(ctx context.Context, db *mongo.Database, from int) error {
	if from >= 2 {
		return nil
	}
	_, err := db.Collection(CollConfig).UpdateMany(ctx, bson.D{}, mongo.Pipeline{
		{e("$set", bson.D{e("createdAt", bson.D{e("$ifNull", bson.A{"$createdAt", "$updatedAt"})})})},
		{e("$unset", "updatedBy")},
	})
	return err
}

// backfillHistory returns the upgrade for a <main>.history collection. When
// history recording starts (from = 0), it records the current state of every
// existing document as a "baseline" entry. Upserts on (docId, version) make
// it safe to run again.
func backfillHistory(main string, exclude []string) UpgradeFunc {
	return func(ctx context.Context, db *mongo.Database, from int) error {
		if from > 0 {
			return nil
		}
		cur, err := db.Collection(main).Find(ctx, bson.D{})
		if err != nil {
			return err
		}
		defer cur.Close(ctx)

		hist := db.Collection(main + historySuffix)
		for cur.Next(ctx) {
			var doc bson.D
			if err := cur.Decode(&doc); err != nil {
				return err
			}
			id := lookup(doc, "_id")
			version := versionOf(doc)
			if version < 1 {
				version = 1
			}
			at := timeOf(lookup(doc, "updatedAt"))
			if at.IsZero() {
				at = nowMillis()
			}
			entry := historyEntry(id, version, "baseline", at, ActorDad, doc, exclude, nil)

			var onInsert bson.D // docId and version come from the filter
			for _, el := range entry {
				if el.Key != "docId" && el.Key != "version" {
					onInsert = append(onInsert, el)
				}
			}
			_, err := hist.UpdateOne(ctx,
				bson.D{e("docId", id), e("version", version)},
				bson.D{e("$setOnInsert", onInsert)},
				options.UpdateOne().SetUpsert(true))
			if err != nil {
				return fmt.Errorf("baseline for %v: %w", id, err)
			}
		}
		return cur.Err()
	}
}

func timeOf(v any) time.Time {
	switch t := v.(type) {
	case bson.DateTime:
		return t.Time().UTC()
	case time.Time:
		return t.UTC()
	}
	return time.Time{}
}
