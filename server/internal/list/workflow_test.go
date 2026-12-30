package list

import (
	"reflect"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// TestSeedWorkflows: the triggers and steps of the initial data fit their
// lists, and the steps of Maintain item masterdata hold as they should.
func TestSeedWorkflows(t *testing.T) {
	cat := testCatalog(t)
	triggers, docs, err := store.SeedWorkflowDocs()
	if err != nil {
		t.Fatal(err)
	}
	decode := func(d bson.D, out any) {
		t.Helper()
		b, err := bson.Marshal(d)
		if err == nil {
			err = bson.Unmarshal(b, out)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range triggers {
		var td wfTriggerDoc
		decode(d, &td)
		if td.Event == store.EventCycle {
			continue // started by Dad
		}
		if _, ok := cat.parseTrigger(td); !ok {
			t.Errorf("trigger %s does not fit %s", td.Code, td.List)
		}
	}
	steps := map[string]wfStep{}
	cfg := &wfConfig{byCode: map[string]wfStep{}}
	for _, d := range docs {
		var sd wfStepDoc
		decode(d, &sd)
		if sd.Type == store.StepJob {
			continue // done by a job Child
		}
		sd.Active = true
		st, ok := cat.parseStep(sd)
		if !ok {
			t.Errorf("step %s does not fit %s", sd.Code, sd.List)
		}
		steps[sd.Code] = st
		cfg.byCode[sd.Code] = st
	}
	// Maintain item family: its steps are in the runs that start.
	for _, code := range []string{"FAMILY_APPROVE", "FAMILY_ITEMS", "FAMILY_COPY", "FAMILY_HUTS", "FAMILY_HUT_UPSERT"} {
		if st, ok := steps[code]; !ok || !cfg.inUse(st) {
			t.Errorf("%s is not in the runs of %s", code, store.MaintainFamilyWorkflow)
		}
	}
	l, _ := cat.Get(store.CollItem)
	ev := &evaluator{c: cat, fetched: map[string]Row{}}
	for _, tt := range []struct {
		code string
		row  Row
		want bool
	}{
		{"ITEM_TYPE", Row{"itemType": "UNKNOWN"}, false},
		{"ITEM_TYPE", Row{"itemType": "BEVERAGES"}, true},
		{"ITEM_MEASURES", Row{}, false},
		{"ITEM_MEASURES", Row{"gross.lengthMm": int64(10), "gross.widthMm": int64(10)}, false},
		{"ITEM_MEASURES", Row{"gross.lengthMm": int64(10), "gross.widthMm": int64(10), "gross.heightMm": int64(1)}, true},
		{"ITEM_MEASURES", Row{"net.lengthMm": int64(10), "net.widthMm": int64(10), "net.heightMm": int64(1)}, false},
	} {
		got, err := ev.holds(t.Context(), l, steps[tt.code].condition, tt.row)
		if err != nil || got != tt.want {
			t.Errorf("%s on %v = %v, %v; want %v", tt.code, tt.row, got, err, tt.want)
		}
	}
}

// TestVerifyWorkflow: triggers and steps are checked against their lists.
func TestVerifyWorkflow(t *testing.T) {
	cat := testCatalog(t)
	for _, tt := range []struct {
		name  string
		check func(*Catalog, Row) map[string]string
		row   Row
		want  map[string]string
	}{
		{"create", verifyTrigger, Row{"list": "mas.item", "event": "create"}, map[string]string{}},
		{"unknown list", verifyTrigger, Row{"list": "mas.nope", "event": "create"}, map[string]string{"list": ReasonInvalid}},
		{"read-only list", verifyTrigger, Row{"list": store.CollWorkflowRun, "event": "create"}, map[string]string{"list": ReasonInvalid}},
		{"change without property", verifyTrigger, Row{"list": "mas.item", "event": "change"}, map[string]string{"fields": ReasonRequired}},
		{"change", verifyTrigger, Row{"list": "mas.item", "event": "change", "fields": []any{"net.lengthMm", "grossWeightMg"}}, map[string]string{}},
		{"read-only property", verifyTrigger, Row{"list": "mas.item", "event": "change", "fields": []any{"net.lengthMm", "updatedAt"}}, map[string]string{"fields": ReasonInvalid}},
		{"property that never changes", verifyTrigger, Row{"list": "mas.item", "event": "change", "fields": []any{"sku"}}, map[string]string{"fields": ReasonInvalid}},
		{"property on create", verifyTrigger, Row{"list": "mas.item", "event": "create", "fields": []any{"sku"}}, map[string]string{"fields": ReasonInvalid}},
		{"queue", verifyTrigger, Row{"list": "mas.item", "event": "create", "queueBy": []any{"company", "family"}}, map[string]string{}},
		{"queue by what is not there", verifyTrigger, Row{"list": "mas.item", "event": "create", "queueBy": []any{"nope"}}, map[string]string{"queueBy": ReasonInvalid}},
		{"condition", verifyTrigger, Row{"list": "mas.item", "event": "create", "when": `{"field":"nope","op":"empty"}`},
			map[string]string{"when": ReasonUnknownField}},

		{"client task", verifyStep, Row{"list": "mas.item", "type": "clientTask", "condition": `{"field":"gtin","op":"notEmpty"}`}, map[string]string{}},
		{"client task without condition", verifyStep, Row{"list": "mas.item", "type": "clientTask"}, map[string]string{"condition": ReasonRequired}},
		{"client task that sets", verifyStep, Row{"list": "mas.item", "type": "clientTask", "condition": `{"field":"gtin","op":"notEmpty"}`,
			"set": []any{map[string]any{"field": "gtin", "value": "1"}}}, map[string]string{"set": ReasonInvalid}},
		{"system action", verifyStep, Row{"list": "mas.item", "type": "systemAction", "set": []any{
			map[string]any{"field": "dataStatus", "value": "receivable"},
			map[string]any{"field": "netWeightMg", "value": "12"},
			map[string]any{"field": "gtin", "value": "4006381333932"},
			map[string]any{"field": "abcClass"},
		}}, map[string]string{}},
		{"system action without set", verifyStep, Row{"list": "mas.item", "type": "systemAction"}, map[string]string{"set": ReasonRequired}},
		{"system action on what cannot change", verifyStep, Row{"list": "mas.item", "type": "systemAction", "set": []any{
			map[string]any{"field": "sku", "value": "X"},
			map[string]any{"field": "dataStatus", "value": "nope"},
			map[string]any{"field": "netWeightMg", "value": "heavy"},
			map[string]any{"field": "itemType"},
		}}, map[string]string{"set.0.field": ReasonInvalid, "set.1.value": ReasonInvalid, "set.2.value": ReasonInvalid, "set.3.value": ReasonRequired}},
		{"system action from a field", verifyStep, Row{"list": "mas.item", "type": "systemAction", "set": []any{
			map[string]any{"field": "netWeightMg", "from": "object:grossWeightMg"},
			map[string]any{"field": "grossWeightMg", "from": "object:netWeightMg", "value": "12"},
			map[string]any{"field": "sku", "from": "object:sku"},
		}}, map[string]string{"set.1.value": ReasonInvalid, "set.2.field": ReasonInvalid}},

		{"approval", verifyStep, Row{"list": "mas.item", "type": "approval", "params": []any{
			map[string]any{"name": "huts", "title": "HU types too"}}}, map[string]string{}},
		{"approval with a question twice", verifyStep, Row{"list": "mas.item", "type": "approval", "params": []any{
			map[string]any{"name": "huts", "title": "A"}, map[string]any{"name": "huts", "title": "B"}}}, map[string]string{"params.1.name": ReasonDuplicate}},
		{"approval with a condition", verifyStep, Row{"list": "mas.item", "type": "approval", "condition": `{"field":"gtin","op":"notEmpty"}`},
			map[string]string{"condition": ReasonInvalid}},
		{"loop", verifyStep, Row{"list": "mas.itemhut", "type": "loop", "of": "object"}, map[string]string{}},
		{"loop of the enclosing loop", verifyStep, Row{"list": "mas.itemhut", "type": "loop", "of": "parent"}, map[string]string{}},
		{"loop without of", verifyStep, Row{"list": "mas.itemhut", "type": "loop"}, map[string]string{"of": ReasonRequired}},
		{"copy", verifyStep, Row{"list": "mas.item", "type": "copy", "fields": []any{"netWeightMg", "net.lengthMm"}}, map[string]string{}},
		{"copy without fields", verifyStep, Row{"list": "mas.item", "type": "copy"}, map[string]string{"fields": ReasonRequired}},
		{"copy of a key", verifyStep, Row{"list": "mas.item", "type": "copy", "fields": []any{"sku"}}, map[string]string{"fields": ReasonInvalid}},
		{"upsert", verifyStep, Row{"list": "mas.itemhut", "type": "upsert", "match": []any{"company", "sku", "hut"}, "set": []any{
			map[string]any{"field": "company", "from": "LOOP:company"},
			map[string]any{"field": "sku", "from": "LOOP:sku"},
			map[string]any{"field": "hut", "value": "EUR1"},
			map[string]any{"field": "maxQty", "value": "12"},
		}}, map[string]string{}},
		{"upsert identified by what it does not set", verifyStep, Row{"list": "mas.itemhut", "type": "upsert", "match": []any{"company", "hut"}, "set": []any{
			map[string]any{"field": "company", "from": "LOOP:company"},
		}}, map[string]string{"match": ReasonInvalid}},
		{"upsert without set", verifyStep, Row{"list": "mas.itemhut", "type": "upsert"}, map[string]string{"set": ReasonRequired}},
	} {
		if got := tt.check(cat, tt.row); len(got) != len(tt.want) || !sameReasons(got, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func sameReasons(a, b map[string]string) bool {
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// TestAssignmentValue: the value texts of system actions as JSON.
func TestAssignmentValue(t *testing.T) {
	text := &Field{Type: TypeString}
	num := &Field{Type: TypeInt}
	codes := &Field{Type: TypeCodes}
	for _, tt := range []struct {
		f          *Field
		text, want string
	}{
		{text, "", "null"},
		{text, "12", `"12"`},
		{text, `"12"`, `"12"`},
		{text, "a b", `"a b"`},
		{num, "12", "12"},
		{num, "x", `"x"`},
		{codes, `["A","B"]`, `["A","B"]`},
		{&Field{Type: TypeBool}, "true", "true"},
	} {
		if got := string(assignmentValue(tt.f, tt.text)); got != tt.want {
			t.Errorf("%s %q = %s, want %s", tt.f.Type, tt.text, got, tt.want)
		}
	}
}

// TestStepShownFor: a client task has no properties to set and an update of
// the object no condition; a change of the type removes the other's field.
func TestStepShownFor(t *testing.T) {
	cat := testCatalog(t)
	l, _ := cat.Get(store.CollWorkflowStep)
	keys := func(d bson.D) []string {
		var out []string
		for _, e := range d {
			out = append(out, e.Key)
		}
		return out
	}
	ch, err := l.Validate(values(t, `{"code":"S","workflow":"W","seq":1,"title":"T","type":"clientTask","list":"mas.item",
		"condition":"{\"field\":\"gtin\",\"op\":\"notEmpty\"}","set":[{"field":"gtin","value":"1"}]}`), true)
	if err != nil {
		t.Fatal(err)
	}
	l.applyShownIf(Row{}, &ch, true)
	if k := keys(ch.Set); slices.Contains(k, "set") || !slices.Contains(k, "condition") {
		t.Errorf("client task: set %v", k)
	}

	row := Row{"code": "S", "type": "clientTask", "condition": `{"field":"gtin","op":"notEmpty"}`}
	ch, err = l.Validate(values(t, `{"type":"systemAction","set":[{"field":"gtin","value":"1"}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	l.applyShownIf(row, &ch, false)
	if k := keys(ch.Set); !slices.Contains(k, "set") || !slices.Equal(ch.Unset, []string{"condition"}) {
		t.Errorf("update of the object: set %v, unset %v", k, ch.Unset)
	}
}

// TestChangedFields: a run keeps the fields of its trigger that the change
// changed, before and after.
func TestChangedFields(t *testing.T) {
	before := Row{"netWeightMg": int64(10), "net.lengthMm": int64(5), "gtin": "1"}
	after := Row{"netWeightMg": int64(12), "net.lengthMm": int64(5), "grossWeightMg": int64(20), "gtin": "2"}
	got := changedFields([]string{"netWeightMg", "net.lengthMm", "grossWeightMg"}, before, after)
	want := bson.A{
		bson.D{{Key: "field", Value: "netWeightMg"}, {Key: "before", Value: int64(10)}, {Key: "after", Value: int64(12)}},
		bson.D{{Key: "field", Value: "grossWeightMg"}, {Key: "after", Value: int64(20)}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	if got := changedFields([]string{"gross.lengthMm"}, before, after); len(got) != 0 {
		t.Errorf("unchanged: %v", got)
	}
	// A measure comes with the others of its object.
	got = changedFields([]string{"netWeightMg", "net.lengthMm", "net.widthMm"}, Row{"net.lengthMm": int64(5), "net.widthMm": int64(6)},
		Row{"net.lengthMm": int64(7), "net.widthMm": int64(6)})
	want = bson.A{
		bson.D{{Key: "field", Value: "net.lengthMm"}, {Key: "before", Value: int64(5)}, {Key: "after", Value: int64(7)}},
		bson.D{{Key: "field", Value: "net.widthMm"}, {Key: "before", Value: int64(6)}, {Key: "after", Value: int64(6)}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("measures = %v, want %v", got, want)
	}
}

// TestQueueOf: the runs of a trigger are queued by the values of its
// queueBy fields, and not without one of them.
func TestQueueOf(t *testing.T) {
	tr := wfTrigger{workflow: "W", queueBy: []string{"company", "family"}}
	if q, ok := queueOf(tr, Row{"company": "OWN", "family": "SHIRTS"}); !ok || q != "W/OWN/SHIRTS" {
		t.Errorf("queue = %q, %v", q, ok)
	}
	if _, ok := queueOf(tr, Row{"company": "OWN"}); ok {
		t.Error("queue without a family")
	}
	if _, ok := queueOf(wfTrigger{workflow: "W"}, Row{"company": "OWN"}); ok {
		t.Error("queue without queueBy")
	}
}

// TestLoopStepOps: when a loop is done, the steps in it are done, those an
// approval said no to skipped; when it is skipped, all of them are.
func TestLoopStepOps(t *testing.T) {
	cfg := &wfConfig{byCode: map[string]wfStep{
		"ITEMS":  {code: "ITEMS", typ: store.StepLoop},
		"COPY":   {code: "COPY", typ: store.StepCopy, parent: "ITEMS"},
		"HUTS":   {code: "HUTS", typ: store.StepLoop, parent: "ITEMS", onlyIf: "OK:huts"},
		"UPSERT": {code: "UPSERT", typ: store.StepUpsert, parent: "HUTS"},
	}}
	all := []wfRunStepDoc{
		{ID: bson.NewObjectID(), Step: "OK", Status: store.RunDone, Decision: store.DecisionApproved, Params: map[string]bool{"huts": false}},
		{ID: bson.NewObjectID(), Step: "ITEMS", Status: store.RunActive},
		{ID: bson.NewObjectID(), Step: "COPY", Parent: "ITEMS", Status: store.RunStepWaiting},
		{ID: bson.NewObjectID(), Step: "HUTS", Parent: "ITEMS", Status: store.RunStepWaiting},
		{ID: bson.NewObjectID(), Step: "UPSERT", Parent: "HUTS", Status: store.RunStepWaiting},
	}
	status := func(ops []store.VersionedOp) map[string]any {
		out := map[string]any{}
		for _, op := range ops {
			for _, s := range all {
				if s.ID == op.ID {
					out[s.Step] = lookup(op.Set, "status")
				}
			}
		}
		return out
	}
	answers := runAnswers(all)
	if answers["OK:huts"] || len(answers) != 1 {
		t.Errorf("answers = %v", answers)
	}
	got := status(loopStepOps(cfg, wfRunDoc{Code: "1"}, "ITEMS", all, answers, false))
	want := map[string]any{"COPY": store.RunDone, "HUTS": store.RunStepSkipped, "UPSERT": store.RunStepSkipped}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("done: %v, want %v", got, want)
	}
	answers["OK:huts"] = true
	got = status(loopStepOps(cfg, wfRunDoc{Code: "1"}, "ITEMS", all, answers, false))
	want = map[string]any{"COPY": store.RunDone, "HUTS": store.RunDone, "UPSERT": store.RunDone}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("done, with HU types: %v, want %v", got, want)
	}
	got = status(loopStepOps(cfg, wfRunDoc{Code: "1"}, "ITEMS", all, answers, true))
	want = map[string]any{"COPY": store.RunStepSkipped, "HUTS": store.RunStepSkipped, "UPSERT": store.RunStepSkipped}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("skipped: %v, want %v", got, want)
	}
}

// TestSiblings: the items of a family are the others of the company with
// the same family; an item without one has none.
func TestSiblings(t *testing.T) {
	cat := testCatalog(t)
	l, _ := cat.Get(store.CollItem)
	i := slices.IndexFunc(l.References, func(r Reference) bool { return r.Siblings })
	if i < 0 {
		t.Fatal("items have no family")
	}
	r := l.References[i]
	id := bson.NewObjectID()
	got := r.match("A", Row{"id": id.Hex(), "company": "OWN", "family": "SHIRTS"})
	want := bson.D{{Key: "family", Value: "SHIRTS"}, {Key: "_id", Value: bson.D{{Key: "$ne", Value: id}}}, {Key: "company", Value: "OWN"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("siblings = %v, want %v", got, want)
	}
	if got, want := r.family(Row{"id": id.Hex(), "company": "OWN", "family": "SHIRTS"}), (bson.D{{Key: "family", Value: "SHIRTS"}, {Key: "company", Value: "OWN"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("family = %v, want %v", got, want)
	}
	if got := r.match("A", Row{"id": id.Hex(), "company": "OWN"}); !reflect.DeepEqual(got, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: bson.A{}}}}}) {
		t.Errorf("no family = %v", got)
	}
	if !relatedOnce(l, l) {
		t.Error("an item is not related to its family in exactly one way")
	}
	hut, _ := cat.Get(store.CollItemHUT)
	if !relatedOnce(l, hut) {
		t.Error("an item is not related to its HU types in exactly one way")
	}
}
