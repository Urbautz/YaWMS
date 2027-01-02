package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Bulk writes of versioned collections, for writes of thousands of
// documents at once (the locations of a location definition): like
// InsertVersioned and UpdateVersionedUnset, each document with its history
// entry, but with one InsertMany or BulkWrite per chunk of BulkChunk
// documents, each chunk in a transaction of its own. A failed chunk leaves
// the chunks before it written: callers must be able to run again and
// converge (internal/location).
//
// Collections with status fields are refused: their transitions are checked
// one document at a time.

// BulkChunk is the most documents of one transaction of a bulk write.
const BulkChunk = 1000

// ErrBulkStatus: a bulk write on a collection with status fields.
var ErrBulkStatus = errors.New("bulk writes are not possible on collections with status fields")

// BulkUpdate is one change of UpdateVersionedMany: Set and Unset of the
// document ID, only if it is still at Version.
type BulkUpdate struct {
	ID      any
	Version int64
	Set     bson.D
	Unset   []string
}

func (s *Store) bulkCollection(coll, actor string) (Collection, error) {
	d, err := s.versioned(coll, actor)
	if err != nil {
		return d, err
	}
	if len(d.Statuses) > 0 {
		return d, fmt.Errorf("%s: %w", coll, ErrBulkStatus)
	}
	return d, nil
}

// InsertVersionedMany creates the documents docs (as InsertVersioned), in
// chunks of BulkChunk, and returns how many it created: on an error, the
// chunks before the one that failed.
func (s *Store) InsertVersionedMany(ctx context.Context, coll string, docs []bson.D, actor string) (int, error) {
	d, err := s.bulkCollection(coll, actor)
	if err != nil {
		return 0, err
	}
	done := 0
	for start := 0; start < len(docs); start += BulkChunk {
		chunk := docs[start:min(start+BulkChunk, len(docs))]
		now := nowMillis()
		fulls := make([]bson.D, len(chunk))
		history := make([]bson.D, len(chunk))
		ids := make([]any, len(chunk))
		for i, doc := range chunk {
			id, full, fields, err := d.newDocument(doc, now, actor)
			if err != nil {
				return done, err
			}
			ids[i], fulls[i] = id, full
			history[i] = historyEntry(id, 1, "create", now, actor, full, d.HistoryExclude, topLevelKeys(fields))
		}
		err := s.inTransaction(ctx, func(ctx context.Context) error {
			if _, err := s.db.Collection(coll).InsertMany(ctx, fulls); err != nil {
				return err
			}
			return s.bulkHistory(ctx, d, ids, history, "create", fulls)
		})
		if err != nil {
			return done, fmt.Errorf("insert into %s: %w", coll, err)
		}
		done += len(chunk)
	}
	return done, nil
}

// UpdateVersionedMany makes the changes ups (as UpdateVersionedUnset), in
// chunks of BulkChunk, and returns how many it made: on an error, those of
// the chunks before the one that failed. A document of a chunk that is not
// at its version any more (or gone) fails the chunk with ErrVersionConflict.
func (s *Store) UpdateVersionedMany(ctx context.Context, coll string, ups []BulkUpdate, actor string) (int, error) {
	d, err := s.bulkCollection(coll, actor)
	if err != nil {
		return 0, err
	}
	done := 0
	for start := 0; start < len(ups); start += BulkChunk {
		chunk := ups[start:min(start+BulkChunk, len(ups))]
		now := nowMillis()
		models := make([]mongo.WriteModel, len(chunk))
		ids := make(bson.A, len(chunk))
		for i, u := range chunk {
			if len(u.Set) == 0 && len(u.Unset) == 0 {
				return done, fmt.Errorf("%s %v: nothing to update", coll, u.ID)
			}
			unset := bson.D{}
			for _, k := range u.Unset {
				unset = append(unset, e(k, ""))
			}
			for _, f := range append(append(bson.D{}, u.Set...), unset...) {
				top, _, _ := strings.Cut(f.Key, ".")
				if managedFields[top] || strings.HasPrefix(f.Key, "$") {
					return done, fmt.Errorf("%s: field %q cannot be updated", coll, f.Key)
				}
			}
			update := bson.D{
				e("$set", append(append(bson.D{}, u.Set...), e("updatedAt", now))),
				e("$inc", bson.D{e("version", 1)}),
			}
			if len(unset) > 0 {
				update = append(update, e("$unset", unset))
			}
			models[i] = mongo.NewUpdateOneModel().SetFilter(bson.D{e("_id", u.ID), e("version", u.Version)}).SetUpdate(update)
			ids[i] = u.ID
		}
		err := s.inTransaction(ctx, func(ctx context.Context) error {
			c := s.db.Collection(coll)
			res, err := c.BulkWrite(ctx, models, options.BulkWrite().SetOrdered(true))
			if err != nil {
				return err
			}
			if res.MatchedCount != int64(len(chunk)) {
				return ErrVersionConflict
			}
			var after []bson.D
			if err := findAll(ctx, s.db, coll, bson.D{e("_id", bson.D{e("$in", ids)})}, nil, &after); err != nil {
				return err
			}
			byID := make(map[any]bson.D, len(after))
			for _, a := range after {
				byID[lookup(a, "_id")] = a
			}
			states := make([]bson.D, len(chunk))
			history := make([]bson.D, len(chunk))
			hids := make([]any, len(chunk))
			for i, u := range chunk {
				a, ok := byID[u.ID]
				if !ok {
					return ErrVersionConflict
				}
				states[i], hids[i] = a, u.ID
				history[i] = historyEntry(u.ID, u.Version+1, "update", now, actor, a, d.HistoryExclude, append(topLevelKeys(u.Set), u.Unset...))
			}
			return s.bulkHistory(ctx, d, hids, history, "update", states)
		})
		if err != nil {
			return done, fmt.Errorf("update %s: %w", coll, err)
		}
		done += len(chunk)
	}
	return done, nil
}

// bulkHistory writes the history entries of a bulk write (inside its
// transaction) and notes the changes for the change log.
func (s *Store) bulkHistory(ctx context.Context, d Collection, ids []any, entries []bson.D, op string, states []bson.D) error {
	if pending, ok := ctx.Value(pendingKey{}).(*[]LogObject); ok {
		for i, id := range ids {
			// Each document once: no need for noteChange's search.
			*pending = append(*pending, LogObject{List: d.Name, Record: idText(id), Key: logKey(states[i]), Op: op, Version: versionOf(states[i])})
		}
	}
	if !d.History {
		return nil
	}
	for i := range entries {
		entries[i] = addRequestID(ctx, entries[i])
	}
	if _, err := s.db.Collection(d.Name+historySuffix).InsertMany(ctx, entries); err != nil {
		return fmt.Errorf("write history: %w", err)
	}
	return nil
}
