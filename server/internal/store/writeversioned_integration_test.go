package store

import (
	"errors"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestWriteVersioned: several writes in one transaction, all of them or
// none, each with its history entry at the same time.
func TestWriteVersioned(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	coll := CollDeviceType
	dt := func(code string) bson.D { return bson.D{e("code", code), e("name", code), e("active", true)} }
	count := func(filter bson.D) int64 {
		t.Helper()
		n, err := db.Collection(coll).CountDocuments(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A failing write takes the others with it.
	err := s.WriteVersioned(ctx, []VersionedOp{
		{Coll: coll, Insert: dt("A")},
		{Coll: coll, ID: bson.NewObjectID(), Version: 1, Set: bson.D{e("name", "x")}},
	}, "user:test")
	if !errors.Is(err, ErrNotFound) || count(bson.D{e("code", "A")}) != 0 {
		t.Fatalf("failed write: %v", err)
	}
	if err := s.WriteVersioned(ctx, []VersionedOp{{Coll: coll, Insert: dt("A")}, {Coll: coll, Insert: dt("B")}}, "user:test"); err != nil {
		t.Fatal(err)
	}
	var a, b struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := db.Collection(coll).FindOne(ctx, bson.D{e("code", "A")}).Decode(&a); err != nil {
		t.Fatal(err)
	}
	if err := db.Collection(coll).FindOne(ctx, bson.D{e("code", "B")}).Decode(&b); err != nil {
		t.Fatal(err)
	}
	err = s.WriteVersioned(ctx, []VersionedOp{
		{Coll: coll, ID: a.ID, Version: 1, Set: bson.D{e("name", "Alpha")}},
		{Coll: coll, ID: b.ID, Version: 2, Delete: true},
	}, "user:test")
	if !errors.Is(err, ErrVersionConflict) || count(bson.D{e("name", "Alpha")}) != 0 {
		t.Fatalf("stale delete: %v", err)
	}
	if err := s.WriteVersioned(ctx, []VersionedOp{
		{Coll: coll, ID: a.ID, Version: 1, Set: bson.D{e("name", "Alpha")}},
		{Coll: coll, ID: b.ID, Version: 1, Delete: true},
	}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if count(bson.D{e("name", "Alpha"), e("version", int64(2))}) != 1 || count(bson.D{e("code", "B")}) != 0 {
		t.Error("not written")
	}
	var hist []struct {
		Op        string    `bson:"op"`
		ChangedAt time.Time `bson:"changedAt"`
	}
	cur, err := db.Collection(HistoryOf(coll)).Find(ctx, bson.D{e("docId", bson.D{e("$in", bson.A{a.ID, b.ID})}), e("op", bson.D{e("$ne", "create")})})
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.All(ctx, &hist); err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 || !hist[0].ChangedAt.Equal(hist[1].ChangedAt) {
		t.Errorf("history = %+v", hist)
	}
	if err := s.WriteVersioned(ctx, nil, "user:test"); err != nil {
		t.Errorf("nothing: %v", err)
	}
}
