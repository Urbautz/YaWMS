package store

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Store is the entry point for writing data. Writes to versioned collections
// must go through its *Versioned methods, which keep the history complete.
type Store struct {
	db   *mongo.Database
	defs map[string]Collection
}

// New returns a Store for db with the given collection definitions (see
// LoadDefinitions).
func New(db *mongo.Database, defs []Collection) *Store {
	m := make(map[string]Collection, len(defs))
	for _, d := range defs {
		m[d.Name] = d
	}
	return &Store{db: db, defs: m}
}

// DB returns the underlying database, for reads.
func (s *Store) DB() *mongo.Database { return s.db }

func e(key string, value any) bson.E { return bson.E{Key: key, Value: value} }

// lookup returns the value of key in d, or nil.
func lookup(d bson.D, key string) any {
	for _, el := range d {
		if el.Key == key {
			return el.Value
		}
	}
	return nil
}

// versionOf returns the "version" field of a document, whatever its numeric type.
func versionOf(d bson.D) int64 { return toInt64(lookup(d, "version")) }

// toInt64 returns a whole number as stored (int32, int64 …); 0 for none.
func toInt64(x any) int64 {
	switch v := x.(type) {
	case int32:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

// nowMillis is the current time at BSON date precision, so that values read
// back from MongoDB compare equal to what was written.
func nowMillis() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
