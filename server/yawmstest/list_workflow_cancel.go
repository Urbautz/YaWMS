package yawmstest

import (
	"encoding/json"
	"errors"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("list.workflowCancel", tbAction(listWorkflowCancel))
}

// Moved from internal/list/workflow_cancel_integration_test.go.

// TestWorkflowCancel (MongoDB): Cancel workflow and Restart workflow of a
// run of Maintain item masterdata, as the steps that are done allow them:
// forbidden, after a warning, or always.
func listWorkflowCancel(t *TB) {
	ctx, en, s := testEngine(t)
	db := s.DB()
	get := func(id string) *list.List {
		l, ok := catalogOf(en).Get(id)
		if !ok {
			t.Fatalf("no list %s", id)
		}
		return l
	}
	items, runs, steps := get(store.CollItem), get(store.CollWorkflowRun), get(store.CollWorkflowStep)
	var ve *list.ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }
	save := func(l *list.List, req list.SaveRequest) list.Row {
		t.Helper()
		r, err := saveRow(ctx, en, l, req, "user:test")
		if err != nil {
			t.Fatalf("save %s: %v", l.ID, err)
		}
		return r
	}
	runRow := func(code string) list.Row {
		t.Helper()
		var d bson.D
		if err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "code", Value: code}}).Decode(&d); err != nil {
			t.Fatalf("run %s: %v", code, err)
		}
		r := list.EncodeRow(d)
		return r
	}
	statuses := func(code string) string {
		t.Helper()
		var docs []bson.D
		cur, err := db.Collection(store.CollWorkflowRunStep).Find(ctx, bson.D{{Key: "run", Value: code}}, options.Find().SetSort(bson.D{{Key: "seq", Value: 1}}))
		if err != nil || cur.All(ctx, &docs) != nil {
			t.Fatalf("steps of %s: %v", code, err)
		}
		out := runRow(code)["status"].(string) + ":"
		for _, d := range docs {
			e := list.EncodeRow(d)
			out += " " + e["step"].(string) + "=" + e["status"].(string)
		}
		return out
	}
	act := func(name, code, params string) error {
		t.Helper()
		r := runRow(code)
		req := list.ActionRequest{ID: r["id"].(string), Version: r["version"].(int64)}
		if params != "" {
			req.Params = json.RawMessage(params)
		}
		_, _, err := en.Action(ctx, runs, name, req, "user:test")
		return err
	}
	data := func(code string) list.CancelData {
		t.Helper()
		out, err := en.ActionData(ctx, runs, "cancel", runRow(code)["id"].(string))
		if err != nil {
			t.Fatalf("data of %s: %v", code, err)
		}
		return out.(list.CancelData)
	}
	policy := func(cancel, warning string) error {
		t.Helper()
		var d bson.D
		if err := db.Collection(store.CollWorkflowStep).FindOne(ctx, bson.D{{Key: "code", Value: "ITEM_TYPE"}}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		st := list.EncodeRow(d)
		js := `{"cancel":"` + cancel + `"`
		if warning != "" {
			js += `,"cancelWarning":"` + warning + `"`
		}
		_, err := saveRow(ctx, en, steps, list.SaveRequest{ID: st["id"].(string), Version: st["version"].(int64), Values: values(t, js+"}")}, "user:test")
		return err
	}

	// The seeded steps allow it.
	item := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"WF-C1"}`)})
	first := rowCodes(item[store.WorkflowRunsField])[0]
	item = save(items, list.SaveRequest{ID: item["id"].(string), Version: item["version"].(int64), Values: values(t, `{"itemType":"BEV_NONALCOHOLIC"}`)})
	if d := data(first); len(d.Forbidden) != 0 || len(d.Warnings) != 0 {
		t.Errorf("seeded: %+v", d)
	}

	// Forbidden once Select Item Type is done.
	if err := policy(store.CancelForbidden, ""); err != nil {
		t.Fatal(err)
	}
	if d := data(first); len(d.Forbidden) != 1 || d.Forbidden[0].Step != "ITEM_TYPE" || d.Forbidden[0].Status != store.RunDone {
		t.Errorf("forbidden: %+v", d)
	}
	for _, name := range []string{"cancel", "restart"} {
		if err := act(name, first, `{"confirmed":true}`); !refused(err, "steps", list.ReasonCancelForbidden) {
			t.Errorf("%s while forbidden: %v", name, err)
		}
	}

	// With a warning: it needs the text, and the user confirms it.
	if err := policy(store.CancelWarning, ""); !refused(err, "cancelWarning", list.ReasonRequired) {
		t.Errorf("warning without its text: %v", err)
	}
	if err := policy(store.CancelWarning, "The item type was chosen."); err != nil {
		t.Fatal(err)
	}
	if d := data(first); len(d.Warnings) != 1 || d.Warnings[0].Warning != "The item type was chosen." || d.Warnings[0].Title != "Select Item Type" {
		t.Errorf("warning: %+v", d)
	}
	if err := act("restart", first, ""); !refused(err, "confirmed", list.ReasonRequired) {
		t.Errorf("restart not confirmed: %v", err)
	}

	// Restart: the old run is cancelled with the steps not done, the new one
	// names it and has done what holds already; the item has the new run
	// instead of the old one.
	if err := act("restart", first, `{"confirmed":true}`); err != nil {
		t.Fatal(err)
	}
	if got := statuses(first); got != "cancelled: ITEM_TYPE=done ITEM_MEASURES=cancelled ITEM_HU_TYPES=cancelled" {
		t.Errorf("restarted run = %s", got)
	}
	item, err := en.Row(ctx, items, item["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	codes := rowCodes(item[store.WorkflowRunsField])
	if len(codes) != 1 || codes[0] == first {
		t.Fatalf("item runs %v", codes)
	}
	second := codes[0]
	if got := statuses(second); got != "active: ITEM_TYPE=done ITEM_MEASURES=active ITEM_HU_TYPES=waiting" {
		t.Errorf("new run = %s", got)
	}
	if r := runRow(second); r["restartOf"] != first || r["trigger"] != "ITEM_CREATED" {
		t.Errorf("new run: %v", r)
	}
	if r := runRow(first); r["cancelledAt"] == nil {
		t.Errorf("cancelled run: %v", r)
	}

	// Allowed again: the warning goes with it; Cancel ends the run. A run
	// that is not active cannot be cancelled or restarted.
	if err := policy(store.CancelAllowed, ""); err != nil {
		t.Fatal(err)
	}
	var st struct {
		Warning *string `bson:"cancelWarning"`
	}
	if err := db.Collection(store.CollWorkflowStep).FindOne(ctx, bson.D{{Key: "code", Value: "ITEM_TYPE"}}).Decode(&st); err != nil || st.Warning != nil {
		t.Errorf("warning kept: %v %v", st.Warning, err)
	}
	if err := act("cancel", second, ""); err != nil {
		t.Fatal(err)
	}
	if got := statuses(second); got != "cancelled: ITEM_TYPE=done ITEM_MEASURES=cancelled ITEM_HU_TYPES=cancelled" {
		t.Errorf("cancelled run = %s", got)
	}
	for _, name := range []string{"cancel", "restart"} {
		if err := act(name, second, ""); !refused(err, "status", list.ReasonNotActive) {
			t.Errorf("%s of a cancelled run: %v", name, err)
		}
	}
	if _, err := en.ActionData(ctx, runs, "cancel", runRow(second)["id"].(string)); !refused(err, "status", list.ReasonNotActive) {
		t.Errorf("data of a cancelled run: %v", err)
	}
	// Cancel takes the run out of the item, in a change named after the run.
	if item, _ = en.Row(ctx, items, item["id"].(string)); len(rowCodes(item[store.WorkflowRunsField])) != 0 {
		t.Errorf("item runs after cancel: %v", item[store.WorkflowRunsField])
	}
	h, err := en.History(ctx, items, item["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if last := h.Entries[0]; last.WorkflowRun != second || last.ChangedBy != "user:test" {
		t.Errorf("history of the cancel: %+v", last)
	}

	// A restart needs the object.
	gone := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"WF-C2"}`)})
	run := rowCodes(gone[store.WorkflowRunsField])[0]
	if err := en.Delete(ctx, items, list.DeleteRequest{ID: gone["id"].(string), Version: gone["version"].(int64)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if err := act("restart", run, ""); !refused(err, "record", list.ReasonObjectGone) {
		t.Errorf("restart without the object: %v", err)
	}
	if err := act("cancel", run, ""); err != nil {
		t.Errorf("cancel without the object: %v", err)
	}
}
