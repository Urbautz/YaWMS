package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Integration tests against a real MongoDB replica set. They run only when
// YAWMS_TEST_MONGO_URI is set, and each test works in its own throwaway
// database (yawms_test_<nanos>) that is dropped afterwards. They never touch
// the YaWMS database itself.
//
//	$env:YAWMS_TEST_MONGO_URI = "mongodb://127.0.0.1:27017/?replicaSet=rs0"; go test ./...

func testDB(t *testing.T) (context.Context, *mongo.Database) {
	t.Helper()
	uri := os.Getenv("YAWMS_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set YAWMS_TEST_MONGO_URI to run MongoDB integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	client, err := Connect(ctx, uri, "yawms-test", 10*time.Second)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	db := client.Database(fmt.Sprintf("yawms_test_%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	return ctx, db
}

func ensure(t *testing.T, ctx context.Context, db *mongo.Database, defs []Collection) {
	t.Helper()
	if err := EnsureSchema(ctx, db, defs, "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
}

func historyOf(t *testing.T, ctx context.Context, db *mongo.Database, coll string, id any) []bson.M {
	t.Helper()
	cur, err := db.Collection(coll+historySuffix).Find(ctx, bson.D{e("docId", id)},
		options.Find().SetSort(bson.D{e("version", 1)}))
	if err != nil {
		t.Fatal(err)
	}
	var out []bson.M
	if err := cur.All(ctx, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestVersionedLifecycle(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)

	// Bootstrap creates everything once, each with a "create" history entry.
	res, err := Bootstrap(ctx, s, "wms")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created) != 4 || !res.AdminHasInitialPassword {
		t.Fatalf("first bootstrap: %+v", res)
	}
	if res, err = Bootstrap(ctx, s, "wms"); err != nil || len(res.Created) != 0 {
		t.Fatalf("second bootstrap must create nothing: %+v, %v", res, err)
	}

	// The user's history must not contain the password hash.
	var admin bson.M
	if err := db.Collection(CollUser).FindOne(ctx, bson.D{e("username", AdminUsername)}).Decode(&admin); err != nil {
		t.Fatal(err)
	}
	h := historyOf(t, ctx, db, CollUser, admin["_id"])
	if len(h) != 1 || h[0]["op"] != "create" || h[0]["changedBy"] != ActorDad {
		t.Fatalf("admin history: %v", h)
	}
	// driver v2 decodes nested documents as bson.D, even inside a bson.M
	if data := h[0]["data"].(bson.D); lookup(data, "passwordHash") != nil || lookup(data, "username") != AdminUsername {
		t.Errorf("history data: %v", data)
	}
	if r := h[0]["redacted"].(bson.A); len(r) != 1 || r[0] != "passwordHash" {
		t.Errorf("redacted = %v", r)
	}

	// Update with the right version: v1 → v2, history entry v2.
	var web bson.M
	if err := db.Collection(CollDeviceType).FindOne(ctx, bson.D{e("code", WebDeviceType)}).Decode(&web); err != nil {
		t.Fatal(err)
	}
	id := web["_id"]
	v, err := s.UpdateVersioned(ctx, CollDeviceType, id, 1, bson.D{e("name", "Web client")}, "user:test")
	if err != nil || v != 2 {
		t.Fatalf("update: v=%d err=%v", v, err)
	}

	// Stale version → conflict; unknown id → not found; managed field → rejected.
	if _, err := s.UpdateVersioned(ctx, CollDeviceType, id, 1, bson.D{e("name", "x")}, "user:test"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale update: want ErrVersionConflict, got %v", err)
	}
	if _, err := s.UpdateVersioned(ctx, CollDeviceType, bson.NewObjectID(), 1, bson.D{e("name", "x")}, "user:test"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: want ErrNotFound, got %v", err)
	}
	if _, err := s.UpdateVersioned(ctx, CollDeviceType, id, 2, bson.D{e("version", 9)}, "user:test"); err == nil {
		t.Error("updating a managed field must fail")
	}
	// Validator rejects the new state → nothing changes.
	if _, err := s.UpdateVersioned(ctx, CollDeviceType, id, 2, bson.D{e("name", "")}, "user:test"); err == nil {
		t.Error("invalid update must fail")
	}

	// Atomicity: if the history write fails, the update is rolled back.
	blocker := bson.D{e("docId", id), e("version", int64(3)), e("op", "update"), e("changedAt", time.Now()),
		e("changedBy", "test:blocker"), e("data", bson.D{})}
	if _, err := db.Collection(CollDeviceType+historySuffix).InsertOne(ctx, blocker); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateVersioned(ctx, CollDeviceType, id, 2, bson.D{e("name", "Never")}, "user:test"); err == nil {
		t.Fatal("update must fail when its history entry cannot be written")
	}
	var after bson.M
	_ = db.Collection(CollDeviceType).FindOne(ctx, bson.D{e("_id", id)}).Decode(&after)
	if after["name"] != "Web client" || versionOf(toD(after)) != 2 {
		t.Fatalf("update was not rolled back: %v", after)
	}
	if _, err := db.Collection(CollDeviceType+historySuffix).DeleteOne(ctx, bson.D{e("changedBy", "test:blocker")}); err != nil {
		t.Fatal(err)
	}

	// Delete: the document is gone, the history keeps its last state.
	if err := s.DeleteVersioned(ctx, CollDeviceType, id, 2, "user:test"); err != nil {
		t.Fatal(err)
	}
	if err := db.Collection(CollDeviceType).FindOne(ctx, bson.D{e("_id", id)}).Err(); !errors.Is(err, mongo.ErrNoDocuments) {
		t.Errorf("document still exists: %v", err)
	}
	h = historyOf(t, ctx, db, CollDeviceType, id)
	ops := ""
	for _, x := range h {
		ops += fmt.Sprintf("%v:%v ", x["version"], x["op"])
	}
	if ops != "1:create 2:update 3:delete " {
		t.Errorf("history = %s", ops)
	}

	// Not versioned → rejected.
	if _, err := s.InsertVersioned(ctx, CollSchema, bson.D{e("_id", "x")}, "user:test"); !errors.Is(err, ErrNotVersioned) {
		t.Errorf("want ErrNotVersioned, got %v", err)
	}

	// The schema is still up to date afterwards.
	rep, err := CheckSchema(ctx, db, defs)
	if err != nil || !rep.UpToDate() {
		t.Errorf("schema not up to date: %+v %v", rep, err)
	}
}

// TestHistoryBaseline: when history starts on a collection that already
// holds documents, each gets a "baseline" entry, exactly once.
func TestHistoryBaseline(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)

	now := time.Now().UTC().Truncate(time.Millisecond)
	legacy := bson.D{e("_id", bson.NewObjectID()), e("code", "FORKLIFT"), e("name", "Forklift"),
		e("maxWeightKg", 2500), e("active", true), e("createdAt", now), e("updatedAt", now), e("version", 4)}
	if _, err := db.Collection(CollDeviceType).InsertOne(ctx, legacy); err != nil {
		t.Fatal(err)
	}

	ensure(t, ctx, db, defs)
	ensure(t, ctx, db, defs) // second run must not add anything

	h := historyOf(t, ctx, db, CollDeviceType, lookup(legacy, "_id"))
	if len(h) != 1 || h[0]["op"] != "baseline" || h[0]["version"] != int64(4) {
		t.Fatalf("baseline: %v", h)
	}
}

func toD(m bson.M) bson.D {
	d := bson.D{}
	for k, v := range m {
		d = append(d, e(k, v))
	}
	return d
}
