package yawmstest

import (
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

func init() {
	register("store.bulkVersioned", tbAction(storeBulkVersioned))
}

// storeBulkVersioned: InsertVersionedMany and UpdateVersionedMany write in
// chunks of store.BulkChunk, each with its history entries; a version
// conflict undoes its chunk and keeps the chunks before; a collection with
// status rules is refused.
func storeBulkVersioned(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	coll := store.CollLocationGroup
	const n = 2500
	const actor = "user:bulk"

	docs := make([]bson.D, n)
	for i := range docs {
		docs[i] = bson.D{e("code", fmt.Sprintf("BULK-M-%04d", i)), e("warehouse", "WH1"), e("definition", "BULK"),
			e("groupType", "measurements"), e("active", true)}
	}
	done, err := s.InsertVersionedMany(ctx, coll, docs, actor)
	if err != nil || done != n {
		t.Fatalf("insert: %d, %v", done, err)
	}
	count := func(c string, filter bson.D) int64 {
		k, err := db.Collection(c).CountDocuments(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if k := count(coll, bson.D{e("version", int64(1)), e("createdAt", bson.D{e("$exists", true)})}); k != n {
		t.Errorf("inserted at version 1: %d of %d", k, n)
	}
	if k := count(store.HistoryOf(coll), bson.D{e("op", "create"), e("version", int64(1)), e("changedBy", actor)}); k != n {
		t.Errorf("history create entries: %d of %d", k, n)
	}

	// Updates: set a value on all, then remove it from every other one.
	type state struct {
		ID      bson.ObjectID `bson:"_id"`
		Code    string        `bson:"code"`
		Version int64         `bson:"version"`
	}
	var all []state
	cur, err := db.Collection(coll).Find(ctx, bson.D{e("definition", "BULK")})
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.All(ctx, &all); err != nil {
		t.Fatal(err)
	}
	ups := make([]store.BulkUpdate, len(all))
	for i, d := range all {
		ups[i] = store.BulkUpdate{ID: d.ID, Version: d.Version, Set: bson.D{e("heightMm", int64(1000+i))}}
	}
	if done, err := s.UpdateVersionedMany(ctx, coll, ups, actor); err != nil || done != n {
		t.Fatalf("update: %d, %v", done, err)
	}
	if k := count(coll, bson.D{e("version", int64(2)), e("heightMm", bson.D{e("$gte", 1000)})}); k != n {
		t.Errorf("updated at version 2: %d of %d", k, n)
	}
	var half []store.BulkUpdate
	for i, d := range all {
		if i%2 == 0 {
			half = append(half, store.BulkUpdate{ID: d.ID, Version: 2, Unset: []string{"heightMm"}})
		}
	}
	if done, err := s.UpdateVersionedMany(ctx, coll, half, actor); err != nil || done != len(half) {
		t.Fatalf("unset: %d, %v", done, err)
	}
	if k := count(coll, bson.D{e("version", int64(3)), e("heightMm", bson.D{e("$exists", false)})}); k != int64(len(half)) {
		t.Errorf("unset at version 3: %d of %d", k, len(half))
	}
	if k := count(store.HistoryOf(coll), bson.D{e("op", "update")}); k != int64(n+len(half)) {
		t.Errorf("history update entries: %d, want %d", k, n+len(half))
	}
	var h struct {
		Data bson.M `bson:"data"`
	}
	if err := db.Collection(store.HistoryOf(coll)).FindOne(ctx, bson.D{e("docId", all[0].ID), e("version", int64(3))}).Decode(&h); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.Data["heightMm"]; ok || h.Data["code"] != all[0].Code {
		t.Errorf("history of version 3: %v", h.Data)
	}

	// A conflict in the second chunk: the first chunk stays, the second is undone.
	var odd []store.BulkUpdate
	for i, d := range all {
		if i%2 == 1 {
			odd = append(odd, store.BulkUpdate{ID: d.ID, Version: 2, Set: bson.D{e("widthMm", int64(500))}})
		}
	}
	odd[store.BulkChunk+5].Version = 1 // stale
	done, err = s.UpdateVersionedMany(ctx, coll, odd, actor)
	if !errors.Is(err, store.ErrVersionConflict) || done != store.BulkChunk {
		t.Fatalf("conflict: %d, %v; want %d, a version conflict", done, err, store.BulkChunk)
	}
	if k := count(coll, bson.D{e("widthMm", int64(500))}); k != store.BulkChunk {
		t.Errorf("after the conflict %d changed, want the first chunk, %d", k, store.BulkChunk)
	}
	if k := count(store.HistoryOf(coll), bson.D{e("op", "update"), e("data.widthMm", int64(500))}); k != store.BulkChunk {
		t.Errorf("history of the first chunk: %d, want %d", k, store.BulkChunk)
	}

	// Status rules: refused.
	if _, err := s.InsertVersionedMany(ctx, store.CollItem, []bson.D{{e("sku", "X")}}, actor); !errors.Is(err, store.ErrBulkStatus) {
		t.Errorf("insert into %s: %v, want ErrBulkStatus", store.CollItem, err)
	}
	if _, err := s.UpdateVersionedMany(ctx, store.CollItem, []store.BulkUpdate{{ID: bson.NewObjectID(), Version: 1}}, actor); !errors.Is(err, store.ErrBulkStatus) {
		t.Errorf("update of %s: %v, want ErrBulkStatus", store.CollItem, err)
	}
}
