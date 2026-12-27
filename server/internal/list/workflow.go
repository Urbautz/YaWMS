package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The lists of the workflows (docs/DATA_MODEL.md, workflows): definitions,
// triggers and steps are configuration; runs and run steps are written by
// the engine only (workflow_engine.go), so their lists are read-only. The
// number ranges give the runs their codes.

var (
	events = []store.StatusValue{
		{Value: store.EventCreate, Title: "Created"},
		{Value: store.EventChange, Title: "Property changed"},
		{Value: store.EventDelete, Title: "Deleted"},
	}
	stepTypes = []store.StatusValue{
		{Value: store.StepClientTask, Title: "Client task"},
		{Value: store.StepSystemAction, Title: "Update object"},
	}
	cancelPolicies = []store.StatusValue{
		{Value: store.CancelAllowed, Title: "Allowed"},
		{Value: store.CancelWarning, Title: "With a warning"},
		{Value: store.CancelForbidden, Title: "Forbidden"},
	}
)

// workflowField is the reference of a trigger, step or run to its workflow.
var workflowField = Field{Name: "workflow", Title: "Workflow", Type: TypeCode, Required: true, Pattern: codePattern, MaxLength: 32,
	RefersTo: store.CollWorkflow}

// listField is a field that names a list (catalogOptions: NewCatalog gives
// it the lists records are saved through).
func listField(title string) Field {
	return Field{Name: "list", Title: title, Type: TypeChoice, Required: true, Pattern: listPattern, catalogOptions: true}
}

func workflowList() *List {
	return &List{
		ID:         store.CollWorkflow,
		Collection: store.CollWorkflow,
		Title:      "Workflows",
		Key:        "code",
		Label:      "description",
		Fields: fields(
			[]Field{codeField,
				{Name: "description", Title: "Description", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "description"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: store.CollWorkflowTrigger, Field: "workflow", Title: "Triggers", List: store.CollWorkflowTrigger},
			{Collection: store.CollWorkflowStep, Field: "workflow", Title: "Steps", List: store.CollWorkflowStep},
			{Collection: store.CollWorkflowRun, Field: "workflow", Title: "Runs", List: store.CollWorkflowRun},
			{Collection: store.CollWorkflowRunStep, Field: "workflow", Title: "Run steps", List: store.CollWorkflowRunStep},
		},
	}
}

func workflowTriggerList() *List {
	list := listField("List")
	list.Immutable = true
	return &List{
		ID:         store.CollWorkflowTrigger,
		Collection: store.CollWorkflowTrigger,
		Title:      "Workflow triggers",
		Key:        "code",
		Label:      "description",
		Fields: fields(
			[]Field{codeField,
				descriptionField,
				workflowField,
				list,
				{Name: "event", Title: "Event", Type: TypeChoice, Required: true, Default: store.EventCreate, Options: events},
				{Name: "field", Title: "Property", Type: TypeString, Pattern: fieldPattern, MaxLength: 100, FieldOf: "list"},
				{Name: "onePerObject", Title: "Only one per object", Type: TypeBool, Required: true, Default: true},
				{Name: "when", Title: "Applies when", Type: TypeCondition, MinLength: 1, MaxLength: maxConditionLen, ConditionOf: "list"},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "workflow"}, {Field: "code"}},
		Search:      []string{"code", "description", "workflow", "list"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: store.CollWorkflowRun, Field: "trigger", Title: "Runs", List: store.CollWorkflowRun},
		},
		verifyIn: verifyTrigger,
	}
}

// verifyTrigger checks a trigger against its list: its condition fits, and a
// change trigger names a property of the list that can change; the others
// name none.
func verifyTrigger(c *Catalog, r Row) map[string]string {
	errs := map[string]string{}
	l, ok := c.workflowListOf(r)
	if !ok {
		errs["list"] = ReasonInvalid
		return errs
	}
	checkConditionField(c, l, r, "when", errs)
	field, _ := r["field"].(string)
	switch {
	case r["event"] != store.EventChange && field != "":
		errs["field"] = ReasonInvalid
	case r["event"] == store.EventChange && field == "":
		errs["field"] = ReasonRequired
	case field != "":
		if f, ok := l.Field(field); !ok || f.ReadOnly || f.Immutable {
			errs["field"] = ReasonInvalid
		}
	}
	return errs
}

func workflowStepList() *List {
	return &List{
		ID:         store.CollWorkflowStep,
		Collection: store.CollWorkflowStep,
		Title:      "Workflow steps",
		Key:        "code",
		Label:      "title",
		Fields: fields(
			[]Field{codeField,
				workflowField,
				{Name: "seq", Title: "Sequence", Type: TypeInt, Required: true, Min: "1", Max: "999999"},
				{Name: "title", Title: "Title", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				descriptionField,
				{Name: "type", Title: "Type", Type: TypeChoice, Required: true, Default: store.StepClientTask, Options: stepTypes},
				listField("List"),
				{Name: "condition", Title: "Done when", Type: TypeCondition, MinLength: 1, MaxLength: maxConditionLen, ConditionOf: "list",
					ShownIf: "type", ShownFor: []string{store.StepClientTask}},
				{Name: "set", Title: "Set", Type: TypeRows, MaxRows: 20, Join: " = ", ShownIf: "type", ShownFor: []string{store.StepSystemAction}, Fields: []Field{
					{Name: "field", Title: "Property", Type: TypeString, Required: true, Pattern: fieldPattern, MaxLength: 100, FieldOf: "list"},
					{Name: "value", Title: "Value", Type: TypeString, MinLength: 1, MaxLength: 1000, ValueFor: "field"},
				}},
				{Name: "assignTo", Title: "Assign to", Type: TypeCodes, RefersTo: store.CollRole, Pattern: codePattern, MaxLength: 32,
					ShownIf: "type", ShownFor: []string{store.StepClientTask}},
				{Name: "cancel", Title: "Cancelling once in progress or done", Type: TypeChoice, Required: true, Default: store.CancelAllowed, Options: cancelPolicies},
				{Name: "cancelWarning", Title: "Warning", Type: TypeText, MinLength: 1, MaxLength: 1000,
					ShownIf: "cancel", ShownFor: []string{store.CancelWarning}},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "workflow"}, {Field: "seq"}},
		Search:      []string{"code", "title", "workflow", "description"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: store.CollWorkflowRunStep, Field: "step", Title: "Run steps", List: store.CollWorkflowRunStep},
		},
		verify:   verifyStepSeq,
		verifyIn: verifyStep,
	}
}

// verifyStepSeq refuses a sequence that another step of the workflow has
// (index workflow_seq_unique).
func verifyStepSeq(ctx context.Context, db *mongo.Database, id bson.ObjectID, r Row) (map[string]string, error) {
	errs := map[string]string{}
	wf, _ := r["workflow"].(string)
	seq, ok := r["seq"].(int64)
	if wf == "" || !ok {
		return errs, nil // required: Validate reports it
	}
	n, err := db.Collection(store.CollWorkflowStep).CountDocuments(ctx, bson.D{{Key: "workflow", Value: wf}, {Key: "seq", Value: seq},
		{Key: "_id", Value: bson.D{{Key: "$ne", Value: id}}}})
	if err != nil {
		return nil, fmt.Errorf("steps of %s: %w", wf, err)
	}
	if n > 0 {
		errs["seq"] = ReasonDuplicate
	}
	return errs, nil
}

// verifyStep checks a step against its list: a client task has a condition
// that fits, a system action sets properties of the list that can change,
// each to a value it takes. Cancelling with a warning needs the warning.
func verifyStep(c *Catalog, r Row) map[string]string {
	errs := map[string]string{}
	if w, _ := r["cancelWarning"].(string); r["cancel"] == store.CancelWarning && w == "" {
		errs["cancelWarning"] = ReasonRequired
	}
	l, ok := c.workflowListOf(r)
	if !ok {
		errs["list"] = ReasonInvalid
		return errs
	}
	checkConditionField(c, l, r, "condition", errs)
	rows := elements(r["set"])
	switch r["type"] {
	case store.StepClientTask:
		if s, _ := r["condition"].(string); s == "" {
			errs["condition"] = ReasonRequired
		}
		if len(rows) > 0 {
			errs["set"] = ReasonInvalid
		}
	case store.StepSystemAction:
		if s, _ := r["condition"].(string); s != "" {
			errs["condition"] = ReasonInvalid
		}
		if len(rows) == 0 {
			errs["set"] = ReasonRequired
		}
		for i, row := range rows {
			m, _ := row.(map[string]any)
			name, _ := m["field"].(string)
			value, _ := m["value"].(string)
			if _, reason := l.parseAssignment(name, value); reason != "" {
				at := "value"
				if reason == ReasonUnknown {
					at, reason = "field", ReasonInvalid
				}
				errs[fmt.Sprintf("set.%d.%s", i, at)] = reason
			}
		}
	}
	return errs
}

// workflowListOf returns the list a trigger or step names (field list):
// one whose records are saved through it.
func (c *Catalog) workflowListOf(r Row) (*List, bool) {
	id, _ := r["list"].(string)
	l, ok := c.lists[id]
	if !ok || l.Derived || l.ReadOnly {
		return nil, false
	}
	return l, true
}

// checkConditionField checks the condition field name of r against l.
func checkConditionField(c *Catalog, l *List, r Row, name string, errs map[string]string) {
	text, _ := r[name].(string)
	if text == "" {
		return
	}
	if err := c.CheckCondition(l, text); err != nil {
		var fe *FilterError
		if errors.As(err, &fe) {
			errs[name] = fe.Reason
		} else {
			errs[name] = ReasonInvalid
		}
	}
}

// assignment is a property a system action sets: the field and its value as
// a save sends it (null clears it).
type assignment struct {
	field string
	value json.RawMessage
}

// parseAssignment returns what setting the field name of l to the text value
// sends, and a reason if it cannot: ReasonUnknown for a field that is not
// there or cannot change, else the reason of its value.
func (l *List) parseAssignment(name, value string) (assignment, string) {
	f, ok := l.Field(name)
	if !ok || f.ReadOnly || f.Immutable {
		return assignment{}, ReasonUnknown
	}
	a := assignment{field: name, value: assignmentValue(f, value)}
	var reason string
	if isTable(f.Type) {
		var sub map[string]string
		_, _, reason, sub = f.parseRows(a.value)
		if reason == "" && len(sub) > 0 {
			reason = ReasonInvalid
		}
	} else {
		var empty bool
		_, empty, reason = f.parseInput(a.value)
		if reason == "" && empty && f.Required {
			reason = ReasonRequired
		}
	}
	return a, reason
}

// assignmentValue is the value text of a system action as JSON: none clears
// the field (null); JSON is taken as it is (true, 12, ["A"], "x"), except a
// value that is not a JSON text for a field of texts, which is the text.
func assignmentValue(f *Field, text string) json.RawMessage {
	t := strings.TrimSpace(text)
	if t == "" {
		return json.RawMessage("null")
	}
	textual := isText(f.Type) || f.Type == TypeChoice || f.Type == TypeDate || f.Type == TypeDateTime || f.Type == TypeCondition
	if json.Valid([]byte(t)) && (!textual || strings.HasPrefix(t, `"`)) {
		return json.RawMessage(t)
	}
	b, _ := json.Marshal(text)
	return b
}

// readOnly returns fs with every field read-only: the list is written by
// YaWMS only.
func readOnly(fs []Field) []Field {
	for i := range fs {
		fs[i].ReadOnly = true
	}
	return fs
}

func workflowRunList() *List {
	return &List{
		ID:         store.CollWorkflowRun,
		Collection: store.CollWorkflowRun,
		Title:      "Workflow runs",
		Key:        "code",
		Label:      "workflow",
		ReadOnly:   true,
		Fields: readOnly(fields(
			[]Field{
				{Name: "code", Title: "Run", Type: TypeCode, Pattern: codePattern, MaxLength: 32},
				workflowField,
				{Name: "trigger", Title: "Trigger", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowTrigger},
				{Name: "event", Title: "Event", Type: TypeChoice, Options: events},
				listField("List"),
				{Name: "key", Title: "Object", Type: TypeString, MaxLength: 200},
				// The values and rules come from the schema file (catalog.go).
				{Name: "status", Title: "Status", Type: TypeChoice, Required: true},
				{Name: "doneAt", Title: "Done", Type: TypeDateTime},
				{Name: "cancelledAt", Title: "Cancelled", Type: TypeDateTime},
				{Name: "restartOf", Title: "Restart of", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowRun},
			},
			standardFields,
		)),
		DefaultSort: []Sort{{Field: "createdAt", Desc: true}},
		Search:      []string{"code", "workflow", "key"},
		Unique:      []string{"code"},
		// The _id of the object: its key is shown.
		Omitted: []string{"record"},
		References: []Reference{
			{Collection: store.CollWorkflowRunStep, Field: "run", Title: "Steps", List: store.CollWorkflowRunStep},
			{Collection: store.CollWorkflowRun, Field: "restartOf", Title: "Restarted as", List: store.CollWorkflowRun},
		},
		Actions: []Action{cancelRunAction, restartRunAction},
	}
}

func workflowRunStepList() *List {
	return &List{
		ID:         store.CollWorkflowRunStep,
		Collection: store.CollWorkflowRunStep,
		Title:      "Workflow run steps",
		// No code of its own: a run step is the run and the step.
		Key:      "run",
		Label:    "title",
		ReadOnly: true,
		Fields: readOnly(fields(
			[]Field{
				{Name: "run", Title: "Run", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowRun},
				workflowField,
				{Name: "step", Title: "Step", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowStep},
				{Name: "seq", Title: "Sequence", Type: TypeInt},
				{Name: "title", Title: "Title", Type: TypeString, MinLength: 1, MaxLength: 100},
				{Name: "type", Title: "Type", Type: TypeChoice, Options: stepTypes},
				listField("List"),
				// The values and rules come from the schema file (catalog.go).
				{Name: "status", Title: "Status", Type: TypeChoice, Required: true},
				{Name: "activatedAt", Title: "Activated", Type: TypeDateTime},
				{Name: "doneAt", Title: "Done", Type: TypeDateTime},
				{Name: "cancelledAt", Title: "Cancelled", Type: TypeDateTime},
				{Name: "message", Title: "Message", Type: TypeString, MinLength: 1, MaxLength: 1000},
			},
			standardFields,
		)),
		DefaultSort: []Sort{{Field: "run", Desc: true}, {Field: "seq"}},
		Search:      []string{"run", "step", "title", "message"},
	}
}

func numberRangeList() *List {
	return &List{
		ID:         store.CollNumberRange,
		Collection: store.CollNumberRange,
		Title:      "Number ranges",
		Key:        "code",
		Label:      "description",
		Fields: fields(
			[]Field{codeField,
				{Name: "description", Title: "Description", Type: TypeString, MinLength: 1, MaxLength: 100},
				{Name: "number", Title: "Last number", Type: TypeInt, Required: true, Min: "0", Default: int64(0)},
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "description"},
		Unique:      []string{"code"},
	}
}
