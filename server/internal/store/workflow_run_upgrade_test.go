package store

import (
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestUpgradeWorkflowRun: v3 takes the cancelled runs out of their objects'
// workflowRuns, with a history entry; other runs stay, an object that is
// gone is left alone, and running it again changes nothing.
func TestUpgradeWorkflowRun(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	at := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	// Only what the upgrade reads, bypassing the validators.
	for _, c := range []string{CollItem, CollWorkflowRun} {
		if err := db.RunCommand(ctx, bson.D{e("collMod", c), e("validationLevel", "off")}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	a, b, gone := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	item := func(id bson.ObjectID, sku string, runs ...string) bson.D {
		return bson.D{e("_id", id), e("company", "OWN"), e("sku", sku), e("workflowRuns", runs), e("createdAt", at), e("updatedAt", at), e("version", int64(1))}
	}
	run := func(code, status string, record bson.ObjectID) bson.D {
		return bson.D{e("code", code), e("list", CollItem), e("record", record), e("status", status)}
	}
	if _, err := db.Collection(CollItem).InsertMany(ctx, []any{item(a, "A", "1", "2", "3"), item(b, "B", "4")}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(CollWorkflowRun).InsertMany(ctx, []any{
		run("1", RunCancelled, a), run("2", RunActive, a), run("3", RunCancelled, a), run("4", RunDone, b), run("5", RunCancelled, gone),
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeWorkflowRun(ctx, s, 2); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[bson.ObjectID]struct {
		runs    []string
		version int64
	}{a: {[]string{"2"}, 2}, b: {[]string{"4"}, 1}} {
		var d struct {
			Runs    []string `bson:"workflowRuns"`
			Version int64    `bson:"version"`
		}
		if err := db.Collection(CollItem).FindOne(ctx, bson.D{e("_id", id)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(d.Runs, want.runs) || d.Version != want.version {
			t.Errorf("%v: %+v, want %+v", id, d, want)
		}
	}
	if n, err := db.Collection(CollItem+".history").CountDocuments(ctx, bson.D{e("changedBy", ActorDad)}); err != nil || n != 1 {
		t.Errorf("history entries: %d, %v", n, err)
	}
}
