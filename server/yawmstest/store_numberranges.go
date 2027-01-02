package yawmstest

import (
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("store.nextNumber", tbAction(storeNextNumber))
	register("store.upgradeNumberRange", tbAction(storeUpgradeNumberRange))
	register("store.upgradeWorkflowRunRange", tbAction(storeUpgradeWorkflowRunRange))
}

// Moved from internal/store/numberranges_integration_test.go.

// TestNextNumber: each type gives out its numbers; a counting range keeps
// the counter (and its period) with a history entry per number, a UUID
// changes nothing, and numbers drawn at once are all different.
func storeNextNumber(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	period := time.Now().Format("2006")
	for code, set := range map[string]bson.D{
		"FLEX": {e("type", store.RangeFlexible), e("prefix", "WE"), e("separator", "-"), e("datePart", store.DateYear), e("counter", store.CounterNumeric), e("fixedLength", true), e("length", int64(4))},
		"SSCC": {e("type", store.RangeSSCC), e("ssccExtension", int64(1)), e("ssccCompanyPrefix", "0614141"), e("last", "123456788")},
		"UUID": {e("type", store.RangeUUID)},
		"UID7": {e("type", store.RangeUUID7)},
		"HEX":  {e("type", store.RangeFlexible), e("counter", store.CounterHex), e("fixedLength", true), e("length", int64(1)), e("last", "E")},
	} {
		if _, err := s.InsertVersioned(ctx, store.CollNumberRange, append(bson.D{e("code", code)}, set...), "test"); err != nil {
			t.Fatalf("%s: %v", code, err)
		}
	}
	next := func(code string) string {
		t.Helper()
		n, err := s.NextNumber(ctx, code, "test")
		if err != nil {
			t.Fatalf("%s: %v", code, err)
		}
		return n
	}
	if a, b := next("FLEX"), next("FLEX"); a != "WE-"+period+"-0001" || b != "WE-"+period+"-0002" {
		t.Errorf("FLEX: %s %s", a, b)
	}
	if n := next("SSCC"); n != "106141411234567897" {
		t.Errorf("SSCC: %s", n)
	}
	if n := next("HEX"); n != "F" {
		t.Errorf("HEX: %s", n)
	}
	if _, err := s.NextNumber(ctx, "HEX", "test"); !errors.Is(err, store.ErrRangeExhausted) {
		t.Errorf("HEX after F: %v, want exhausted", err)
	}
	uuid := regexp.MustCompile(`^[0-9A-F]{12}[47][0-9A-F]{3}[89AB][0-9A-F]{15}$`)
	for _, code := range []string{"UUID", "UID7"} {
		if n := next(code); !uuid.MatchString(n) {
			t.Errorf("%s: %s", code, n)
		}
	}
	if _, err := s.NextNumber(ctx, "NONE", "test"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("NONE: %v, want not found", err)
	}

	var flex store.NumberRange
	if err := db.Collection(store.CollNumberRange).FindOne(ctx, bson.D{e("code", "FLEX")}).Decode(&flex); err != nil {
		t.Fatal(err)
	}
	if flex.Last != "0002" || flex.Period != period || flex.Version != 3 {
		t.Errorf("FLEX after two: %+v", flex)
	}
	if n, err := db.Collection(store.CollNumberRange+".history").CountDocuments(ctx, bson.D{e("docId", flex.ID)}); err != nil || n != 3 {
		t.Errorf("FLEX history: %d %v, want 3", n, err)
	}
	var uid store.NumberRange
	if err := db.Collection(store.CollNumberRange).FindOne(ctx, bson.D{e("code", "UUID")}).Decode(&uid); err != nil || uid.Version != 1 {
		t.Errorf("UUID: %+v %v, want unchanged", uid, err)
	}

	// At once: no number twice, none left out.
	const k = 20
	var wg sync.WaitGroup
	got := make(chan string, k)
	for range k {
		wg.Go(func() {
			n, err := s.NextNumber(ctx, "FLEX", "test")
			if err != nil {
				t.Error(err)
			}
			got <- n
		})
	}
	wg.Wait()
	close(got)
	seen := map[string]bool{}
	for n := range got {
		if seen[n] {
			t.Errorf("FLEX: %s twice", n)
		}
		seen[n] = true
	}
	if !seen["WE-"+period+"-0022"] {
		t.Errorf("FLEX at once: %v, want up to 0022", seen)
	}
}

// TestUpgradeNumberRange: v2 makes a range of v1 flexible with a numeric
// counter, so it goes on with the same numbers; v3 removes the time zone;
// v4 writes number as last, in the counter's characters, and gives a range
// with a length fixedLength. A second run changes nothing.
func storeUpgradeNumberRange(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollNumberRange), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	std := func(version int64) bson.D {
		return bson.D{e("createdAt", at), e("updatedAt", at), e("version", version)}
	}
	if _, err := db.Collection(store.CollNumberRange).InsertMany(ctx, []any{
		append(bson.D{e("code", "OLD"), e("number", int64(17))}, std(5)...),
		append(bson.D{e("code", "V2"), e("type", store.RangeFlexible), e("counter", store.CounterNumeric), e("datePart", store.DateYear),
			e("timeZone", "Europe/Berlin"), e("length", int64(4)), e("number", int64(5)), e("period", "2026")}, std(2)...),
		append(bson.D{e("code", "HEX"), e("type", store.RangeFlexible), e("counter", store.CounterHex), e("number", int64(255))}, std(3)...),
		append(bson.D{e("code", "NEW"), e("type", store.RangeFlexible), e("counter", store.CounterHex), e("number", int64(0))}, std(1)...),
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeNumberRange(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	for code, want := range map[string]bson.M{
		"OLD": {"type": store.RangeFlexible, "counter": store.CounterNumeric, "last": "17", "version": int64(6)},
		"V2":  {"fixedLength": true, "length": int64(4), "last": "0005", "version": int64(3)},
		"HEX": {"last": "FF", "version": int64(4)},
		"NEW": {"version": int64(2)},
	} {
		var got bson.M
		if err := db.Collection(store.CollNumberRange).FindOne(ctx, bson.D{e("code", code)}).Decode(&got); err != nil {
			t.Fatal(err)
		}
		for _, gone := range []string{"number", "timeZone"} {
			if _, has := got[gone]; has {
				t.Errorf("%s: still has %s", code, gone)
			}
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s = %v, want %v", code, k, got[k], v)
			}
		}
		if _, has := got["last"]; has != (want["last"] != nil) {
			t.Errorf("%s: last %v", code, got["last"])
		}
	}
	if n, err := s.NextNumber(ctx, "OLD", "test"); err != nil || n != "18" {
		t.Errorf("next: %q %v, want 18", n, err)
	}
}

// storeUpgradeWorkflowRunRange: v6 gives WORKFLOW_RUN as YaWMS created it
// (numeric, 1, 2, …) the numbers YYYY-MM-xxxxxx, starting again at 000001;
// one an admin changed stays as it is. A second run changes nothing.
func storeUpgradeWorkflowRunRange(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	coll := db.Collection(store.CollNumberRange)
	at := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	old := func(code string, more ...bson.E) bson.D {
		return append(bson.D{e("code", code), e("type", store.RangeFlexible), e("counter", store.CounterNumeric), e("last", "245"),
			e("createdAt", at), e("updatedAt", at), e("version", int64(7))}, more...)
	}
	if _, err := coll.DeleteMany(ctx, bson.D{e("code", store.WorkflowRunRange)}); err != nil {
		t.Fatal(err)
	}
	if _, err := coll.InsertOne(ctx, old(store.WorkflowRunRange)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := runUpgrade(ctx, s, store.CollNumberRange, 5); err != nil {
			t.Fatal(err)
		}
	}
	var got bson.M
	if err := coll.FindOne(ctx, bson.D{e("code", store.WorkflowRunRange)}).Decode(&got); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]any{"separator": "-", "datePart": store.DateMonthDash, "counter": store.CounterAlphanumeric,
		"fixedLength": true, "length": int32(6), "version": int64(8)} {
		if got[k] != v {
			t.Errorf("%s = %v (%T), want %v", k, got[k], got[k], v)
		}
	}
	if _, has := got["last"]; has {
		t.Errorf("last %v: the counter must start again", got["last"])
	}
	month := time.Now().Format("2006-01")
	for _, want := range []string{month + "-000001", month + "-000002"} {
		if n, err := s.NextNumber(ctx, store.WorkflowRunRange, "test"); err != nil || n != want {
			t.Errorf("next: %q %v, want %s", n, err, want)
		}
	}

	// Changed by an admin: as it is.
	if _, err := coll.DeleteMany(ctx, bson.D{e("code", store.WorkflowRunRange)}); err != nil {
		t.Fatal(err)
	}
	if _, err := coll.InsertOne(ctx, old(store.WorkflowRunRange, e("prefix", "WF"))); err != nil {
		t.Fatal(err)
	}
	if err := runUpgrade(ctx, s, store.CollNumberRange, 5); err != nil {
		t.Fatal(err)
	}
	if n, err := s.NextNumber(ctx, store.WorkflowRunRange, "test"); err != nil || n != "WF246" {
		t.Errorf("changed range: next %q %v, want WF246", n, err)
	}
}
