package list

import (
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// TestSeedWorkflows: the triggers and steps of the initial data fit their
// lists, and the steps of Maintain item masterdata hold as they should.
func TestSeedWorkflows(t *testing.T) {
	cat := testCatalog(t)
	conds, lists, err := store.SeedWorkflowConditions()
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]wfStep{}
	for code, c := range conds {
		if code == "ITEM_CREATED" {
			if _, ok := cat.parseTrigger(wfTriggerDoc{Code: code, Workflow: store.MaintainItemWorkflow, List: lists[code], Event: store.EventCreate, When: c}); !ok {
				t.Errorf("trigger %s does not fit %s", code, lists[code])
			}
			continue
		}
		st, ok := cat.parseStep(wfStepDoc{Code: code, Workflow: store.MaintainItemWorkflow, List: lists[code], Type: store.StepClientTask, Condition: c})
		if !ok {
			t.Errorf("step %s does not fit %s", code, lists[code])
		}
		steps[code] = st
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
		{"change without property", verifyTrigger, Row{"list": "mas.item", "event": "change"}, map[string]string{"field": ReasonRequired}},
		{"change", verifyTrigger, Row{"list": "mas.item", "event": "change", "field": "net.lengthMm"}, map[string]string{}},
		{"read-only property", verifyTrigger, Row{"list": "mas.item", "event": "change", "field": "updatedAt"}, map[string]string{"field": ReasonInvalid}},
		{"property that never changes", verifyTrigger, Row{"list": "mas.item", "event": "change", "field": "sku"}, map[string]string{"field": ReasonInvalid}},
		{"property on create", verifyTrigger, Row{"list": "mas.item", "event": "create", "field": "sku"}, map[string]string{"field": ReasonInvalid}},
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
