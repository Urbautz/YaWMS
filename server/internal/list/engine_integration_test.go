package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// Integration tests against a real MongoDB replica set, like the store's:
// they run only when YAWMS_TEST_MONGO_URI is set, each in a throwaway
// database that is dropped afterwards.

func testEngine(t *testing.T) (context.Context, *Engine, *store.Store) {
	t.Helper()
	uri := os.Getenv("YAWMS_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set YAWMS_TEST_MONGO_URI to run MongoDB integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	client, err := store.Connect(ctx, uri, "yawms-test", 10*time.Second)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// An ObjectID, not the time alone: test packages run in parallel, and
	// on Windows two of them can read the same nanosecond time.
	db := client.Database("yawms_test_list_" + bson.NewObjectID().Hex())
	t.Cleanup(func() {
		_ = db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(ctx, db, defs, "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	s := store.New(db, defs)
	// WEB, FORKLIFT (2500 kg), PALLET_JACK (2000 kg), MANUAL (25 kg)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil {
		t.Fatal(err)
	}
	return ctx, NewEngine(s, NewCatalog(defs, nil)), s
}

func codes(rows []Row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r["code"].(string))
	}
	return out
}

func TestEngineQuery(t *testing.T) {
	ctx, en, _ := testEngine(t)
	l := deviceTypes(t)
	q := func(js string) Query {
		var q Query
		if err := json.Unmarshal([]byte(js), &q); err != nil {
			t.Fatal(err)
		}
		return q
	}

	// Default sort by code; totals: count, distinct, sum.
	res, err := en.Query(ctx, l, q(`{"totals":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(codes(res.Rows)); got != "[FORKLIFT MANUAL PALLET_JACK WEB]" || res.Total != 4 {
		t.Errorf("rows = %s, total %d", got, res.Total)
	}
	n := func(p *int64) int64 {
		if p == nil {
			return -1
		}
		return *p
	}
	if tt := res.Totals; tt == nil || tt.Count != 4 || n(tt.Aggregates["code"].Distinct) != 4 ||
		n(tt.Aggregates["active"].Distinct) != 1 || fmt.Sprint(tt.Aggregates["maxWeightKg"].Sum) != "4525" ||
		n(tt.Aggregates["maxWeightKg"].Distinct) != 3 {
		t.Errorf("totals = %+v", res.Totals)
	}

	// Chosen functions: min/max of texts and numbers, average, yes/no counts.
	res, err = en.Query(ctx, l, q(`{"totals":true,"aggregate":["code:min","code:max","maxWeightKg:avg","maxWeightKg:max","active:yes","active:no"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if tt := res.Totals; tt == nil || tt.Aggregates["code"].Min != "FORKLIFT" || tt.Aggregates["code"].Max != "WEB" ||
		tt.Aggregates["code"].Distinct != nil || tt.Aggregates["maxWeightKg"].Sum != nil ||
		fmt.Sprint(tt.Aggregates["maxWeightKg"].Max) != "2500" || tt.Aggregates["maxWeightKg"].Avg == nil ||
		n(tt.Aggregates["active"].Yes) != 4 || n(tt.Aggregates["active"].No) != 0 {
		t.Errorf("chosen totals = %+v", res.Totals)
	}
	// No aggregates at all.
	res, err = en.Query(ctx, l, q(`{"totals":true,"aggregate":[]}`))
	if err != nil || res.Totals == nil || res.Totals.Count != 4 || len(res.Totals.Aggregates) != 0 {
		t.Errorf("no aggregates: %+v, %v", res.Totals, err)
	}

	// (code like "F*" or maxWeightKg < 100) and active = true, sorted by weight desc.
	res, err = en.Query(ctx, l, q(`{"filter":{"op":"and","items":[
		{"op":"or","items":[{"field":"code","op":"like","value":"f*"},{"field":"maxWeightKg","op":"lt","value":100}]},
		{"field":"active","op":"eq","value":true}]},
		"sort":[{"field":"maxWeightKg","desc":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(codes(res.Rows)); got != "[FORKLIFT MANUAL]" {
		t.Errorf("filtered rows = %s", got)
	}

	// Quick search, in, empty, paging.
	for js, want := range map[string]string{
		`{"search":"pallet"}`:      "[FORKLIFT PALLET_JACK]", // "lifts pallets"
		`{"search":"pallet jack"}`: "[PALLET_JACK]",
		`{"filter":{"field":"code","op":"in","values":["WEB","MANUAL"]}}`: "[MANUAL WEB]",
		`{"filter":{"field":"maxWeightKg","op":"empty"}}`:                 "[WEB]",
		`{"offset":1,"limit":2}`:                                          "[MANUAL PALLET_JACK]",
		`{"filter":{"field":"createdAt","op":"eq","value":"1999-01-01"}}`: "[]",
	} {
		res, err := en.Query(ctx, l, q(js))
		if err != nil {
			t.Errorf("%s: %v", js, err)
			continue
		}
		if got := fmt.Sprint(codes(res.Rows)); got != want {
			t.Errorf("%s: rows = %s, want %s", js, got, want)
		}
	}

	// Groups by active, then rows of one group.
	res, err = en.Query(ctx, l, q(`{"group":["active"],"totals":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 || res.Groups[0].Key != true || res.Groups[0].Count != 4 ||
		fmt.Sprint(res.Groups[0].Aggregates["maxWeightKg"].Sum) != "4525" || res.Total != 1 ||
		res.Totals == nil || res.Totals.Count != 4 {
		t.Errorf("groups = %+v", res)
	}
	res, err = en.Query(ctx, l, q(`{"group":["active","updatedAt"],"groupPath":[true],"timeZone":"Europe/Berlin"}`))
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(mustLoc(t, "Europe/Berlin")).Format(time.DateOnly)
	if len(res.Groups) != 1 || res.Groups[0].Key != today {
		t.Errorf("day groups = %+v, want key %s", res.Groups, today)
	}
	res, err = en.Query(ctx, l, q(`{"group":["active","updatedAt"],"groupPath":[true,"`+today+`"],"timeZone":"Europe/Berlin"}`))
	if err != nil || res.Total != 4 {
		t.Errorf("rows of a day group: %+v, %v", res, err)
	}

	// Values for the picker.
	vals, err := en.Values(ctx, l, ValuesQuery{Field: "maxWeightKg"})
	if err != nil || fmt.Sprint(vals) != "[{<nil> 1} {25 1} {2000 1} {2500 1}]" {
		t.Errorf("values = %v, %v", vals, err)
	}
	vals, err = en.Values(ctx, l, ValuesQuery{Field: "code", Prefix: "a"})
	if err != nil || fmt.Sprint(vals) != "[{MANUAL 1} {PALLET_JACK 1}]" {
		t.Errorf("values with prefix = %v, %v", vals, err)
	}
}

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestEngineSave(t *testing.T) {
	ctx, en, s := testEngine(t)
	l := deviceTypes(t)
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	row, err := saveRow(ctx, en, l, SaveRequest{Values: vals(`{"code":"REACH","name":"Reach truck","maxWeightKg":"1400.5"}`)}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	if row["code"] != "REACH" || row["maxWeightKg"] != "1400.5" || row["active"] != true || row["version"] != int64(1) {
		t.Errorf("created = %v", row)
	}
	id := row["id"].(string)

	// Duplicate code.
	_, err = saveRow(ctx, en, l, SaveRequest{Values: vals(`{"code":"REACH","name":"Again"}`)}, "user:test")
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Fields["code"] != ReasonDuplicate {
		t.Errorf("duplicate: %v", err)
	}

	// Change: set name, clear the weight.
	row, err = saveRow(ctx, en, l, SaveRequest{ID: id, Version: 1, Values: vals(`{"name":"Reach","maxWeightKg":null}`)}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	if _, has := row["maxWeightKg"]; has || row["name"] != "Reach" || row["version"] != int64(2) {
		t.Errorf("changed = %v", row)
	}
	// Stale version.
	if _, err := saveRow(ctx, en, l, SaveRequest{ID: id, Version: 1, Values: vals(`{"name":"Late"}`)}, "user:test"); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("stale save: %v", err)
	}
	// No change: same version back, also checked.
	if row, err = saveRow(ctx, en, l, SaveRequest{ID: id, Version: 2, Values: vals(`{}`)}, "user:test"); err != nil || row["version"] != int64(2) {
		t.Errorf("empty save: %v %v", row, err)
	}
	if _, err := saveRow(ctx, en, l, SaveRequest{ID: id, Version: 1, Values: vals(`{}`)}, "user:test"); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("empty stale save: %v", err)
	}
	if _, err := saveRow(ctx, en, l, SaveRequest{ID: bson.NewObjectID().Hex(), Version: 1, Values: vals(`{"name":"x"}`)}, "user:test"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}

	// A device must name an existing device type (RefersTo).
	devices, _ := testCatalog(t).Get("base.device")
	if _, err := saveRow(ctx, en, devices, SaveRequest{Values: vals(`{"code":"FL-9","name":"Forklift 9","deviceType":"NOPE"}`)}, "user:test"); !errors.As(err, &ve) || ve.Fields["deviceType"] != ReasonNoReference {
		t.Errorf("device of an unknown type: %v", err)
	}
	dev, err := saveRow(ctx, en, devices, SaveRequest{Values: vals(`{"code":"FL-9","name":"Forklift 9","deviceType":"REACH"}`)}, "user:test")
	if err != nil || dev["deviceType"] != "REACH" {
		t.Fatalf("device: %v %v", dev, err)
	}
	if _, err := saveRow(ctx, en, devices, SaveRequest{ID: dev["id"].(string), Version: 1, Values: vals(`{"deviceType":"NOPE"}`)}, "user:test"); !errors.As(err, &ve) || ve.Fields["deviceType"] != ReasonNoReference {
		t.Errorf("device changed to an unknown type: %v", err)
	}

	// The history has both versions, by the user.
	oid, _ := bson.ObjectIDFromHex(id)
	n, err := s.DB().Collection("base.devicetype.history").CountDocuments(ctx, bson.D{{Key: "docId", Value: oid}, {Key: "changedBy", Value: "user:test"}})
	if err != nil || n != 2 {
		t.Errorf("history entries = %d, %v", n, err)
	}
}

// TestEngineDeleteAndHistory: delete with the reference check, a document's
// history, and queries as of a past time.
func TestEngineDeleteAndHistory(t *testing.T) {
	ctx, en, _ := testEngine(t)
	l := deviceTypes(t)
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	// tick returns a time between two changes (changedAt has milliseconds).
	tick := func() string {
		time.Sleep(5 * time.Millisecond)
		at := time.Now().UTC().Format(time.RFC3339Nano)
		time.Sleep(5 * time.Millisecond)
		return at
	}
	codesAsOf := func(asOf string) []string {
		res, err := en.Query(ctx, l, Query{AsOf: asOf})
		if err != nil {
			t.Fatal(err)
		}
		return codes(res.Rows)
	}

	before := tick()
	row, err := saveRow(ctx, en, l, SaveRequest{Values: vals(`{"code":"TEMP","name":"Temporary"}`)}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	id := row["id"].(string)
	created := tick()
	if _, err := saveRow(ctx, en, l, SaveRequest{ID: id, Version: 1, Values: vals(`{"name":"Renamed"}`)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	renamed := tick()

	// WEB is allowed for the ADMIN role: in use, not deleted.
	web, err := en.Query(ctx, l, Query{Filter: &Node{Field: "code", Op: OpEq, Value: json.RawMessage(`"WEB"`)}})
	if err != nil || len(web.Rows) != 1 {
		t.Fatalf("WEB: %v %v", web, err)
	}
	err = en.Delete(ctx, l, DeleteRequest{ID: web.Rows[0]["id"].(string), Version: web.Rows[0]["version"].(int64)}, "user:test")
	var ue *InUseError
	if !errors.As(err, &ue) || len(ue.Uses) != 1 || ue.Uses[0].Title != "Roles" || ue.Uses[0].Count != 1 {
		t.Errorf("delete WEB: %v", err)
	}
	// Stale version, unknown id.
	if err := en.Delete(ctx, l, DeleteRequest{ID: id, Version: 1}, "user:test"); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("stale delete: %v", err)
	}
	if err := en.Delete(ctx, l, DeleteRequest{ID: bson.NewObjectID().Hex(), Version: 1}, "user:test"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown delete: %v", err)
	}
	if err := en.Delete(ctx, l, DeleteRequest{ID: id, Version: 2}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if _, err := en.Row(ctx, l, id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row after delete: %v", err)
	}

	// History, newest first, also after the delete.
	h, err := en.History(ctx, l, id)
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, e := range h.Entries {
		ops = append(ops, fmt.Sprintf("%d:%s:%v", e.Version, e.Op, e.Row["name"]))
	}
	if fmt.Sprint(ops) != "[3:delete:Renamed 2:update:Renamed 1:create:Temporary]" || h.More {
		t.Errorf("history = %v", ops)
	}
	if e := h.Entries[2]; e.ChangedBy != "user:test" || e.ChangedAt == "" || e.Row["id"] != id {
		t.Errorf("create entry = %+v", e)
	}
	if _, err := en.History(ctx, l, bson.NewObjectID().Hex()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("history of unknown: %v", err)
	}

	// As of a time: the state then.
	if got := fmt.Sprint(codesAsOf(before)); got != "[FORKLIFT MANUAL PALLET_JACK WEB]" {
		t.Errorf("before create: %s", got)
	}
	if got := fmt.Sprint(codesAsOf(created)); got != "[FORKLIFT MANUAL PALLET_JACK TEMP WEB]" {
		t.Errorf("after create: %s", got)
	}
	if got := fmt.Sprint(codesAsOf(tick())); got != "[FORKLIFT MANUAL PALLET_JACK WEB]" {
		t.Errorf("after delete: %s", got)
	}
	res, err := en.Query(ctx, l, Query{AsOf: renamed, Search: "renamed", Totals: true})
	if err != nil || len(res.Rows) != 1 || res.Rows[0]["id"] != id || res.Rows[0]["version"] != int64(2) || res.Totals.Count != 1 {
		t.Errorf("search as of rename: %+v %v", res, err)
	}
	grouped, err := en.Query(ctx, l, Query{AsOf: created, Group: []string{"active"}})
	if err != nil || len(grouped.Groups) != 1 || grouped.Groups[0].Count != 5 {
		t.Errorf("groups as of create: %+v %v", grouped, err)
	}
	vs, err := en.Values(ctx, l, ValuesQuery{Field: "name", AsOf: created, Prefix: "temp"})
	if err != nil || len(vs) != 1 || vs[0].Value != "Temporary" {
		t.Errorf("values as of create: %v %v", vs, err)
	}
	r, err := en.RowAsOf(ctx, l, id, created)
	if err != nil || r["name"] != "Temporary" || r["version"] != int64(1) {
		t.Errorf("row as of create: %v %v", r, err)
	}
	if _, err := en.RowAsOf(ctx, l, id, before); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row before create: %v", err)
	}
	if _, err := en.RowAsOf(ctx, l, id, tick()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row after delete: %v", err)
	}
	var fe *FilterError
	if _, err := en.Query(ctx, l, Query{AsOf: "2026-13-01"}); !errors.As(err, &fe) || fe.Reason != ReasonAsOf {
		t.Errorf("bad asOf: %v", err)
	}
}

// saveRow is Engine.Save without the secret.
func saveRow(ctx context.Context, en *Engine, l *List, req SaveRequest, actor string) (Row, error) {
	row, _, err := en.Save(ctx, l, req, actor)
	return row, err
}
