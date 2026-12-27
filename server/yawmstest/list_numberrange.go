package yawmstest

import (
	"errors"
	"regexp"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("list.numberRangeList", tbAction(listNumberRangeList))
}

// Moved from internal/list/numberrange_integration_test.go.

// TestNumberRangeList: a new range is flexible with a numeric counter; its
// last counter value is in the counter's characters, padded with a fixed
// length, which needs a length; the
// fields of the other types are dropped when the type changes, the time
// date with the date part; an SSCC needs its company prefix (without an
// extension digit it is 0) and goes on with the counter; the range of the
// workflow runs takes no separator / and cannot be deleted, but a UUID.
func listNumberRangeList(t *TB) {
	ctx, en, _ := testEngine(t)
	l, ok := catalogOf(en).Get(store.CollNumberRange)
	if !ok {
		t.Fatal("no list base.numberrange")
	}
	save := func(r list.Row, js string) (list.Row, error) {
		t.Helper()
		req := list.SaveRequest{Values: values(t, js)}
		if r != nil {
			req.ID, req.Version = r["id"].(string), r["version"].(int64)
		}
		return saveRow(ctx, en, l, req, "user:test")
	}
	refused := func(err error, field, reason string) {
		t.Helper()
		var ve *list.ValidationError
		if !errors.As(err, &ve) || ve.Fields[field] != reason {
			t.Errorf("%v, want %s %s", err, field, reason)
		}
	}

	r, err := save(nil, `{"code":"GR","prefix":"GR","separator":"-","datePart":"YYYY","fixedLength":true,"length":6}`)
	if err != nil {
		t.Fatal(err)
	}
	if r["type"] != store.RangeFlexible || r["counter"] != store.CounterNumeric || r["last"] != nil {
		t.Errorf("new: %v", r)
	}
	if _, has := r["ssccExtension"]; has {
		t.Errorf("new flexible range has ssccExtension: %v", r)
	}
	n, err := storeOf(en).NextNumber(ctx, "GR", "user:test")
	if err != nil || n != "GR-"+time.Now().Format("2006")+"-000001" {
		t.Errorf("NextNumber: %q %v", n, err)
	}
	if r, err = en.Row(ctx, l, r["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if r["last"] != "000001" {
		t.Errorf("last: %v, want 000001", r["last"])
	}

	// No date part: no period.
	if r, err = save(r, `{"datePart":null}`); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"datePart", "period"} {
		if _, has := r[f]; has {
			t.Errorf("without date part: %s = %v", f, r[f])
		}
	}

	_, err = save(r, `{"type":"sscc"}`)
	refused(err, "ssccCompanyPrefix", list.ReasonRequired)
	if r, err = save(r, `{"type":"sscc","ssccCompanyPrefix":"4012345"}`); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"prefix", "separator", "counter", "fixedLength", "length"} {
		if _, has := r[f]; has {
			t.Errorf("SSCC: %s = %v", f, r[f])
		}
	}
	if n, err := storeOf(en).NextNumber(ctx, "GR", "user:test"); err != nil || n != "040123450000000023" {
		t.Errorf("SSCC without extension digit: %q %v", n, err)
	}
	_, err = save(r, `{"last":"1000000000"}`)
	refused(err, "last", list.ReasonTooLarge)

	// The last counter value in the counter's characters.
	hx, err := save(nil, `{"code":"HX","counter":"hex","last":"A3F"}`)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := storeOf(en).NextNumber(ctx, "HX", "user:test"); err != nil || n != "A40" {
		t.Errorf("HX: %q %v, want A40", n, err)
	}
	if hx, err = en.Row(ctx, l, hx["id"].(string)); err != nil {
		t.Fatal(err)
	}
	_, err = save(hx, `{"counter":"numeric"}`)
	refused(err, "last", list.ReasonInvalid)
	_, err = save(hx, `{"fixedLength":true}`)
	refused(err, "length", list.ReasonRequired)
	if hx, err = save(hx, `{"fixedLength":true,"length":6}`); err != nil {
		t.Fatal(err)
	}
	if n, err := storeOf(en).NextNumber(ctx, "HX", "user:test"); err != nil || n != "000A41" {
		t.Errorf("HX fixed: %q %v, want 000A41", n, err)
	}
	if hx, err = en.Row(ctx, l, hx["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if _, err = save(hx, `{"fixedLength":false}`); err != nil {
		t.Fatal(err)
	}
	if hx, err = en.Row(ctx, l, hx["id"].(string)); err != nil || hx["length"] != nil {
		t.Errorf("not fixed: length %v %v", hx["length"], err)
	}

	// A last counter value entered on a range that has given out none: the
	// next number goes on from it.
	wf, err := save(nil, `{"code":"WF","prefix":"WF","separator":"-","datePart":"YYYYMM","counter":"safe","fixedLength":true,"length":6,"last":"A3F"}`)
	if err != nil {
		t.Fatal(err)
	}
	month := time.Now().Format("200601")
	if n, err := storeOf(en).NextNumber(ctx, "WF", "user:test"); err != nil || n != "WF-"+month+"-000A3G" {
		t.Errorf("WF after A3F: %q %v, want WF-%s-000A3G", n, err, month)
	}
	// The last number is of an earlier month: the counter starts again,
	// unless a value is entered, which counts for today.
	oldMonth := func() {
		t.Helper()
		if _, err := storeOf(en).DB().Collection(store.CollNumberRange).UpdateOne(ctx, bson.D{{Key: "code", Value: "WF"}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "period", Value: "202001"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	oldMonth()
	if n, err := storeOf(en).NextNumber(ctx, "WF", "user:test"); err != nil || n != "WF-"+month+"-000001" {
		t.Errorf("WF in a new month: %q %v, want WF-%s-000001", n, err, month)
	}
	oldMonth()
	if wf, err = en.Row(ctx, l, wf["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if wf, err = save(wf, `{"last":"B22"}`); err != nil || wf["period"] != nil {
		t.Fatalf("WF last B22: period %v %v", wf["period"], err)
	}
	if n, err := storeOf(en).NextNumber(ctx, "WF", "user:test"); err != nil || n != "WF-"+month+"-000B23" {
		t.Errorf("WF after B22: %q %v, want WF-%s-000B23", n, err, month)
	}

	var doc struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := storeOf(en).DB().Collection(store.CollNumberRange).FindOne(ctx, bson.D{{Key: "code", Value: store.WorkflowRunRange}}).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	wr, err := en.Row(ctx, l, doc.ID.Hex())
	if err != nil {
		t.Fatal(err)
	}
	_, err = save(wr, `{"separator":"/"}`)
	refused(err, "separator", list.ReasonNotForCodes)
	// 11 + 1 + 8 + 1 + 12 characters: 33, one too many; 32 fit.
	_, err = save(wr, `{"prefix":"WORKFLOWRUN","separator":"-","datePart":"YYYYMMDD","fixedLength":true,"length":12}`)
	refused(err, "length", list.ReasonTooLarge)
	if wr, err = save(wr, `{"prefix":"WORKFLOWRU","separator":"-","datePart":"YYYYMMDD","fixedLength":true,"length":12}`); err != nil {
		t.Fatalf("32 characters: %v", err)
	}
	if err := en.Delete(ctx, l, list.DeleteRequest{ID: doc.ID.Hex(), Version: wr["version"].(int64)}, "user:test"); !errors.Is(err, list.ErrLocked) {
		t.Errorf("delete WORKFLOW_RUN: %v, want locked", err)
	}

	// A UUID is a code: 32 hex digits, without the dashes.
	if _, err = save(wr, `{"type":"uuid7"}`); err != nil {
		t.Fatalf("WORKFLOW_RUN as UUID: %v", err)
	}
	run, err := storeOf(en).NextNumber(ctx, store.WorkflowRunRange, "user:test")
	if err != nil || !regexp.MustCompile(`^[A-Z0-9][A-Z0-9_.-]{0,31}$`).MatchString(run) || len(run) != 32 {
		t.Errorf("run code %q %v: not a code", run, err)
	}
}
