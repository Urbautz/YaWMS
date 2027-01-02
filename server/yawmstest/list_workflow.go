package yawmstest

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("list.workflows", tbAction(listWorkflows))
}

// Moved from internal/list/workflow_integration_test.go.

// TestWorkflows (MongoDB): the creation of an item starts Maintain item
// masterdata (initial data), whose client tasks are done one after the
// other as the item gets its type, its measures and a handling unit type;
// a change trigger starts a system action, which the history of the record
// names; Only one per object; a delete trigger.
func listWorkflows(t *TB) {
	ctx, en, s := testEngine(t)
	cat := catalogOf(en)
	db := s.DB()
	get := func(id string) *list.List {
		l, ok := cat.Get(id)
		if !ok {
			t.Fatalf("no list %s", id)
		}
		return l
	}
	items, entries := get(store.CollItem), get(store.CollItemHUT)
	save := func(l *list.List, js string) list.Row {
		t.Helper()
		r, err := saveRow(ctx, en, l, list.SaveRequest{Values: values(t, js)}, "user:test")
		if err != nil {
			t.Fatalf("save %s: %v", js, err)
		}
		return r
	}
	change := func(l *list.List, r list.Row, js string) list.Row {
		t.Helper()
		r, err := saveRow(ctx, en, l, list.SaveRequest{ID: r["id"].(string), Version: r["version"].(int64), Values: values(t, js)}, "user:test")
		if err != nil {
			t.Fatalf("change %s: %v", js, err)
		}
		return r
	}
	reload := func(l *list.List, r list.Row) list.Row {
		t.Helper()
		r, err := en.Row(ctx, l, r["id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	type runStep struct {
		Step, Status, Message string
	}
	run := func(code string) (string, []runStep) {
		t.Helper()
		var r struct {
			Status string `bson:"status"`
		}
		if err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "code", Value: code}}).Decode(&r); err != nil {
			t.Fatalf("run %s: %v", code, err)
		}
		var steps []runStep
		cur, err := db.Collection(store.CollWorkflowRunStep).Find(ctx, bson.D{{Key: "run", Value: code}}, options.Find().SetSort(bson.D{{Key: "seq", Value: 1}}))
		if err != nil {
			t.Fatal(err)
		}
		var docs []bson.D
		if err := cur.All(ctx, &docs); err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			e := list.EncodeRow(d)
			st := runStep{Step: e["step"].(string), Status: e["status"].(string)}
			st.Message, _ = e["message"].(string)
			steps = append(steps, st)
		}
		return r.Status, steps
	}
	statuses := func(code string) string {
		t.Helper()
		status, steps := run(code)
		out := status + ":"
		for _, st := range steps {
			out += " " + st.Step + "=" + st.Status
			if st.Message != "" {
				out += "(" + st.Message + ")"
			}
		}
		return out
	}
	runsOf := func(r list.Row) []string { return rowCodes(r[store.WorkflowRunsField]) }
	var ve *list.ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }

	// A new item: the run of Maintain item masterdata, with the code from the
	// number range, in the item's first version.
	item := save(items, `{"company":"OWN","sku":"WF-1"}`)
	codes := runsOf(item)
	if len(codes) != 1 || item["version"] != int64(1) {
		t.Fatalf("new item: runs %v, version %v", codes, item["version"])
	}
	// YYYY-MM-xxxxxx: the month and an alphanumeric counter.
	if !regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9A-Z]{6}$`).MatchString(codes[0]) {
		t.Errorf("run code %q: not YYYY-MM-xxxxxx", codes[0])
	}
	first := runCounter(codes[0])
	if got := statuses(codes[0]); got != "active: ITEM_TYPE=active ITEM_MEASURES=waiting ITEM_HU_TYPES=waiting" {
		t.Errorf("new run = %s", got)
	}
	var wfRun list.Row
	runs := get(store.CollWorkflowRun)
	res, err := en.Query(ctx, runs, list.Query{Filter: &list.Node{Field: "code", Op: list.OpEq, Value: json.RawMessage(strconv.Quote(codes[0]))}, Limit: 10})
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("run list: %+v, %v", res, err)
	}
	wfRun = res.Rows[0]
	if wfRun["workflow"] != store.MaintainItemWorkflow || wfRun["trigger"] != "ITEM_CREATED" || wfRun["key"] != "WF-1" || wfRun["list"] != store.CollItem {
		t.Errorf("run = %v", wfRun)
	}
	if _, _, err := en.Save(ctx, runs, list.SaveRequest{ID: wfRun["id"].(string), Version: 1, Values: values(t, `{"key":"X"}`)}, "user:test"); err == nil {
		t.Error("a run was changed through its list")
	}

	// The steps are done one after the other.
	item = change(items, item, `{"description":[{"lang":"en","text":"Box"}]}`)
	if got := statuses(codes[0]); got != "active: ITEM_TYPE=active ITEM_MEASURES=waiting ITEM_HU_TYPES=waiting" {
		t.Errorf("other change = %s", got)
	}
	item = change(items, item, `{"itemType":"BEV_NONALCOHOLIC"}`)
	if got := statuses(codes[0]); got != "active: ITEM_TYPE=done ITEM_MEASURES=active ITEM_HU_TYPES=waiting" {
		t.Errorf("item type = %s", got)
	}
	item = change(items, item, `{"gross.lengthMm":300,"gross.widthMm":200,"gross.heightMm":100}`)
	if got := statuses(codes[0]); got != "active: ITEM_TYPE=done ITEM_MEASURES=done ITEM_HU_TYPES=active" {
		t.Errorf("measures = %s", got)
	}
	if _, _, err := en.Action(ctx, items, "assignHUTypes", list.ActionRequest{ID: item["id"].(string), Version: item["version"].(int64),
		Params: json.RawMessage(`{"rows":[{"hut":"EUR1","maxQty":10}]}`)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if got := statuses(codes[0]); got != "done: ITEM_TYPE=done ITEM_MEASURES=done ITEM_HU_TYPES=done" {
		t.Errorf("HU types = %s", got)
	}
	if item = reload(items, item); !slices.Equal(runsOf(item), codes) {
		t.Errorf("item runs = %v", runsOf(item))
	}

	// What an item has already is done at once; an entry of the item HU
	// types saved through its list finishes the run of its item.
	item2 := save(items, `{"company":"OWN","sku":"WF-2","itemType":"BEV_NONALCOHOLIC","gross.lengthMm":10,"gross.widthMm":10,"gross.heightMm":10}`)
	code2 := runsOf(item2)[0]
	if n := runCounter(code2); n != first+1 {
		t.Errorf("second run %s after %d", code2, first)
	}
	if got := statuses(code2); got != "active: ITEM_TYPE=done ITEM_MEASURES=done ITEM_HU_TYPES=active" {
		t.Errorf("complete item = %s", got)
	}
	save(entries, `{"company":"OWN","sku":"WF-2","hut":"EUR1","maxQty":5}`)
	if got := statuses(code2); got != "done: ITEM_TYPE=done ITEM_MEASURES=done ITEM_HU_TYPES=done" {
		t.Errorf("item HU type saved = %s", got)
	}

	// A workflow of its own: a change of the ABC class starts a system
	// action that sets the data check status, once per item.
	save(get(store.CollWorkflow), `{"code":"ABC","description":"ABC class changed"}`)
	save(get(store.CollWorkflowStep), `{"code":"ABC_STATUS","workflow":"ABC","seq":1,"title":"Can be received","type":"systemAction","list":"mas.item",
		"set":[{"field":"dataStatus","value":"receivable"},{"field":"thisSideUp","value":"true"}]}`)
	save(get(store.CollWorkflowStep), `{"code":"ABC_CHECK","workflow":"ABC","seq":2,"title":"Has a GTIN","type":"clientTask","list":"mas.item",
		"condition":"{\"field\":\"gtin\",\"op\":\"notEmpty\"}"}`)
	if _, err := saveRow(ctx, en, get(store.CollWorkflowStep), list.SaveRequest{Values: values(t, `{"code":"ABC_DUP","workflow":"ABC","seq":2,"title":"Twice","type":"clientTask","list":"mas.item",
		"condition":"{\"field\":\"gtin\",\"op\":\"notEmpty\"}"}`)}, "user:test"); !refused(err, "seq", list.ReasonDuplicate) {
		t.Errorf("same sequence: %v", err)
	}
	if _, err := saveRow(ctx, en, get(store.CollWorkflowTrigger), list.SaveRequest{Values: values(t, `{"code":"ABC_X","workflow":"ABC","list":"mas.item","event":"change"}`)},
		"user:test"); !refused(err, "fields", list.ReasonRequired) {
		t.Errorf("change trigger without property: %v", err)
	}
	save(get(store.CollWorkflowTrigger), `{"code":"ABC_CHANGED","workflow":"ABC","list":"mas.item","event":"change","fields":["abcClass"],"onePerObject":true}`)

	item = change(items, item, `{"gtin":"123"}`)
	if len(runsOf(item)) != 1 {
		t.Errorf("another property started a run: %v", runsOf(item))
	}
	item = change(items, item, `{"abcClass":"A"}`)
	abc := runsOf(item)
	if len(abc) != 2 || abc[0] != codes[0] {
		t.Fatalf("ABC class: runs %v", abc)
	}
	if got := statuses(abc[1]); got != "done: ABC_STATUS=done ABC_CHECK=done" {
		t.Errorf("ABC run = %s", got)
	}
	if item = reload(items, item); item["dataStatus"] != "receivable" || item["thisSideUp"] != true {
		t.Errorf("system action: %v %v", item["dataStatus"], item["thisSideUp"])
	}
	hist, err := en.History(ctx, items, item["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if e := hist.Entries[0]; e.ChangedBy != "workflow:ABC" || e.WorkflowRun != abc[1] || e.Version != item["version"] {
		t.Errorf("history of the system action = %+v", e)
	}
	if e := hist.Entries[1]; e.ChangedBy != "user:test" || e.WorkflowRun != "" {
		t.Errorf("history of the change = %+v", e)
	}
	item = change(items, item, `{"abcClass":"B"}`)
	if len(runsOf(item)) != 2 {
		t.Errorf("Only one per object: runs %v", runsOf(item))
	}

	// A system action that cannot be done keeps its message and is tried
	// again: the transition from shippable to new is allowed, an unknown
	// item type is not.
	save(get(store.CollWorkflow), `{"code":"BAD","description":"Cannot be done"}`)
	save(get(store.CollWorkflowStep), `{"code":"BAD_TYPE","workflow":"BAD","seq":1,"title":"Gone type","type":"systemAction","list":"mas.item",
		"set":[{"field":"itemType","value":"BEV_NONALCOHOLIC"}]}`)
	save(get(store.CollWorkflowTrigger), `{"code":"BAD_CHANGED","workflow":"BAD","list":"mas.item","event":"change","fields":["nestable"],"onePerObject":false}`)
	if _, err := db.Collection(store.CollItemType).UpdateOne(ctx, bson.D{{Key: "code", Value: "BEV_NONALCOHOLIC"}}, bson.D{{Key: "$set", Value: bson.D{{Key: "assignable", Value: false}}}}); err != nil {
		t.Fatal(err)
	}
	item3 := save(items, `{"company":"OWN","sku":"WF-3"}`)
	item3 = change(items, item3, `{"nestable":true}`)
	bad := runsOf(item3)
	if len(bad) != 2 {
		t.Fatalf("BAD runs: %v", bad)
	}
	if _, steps := run(bad[1]); len(steps) != 1 || steps[0].Status != store.RunActive || steps[0].Message == "" {
		t.Errorf("failed system action: %+v", steps)
	}
	if _, err := db.Collection(store.CollItemType).UpdateOne(ctx, bson.D{{Key: "code", Value: "BEV_NONALCOHOLIC"}}, bson.D{{Key: "$set", Value: bson.D{{Key: "assignable", Value: true}}}}); err != nil {
		t.Fatal(err)
	}
	item3 = change(items, item3, `{"gtin":"1"}`)
	if got := statuses(bad[1]); got != "done: BAD_TYPE=done" {
		t.Errorf("tried again = %s", got)
	}

	// A delete trigger: the run names the record that is gone.
	save(get(store.CollWorkflow), `{"code":"GONE","description":"Entry deleted"}`)
	save(get(store.CollWorkflowTrigger), `{"code":"HUT_DELETED","workflow":"GONE","list":"mas.itemhut","event":"delete","onePerObject":true}`)
	entry := save(entries, `{"company":"OWN","sku":"WF-3","hut":"EUR1","maxQty":5}`)
	if err := en.Delete(ctx, entries, list.DeleteRequest{ID: entry["id"].(string), Version: entry["version"].(int64)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	var gone struct {
		Status string        `bson:"status"`
		Record bson.ObjectID `bson:"record"`
		Key    string        `bson:"key"`
	}
	if err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "trigger", Value: "HUT_DELETED"}}).Decode(&gone); err != nil ||
		gone.Status != store.RunDone || gone.Record.Hex() != entry["id"] || gone.Key != "WF-3" {
		t.Errorf("delete run = %+v, %v", gone, err)
	}

	// The number range went up by one per run.
	var nr struct {
		Last string `bson:"last"`
	}
	if err := db.Collection(store.CollNumberRange).FindOne(ctx, bson.D{{Key: "code", Value: store.WorkflowRunRange}}).Decode(&nr); err != nil ||
		runCounter(nr.Last) != first+5 {
		t.Errorf("number range = %s, want %d (%v)", nr.Last, first+5, err)
	}
}

// runCounter is the counter of a run code (YYYY-MM-xxxxxx, alphanumeric), or
// of the last counter of the range; -1 if it has none.
func runCounter(code string) int64 {
	n, err := strconv.ParseInt(code[strings.LastIndex(code, "-")+1:], 36, 64)
	if err != nil {
		return -1
	}
	return n
}
