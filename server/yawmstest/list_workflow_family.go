package yawmstest

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("list.itemFamilies", tbAction(listItemFamilies))
}

// listItemFamilies (MongoDB): Maintain item family (initial data). A change
// of the measures or weights of an item of a family starts a run that waits
// for its approval in My tasks. The approval shows the changed fields and
// how many items and HU types it is about. Approved, it copies the changed
// fields to the other items of the family and, if asked to, assigns or
// updates the item's HU types on them. Its own writes start no further
// runs. Runs of one family run oldest first, whatever order they are
// approved in. A rejected run changes nothing. A loop stops at the first
// item it cannot update, and Retry workflow finishes it once the item is
// fixed. Only a role the approval is assigned to has the task.
func listItemFamilies(t *TB) {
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
	items, entries, tasks, runs := get(store.CollItem), get(store.CollItemHUT), get(list.ListMyTasks), get(store.CollWorkflowRun)
	save := func(l *list.List, js string) list.Row {
		t.Helper()
		r, err := saveRow(ctx, en, l, list.SaveRequest{Values: values(t, js)}, "user:test")
		if err != nil {
			t.Fatalf("save %s: %v", js, err)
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
	change := func(l *list.List, r list.Row, js string) list.Row {
		t.Helper()
		r = reload(l, r)
		r, err := saveRow(ctx, en, l, list.SaveRequest{ID: r["id"].(string), Version: r["version"].(int64), Values: values(t, js)}, "user:test")
		if err != nil {
			t.Fatalf("change %s: %v", js, err)
		}
		return r
	}
	// familyRuns are the runs of Maintain item family of the item, oldest first.
	familyRuns := func(r list.Row) []string {
		t.Helper()
		oid, _ := bson.ObjectIDFromHex(r["id"].(string))
		var docs []struct {
			Code string `bson:"code"`
		}
		cur, err := db.Collection(store.CollWorkflowRun).Find(ctx, bson.D{{Key: "record", Value: oid}, {Key: "workflow", Value: store.MaintainFamilyWorkflow}},
			options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		if err != nil {
			t.Fatal(err)
		}
		if err := cur.All(ctx, &docs); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range docs {
			out = append(out, d.Code)
		}
		return out
	}
	statuses := func(code string) string {
		t.Helper()
		var r struct {
			Status string `bson:"status"`
		}
		if err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "code", Value: code}}).Decode(&r); err != nil {
			t.Fatalf("run %s: %v", code, err)
		}
		cur, err := db.Collection(store.CollWorkflowRunStep).Find(ctx, bson.D{{Key: "run", Value: code}}, options.Find().SetSort(bson.D{{Key: "seq", Value: 1}}))
		if err != nil {
			t.Fatal(err)
		}
		var docs []bson.D
		if err := cur.All(ctx, &docs); err != nil {
			t.Fatal(err)
		}
		out := r.Status + ":"
		for _, d := range docs {
			e := list.EncodeRow(d)
			out += fmt.Sprintf(" %s=%s", e["step"], e["status"])
			if m, _ := e["message"].(string); m != "" {
				out += "(" + m + ")"
			}
		}
		return out
	}
	// task returns the open approval of the run in My tasks of role ("": no role).
	task := func(role, run string) list.Row {
		t.Helper()
		c := ctx
		if role != "" {
			c = list.WithRole(ctx, role)
		}
		res, err := en.Query(c, tasks, list.Query{Filter: node(t, `{"field":"run","op":"eq","value":"`+run+`"}`), Limit: 10})
		if err != nil {
			t.Fatalf("my tasks: %v", err)
		}
		for _, r := range res.Rows {
			if r["type"] == store.StepApproval {
				return r
			}
		}
		return nil
	}
	decide := func(run, decision string, huts bool) {
		t.Helper()
		tk := task("", run)
		if tk == nil {
			t.Fatalf("run %s has no approval in My tasks", run)
		}
		params := fmt.Sprintf(`{"decision":%q,"params":{"huts":%v}}`, decision, huts)
		row, _, err := en.Action(ctx, tasks, "approve", list.ActionRequest{ID: tk["id"].(string), Version: tk["version"].(int64), Params: json.RawMessage(params)}, "user:test")
		if err != nil {
			t.Fatalf("%s run %s: %v", decision, run, err)
		}
		if row != nil {
			t.Errorf("the task is still in My tasks: %v", row)
		}
	}
	weight := func(r list.Row) any { return reload(items, r)["grossWeightMg"] }
	hut := func(sku, code string) list.Row {
		t.Helper()
		res, err := en.Query(ctx, entries, list.Query{Filter: node(t, `{"op":"and","items":[{"field":"sku","op":"eq","value":"`+sku+`"},{"field":"hut","op":"eq","value":"`+code+`"}]}`)})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Rows) == 0 {
			return nil
		}
		return res.Rows[0]
	}

	// The family SHIRTS: A with a HU type, B with another quantity of it, C
	// without; D is of another family, E of none.
	a := save(items, `{"company":"OWN","sku":"FAM-A","family":"SHIRTS","gtin":"111","netWeightMg":100,"grossWeightMg":1000,
		"gross.lengthMm":300,"gross.widthMm":200,"gross.heightMm":100}`)
	b := save(items, `{"company":"OWN","sku":"FAM-B","family":"SHIRTS","gtin":"222","grossWeightMg":900}`)
	c := save(items, `{"company":"OWN","sku":"FAM-C","family":"SHIRTS","netWeightMg":500,"grossWeightMg":800}`)
	d := save(items, `{"company":"OWN","sku":"FAM-D","family":"PANTS","grossWeightMg":700}`)
	e := save(items, `{"company":"OWN","sku":"FAM-E","grossWeightMg":600}`)
	save(entries, `{"company":"OWN","sku":"FAM-A","hut":"EUR1","maxQty":10,"pattern":"2 layers"}`)
	save(entries, `{"company":"OWN","sku":"FAM-B","hut":"EUR1","maxQty":3}`)
	for _, r := range []list.Row{a, b, c, d, e} {
		if got := familyRuns(r); len(got) != 0 {
			t.Errorf("%s: a new item started family runs %v", r["sku"], got)
		}
	}

	// A change of another field starts none; an item without a family none.
	change(items, a, `{"gtin":"112"}`)
	change(items, e, `{"grossWeightMg":650}`)
	if got := append(familyRuns(a), familyRuns(e)...); len(got) != 0 {
		t.Errorf("runs of other changes: %v", got)
	}

	// 1. A's gross weight and length change: a run waits for its approval.
	change(items, a, `{"grossWeightMg":1200,"gross.lengthMm":320}`)
	runsA := familyRuns(a)
	if len(runsA) != 1 {
		t.Fatalf("A's family runs: %v", runsA)
	}
	r1 := runsA[0]
	if got := statuses(r1); got != "active: FAMILY_APPROVE=active FAMILY_ITEMS=waiting FAMILY_COPY=waiting FAMILY_HUTS=waiting FAMILY_HUT_UPSERT=waiting" {
		t.Errorf("new run = %s", got)
	}
	tk := task("", r1)
	if tk == nil {
		t.Fatalf("run %s: no approval in My tasks", r1)
	}
	if m := tasks.Meta(); !slices.ContainsFunc(m.Actions, func(a list.Action) bool { return a.Name == "approve" && a.Dialog == "workflowApproval" }) {
		t.Errorf("My tasks has no Approve: %+v", m.Actions)
	}
	raw, err := en.ActionData(ctx, tasks, "approve", tk["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	data := raw.(list.ApprovalData)
	var changed []string
	for _, ch := range data.Changes {
		changed = append(changed, fmt.Sprintf("%s:%v>%v", ch.Field.Name, ch.Before, ch.After))
	}
	if got := strings.Join(changed, " "); got != "grossWeightMg:1000>1200 gross.lengthMm:300>320" {
		t.Errorf("approval changes = %s", got)
	}
	if data.Changes[0].Field.Title != "Gross weight" || data.Key != "FAM-A" || data.List != store.CollItem {
		t.Errorf("approval = %+v", data)
	}
	var loops []string
	for _, l := range data.Loops {
		loops = append(loops, fmt.Sprintf("%s=%d", l.Step, l.Count))
	}
	if got := strings.Join(loops, " "); got != "FAMILY_ITEMS=2 FAMILY_HUTS=1" {
		t.Errorf("approval loops = %s", got)
	}
	if len(data.Params) != 1 || data.Params[0].Name != "huts" {
		t.Errorf("approval params = %+v", data.Params)
	}

	// Approved with the HU types: B and C get the weight and the length, not
	// A's GTIN; B's HU type is updated, C gets it; D and E stay; no run of
	// the copies.
	decide(r1, store.DecisionApproved, true)
	if got := statuses(r1); got != "done: FAMILY_APPROVE=done FAMILY_ITEMS=done FAMILY_COPY=done FAMILY_HUTS=done FAMILY_HUT_UPSERT=done" {
		t.Errorf("approved = %s", got)
	}
	for _, r := range []list.Row{b, c} {
		got := reload(items, r)
		if got["grossWeightMg"] != int64(1200) || got["gross.lengthMm"] != int64(320) {
			t.Errorf("%s: weight %v, length %v", r["sku"], got["grossWeightMg"], got["gross.lengthMm"])
		}
		if runs := familyRuns(r); len(runs) != 0 {
			t.Errorf("%s: the copy started runs %v", r["sku"], runs)
		}
	}
	if got := reload(items, b)["gtin"]; got != "222" {
		t.Errorf("B's GTIN = %v", got)
	}
	if weight(d) != int64(700) || weight(e) != int64(650) {
		t.Errorf("D %v, E %v", weight(d), weight(e))
	}
	for _, sku := range []string{"FAM-B", "FAM-C"} {
		if h := hut(sku, "EUR1"); h == nil || h["maxQty"] != int64(10) || h["pattern"] != "2 layers" || h["active"] != true {
			t.Errorf("%s EUR1 = %v", sku, h)
		}
	}
	hist, err := en.History(ctx, items, b["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if h := hist.Entries[0]; h.ChangedBy != "workflow:"+store.MaintainFamilyWorkflow || h.WorkflowRun != r1 {
		t.Errorf("B's history = %+v", h)
	}
	var step struct {
		DecidedBy string          `bson:"decidedBy"`
		Params    map[string]bool `bson:"params"`
		LoopTotal int64           `bson:"loopTotal"`
	}
	if err := db.Collection(store.CollWorkflowRunStep).FindOne(ctx, bson.D{{Key: "run", Value: r1}, {Key: "step", Value: "FAMILY_APPROVE"}}).Decode(&step); err != nil ||
		step.DecidedBy != "user:test" || !step.Params["huts"] {
		t.Errorf("approval step = %+v, %v", step, err)
	}
	if err := db.Collection(store.CollWorkflowRunStep).FindOne(ctx, bson.D{{Key: "run", Value: r1}, {Key: "step", Value: "FAMILY_ITEMS"}}).Decode(&step); err != nil ||
		step.LoopTotal != 3 {
		t.Errorf("loop step = %+v, %v", step, err)
	}

	// 2. Approved without the HU types: their loop is skipped.
	bHut := hut("FAM-B", "EUR1")
	if _, err := saveRow(ctx, en, entries, list.SaveRequest{ID: bHut["id"].(string), Version: bHut["version"].(int64), Values: values(t, `{"maxQty":4}`)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	change(items, a, `{"grossWeightMg":1300}`)
	r2 := familyRuns(a)[1]
	decide(r2, store.DecisionApproved, false)
	if got := statuses(r2); got != "done: FAMILY_APPROVE=done FAMILY_ITEMS=done FAMILY_COPY=done FAMILY_HUTS=skipped FAMILY_HUT_UPSERT=skipped" {
		t.Errorf("without HU types = %s", got)
	}
	if weight(c) != int64(1300) || hut("FAM-B", "EUR1")["maxQty"] != int64(4) {
		t.Errorf("C %v, B's EUR1 %v", weight(c), hut("FAM-B", "EUR1")["maxQty"])
	}

	// 3. Two runs of the family: the newer, approved first, waits for the
	// older; the newest value wins on every item.
	change(items, a, `{"grossWeightMg":1400}`)
	r3 := familyRuns(a)[2]
	change(items, b, `{"grossWeightMg":1500}`)
	r4 := familyRuns(b)[0]
	decide(r4, store.DecisionApproved, false)
	if got := statuses(r4); got != fmt.Sprintf("active: FAMILY_APPROVE=done FAMILY_ITEMS=active(Waits for run %s.) FAMILY_COPY=waiting FAMILY_HUTS=waiting FAMILY_HUT_UPSERT=waiting", r3) {
		t.Errorf("newer run approved first = %s", got)
	}
	if weight(c) != int64(1300) {
		t.Errorf("the newer run wrote C: %v", weight(c))
	}
	decide(r3, store.DecisionApproved, false)
	for _, code := range []string{r3, r4} {
		if got := statuses(code); !strings.HasPrefix(got, "done:") {
			t.Errorf("run %s = %s", code, got)
		}
	}
	for _, r := range []list.Row{a, b, c} {
		if got := weight(r); got != int64(1500) {
			t.Errorf("%s after both runs: %v", r["sku"], got)
		}
	}

	// 4. Rejected: the run is cancelled and out of A's runs; nothing changes.
	change(items, a, `{"grossWeightMg":1600}`)
	r5 := familyRuns(a)[3]
	decide(r5, store.DecisionRejected, true)
	if got := statuses(r5); got != "cancelled: FAMILY_APPROVE=cancelled FAMILY_ITEMS=cancelled FAMILY_COPY=cancelled FAMILY_HUTS=cancelled FAMILY_HUT_UPSERT=cancelled" {
		t.Errorf("rejected = %s", got)
	}
	if slices.Contains(rowCodes(reload(items, a)[store.WorkflowRunsField]), r5) || weight(b) != int64(1500) {
		t.Errorf("rejected run: A's runs %v, B %v", reload(items, a)[store.WorkflowRunsField], weight(b))
	}

	// 5. C cannot take a gross weight below its net weight: the loop stops at
	// it, and Retry workflow finishes it once C is fixed.
	change(items, a, `{"grossWeightMg":300}`)
	r6 := familyRuns(a)[4]
	decide(r6, store.DecisionApproved, false)
	got := statuses(r6)
	if !strings.HasPrefix(got, "active: FAMILY_APPROVE=done FAMILY_ITEMS=active(Items FAM-C: ") {
		t.Errorf("failing item = %s", got)
	}
	if weight(b) != int64(300) || weight(c) != int64(1500) {
		t.Errorf("before the failing item: B %v, C %v", weight(b), weight(c))
	}
	// The net weight is a field of the family too: C's fix waits for its
	// own approval, behind the run that stopped at C, and is rejected.
	change(items, c, `{"netWeightMg":200}`)
	runsC := familyRuns(c)
	if len(runsC) != 1 {
		t.Fatalf("C's fix: runs %v", runsC)
	}
	runRow := findRow(t, en, runs, r6)
	if _, _, err := en.Action(ctx, runs, "retry", list.ActionRequest{ID: runRow["id"].(string), Version: runRow["version"].(int64)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if got := statuses(r6); !strings.HasPrefix(got, "done:") || weight(c) != int64(300) {
		t.Errorf("retried = %s, C %v", got, weight(c))
	}
	decide(runsC[0], store.DecisionRejected, false)
	var ve *list.ValidationError
	if _, _, err := en.Action(ctx, runs, "retry", list.ActionRequest{ID: runRow["id"].(string), Version: reload(runs, runRow)["version"].(int64)}, "user:test"); !errors.As(err, &ve) ||
		ve.Fields["status"] != list.ReasonNotActive {
		t.Errorf("retry of a run that is done: %v", err)
	}

	// 6. Assigned to ADMIN: another role does not have the task, and cannot
	// approve it.
	var stepDoc bson.D
	if err := db.Collection(store.CollWorkflowStep).FindOne(ctx, bson.D{{Key: "code", Value: "FAMILY_APPROVE"}}).Decode(&stepDoc); err != nil {
		t.Fatal(err)
	}
	st := list.EncodeRow(stepDoc)
	if _, err := saveRow(ctx, en, get(store.CollWorkflowStep), list.SaveRequest{ID: st["id"].(string), Version: st["version"].(int64),
		Values: values(t, `{"assignTo":["ADMIN"]}`)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	save(get(store.CollRole), `{"code":"FAM_ROLE","name":"Family role","permissions":[],"allowedDeviceTypes":[]}`)
	change(items, a, `{"grossWeightMg":1700}`)
	r7 := familyRuns(a)[5]
	if task("FAM_ROLE", r7) != nil || task(store.AdminRole, r7) == nil {
		t.Errorf("approval assigned to ADMIN: FAM_ROLE %v, ADMIN %v", task("FAM_ROLE", r7), task(store.AdminRole, r7))
	}
	tk = task(store.AdminRole, r7)
	if _, _, err := en.Action(list.WithRole(ctx, "FAM_ROLE"), tasks, "approve", list.ActionRequest{ID: tk["id"].(string), Version: tk["version"].(int64),
		Params: json.RawMessage(`{"decision":"approved"}`)}, "user:test"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("approved by another role: %v", err)
	}
	if _, _, err := en.Action(list.WithRole(ctx, store.AdminRole), tasks, "approve", list.ActionRequest{ID: tk["id"].(string), Version: tk["version"].(int64),
		Params: json.RawMessage(`{"decision":"maybe"}`)}, "user:test"); !errors.As(err, &ve) || ve.Fields["decision"] != list.ReasonInvalid {
		t.Errorf("unknown decision: %v", err)
	}
	if _, _, err := en.Action(list.WithRole(ctx, store.AdminRole), tasks, "approve", list.ActionRequest{ID: tk["id"].(string), Version: tk["version"].(int64),
		Params: json.RawMessage(`{"decision":"approved","params":{"pallets":true}}`)}, "user:test"); !errors.As(err, &ve) || ve.Fields["params.pallets"] != list.ReasonUnknown {
		t.Errorf("unknown question: %v", err)
	}
	if _, _, err := en.Action(list.WithRole(ctx, store.AdminRole), tasks, "approve", list.ActionRequest{ID: tk["id"].(string), Version: tk["version"].(int64),
		Params: json.RawMessage(`{"decision":"approved"}`)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if got := statuses(r7); !strings.HasPrefix(got, "done:") || weight(c) != int64(1700) {
		t.Errorf("approved by ADMIN = %s, C %v", got, weight(c))
	}
	// The family tab of an item: the others of the family, not the item.
	m := items.Meta()
	if !slices.ContainsFunc(m.Related, func(r list.Relation) bool { return r.List == store.CollItem && r.Field == "family" && r.Siblings }) {
		t.Errorf("item relations: %+v", m.Related)
	}
	// An item of a family can be deleted, its family does not keep it.
	if err := en.Delete(ctx, items, list.DeleteRequest{ID: d["id"].(string), Version: reload(items, d)["version"].(int64)}, "user:test"); err != nil {
		t.Errorf("delete an item of a family: %v", err)
	}
}
