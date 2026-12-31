package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	// events are those of a record, which start runs; a trigger can also be a cycle.
	events = []store.StatusValue{
		{Value: store.EventCreate, Title: "Created"},
		{Value: store.EventChange, Title: "Property changed"},
		{Value: store.EventDelete, Title: "Deleted"},
	}
	// runEvents: a run started by time has no object.
	runEvents     = append(slices.Clone(events), store.StatusValue{Value: store.EventCycle, Title: "Scheduled"})
	triggerEvents = append(slices.Clone(events), store.StatusValue{Value: store.EventCycle, Title: "Every N minutes"})
	// recordEvents: the values of events.
	recordEvents = []string{store.EventCreate, store.EventChange, store.EventDelete}
	// stepTypes are those of the steps for a record; a cycle does system jobs.
	stepTypes = []store.StatusValue{
		{Value: store.StepClientTask, Title: "Client task"},
		{Value: store.StepSystemAction, Title: "Update object"},
		{Value: store.StepApproval, Title: "Approval"},
		{Value: store.StepLoop, Title: "Loop"},
		{Value: store.StepCopy, Title: "Copy changed fields"},
		{Value: store.StepUpsert, Title: "Create or update record"},
	}
	allStepTypes = append(slices.Clone(stepTypes), store.StatusValue{Value: store.StepJob, Title: "System job"})
	// recordSteps: the values of stepTypes.
	recordSteps = []string{store.StepClientTask, store.StepSystemAction, store.StepApproval, store.StepLoop, store.StepCopy, store.StepUpsert}
	// systemJobs: what a system job can do (package jobs).
	systemJobs = []store.StatusValue{
		{Value: store.JobCleanupLogs, Title: "Delete old log entries"},
		{Value: store.JobUpsertLocations, Title: "Create and update locations"},
	}
	// loopScopes: whose records a loop goes through.
	loopScopes = []store.StatusValue{
		{Value: store.ScopeObject, Title: "The run's object"},
		{Value: store.ScopeParent, Title: "The record of the enclosing loop"},
	}
	decisions = []store.StatusValue{
		{Value: store.DecisionApproved, Title: "Approved"},
		{Value: store.DecisionRejected, Title: "Rejected"},
	}
	cancelPolicies = []store.StatusValue{
		{Value: store.CancelAllowed, Title: "Allowed"},
		{Value: store.CancelWarning, Title: "With a warning"},
		{Value: store.CancelForbidden, Title: "Forbidden"},
	}
)

// Patterns of the fields of steps (base.workflowstep).
const (
	// onlyIfPattern: <approval step>:<parameter>
	onlyIfPattern = `^[A-Z0-9][A-Z0-9_.-]{0,31}:[a-zA-Z][a-zA-Z0-9_]{0,39}$`
	// fromPattern: object:<field> or <loop step>:<field>
	fromPattern = `^(object|[A-Z0-9][A-Z0-9_.-]{0,31}):[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`
	// paramPattern: the name of an answer of an approval
	paramPattern = `^[a-zA-Z][a-zA-Z0-9_]{0,39}$`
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
	list.Immutable, list.Required = true, false // a cycle has none: verifyTrigger
	list.ShownIf, list.ShownFor = "event", recordEvents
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
				{Name: "event", Title: "Event", Type: TypeChoice, Required: true, Default: store.EventCreate, Options: triggerEvents},
				{Name: "everyMinutes", Title: "Minutes", Type: TypeInt, Min: "1", Max: "525600", ShownIf: "event", ShownFor: []string{store.EventCycle},
					Description: "From one start to the next."},
				list,
				{Name: "fields", Title: "Properties", Type: TypeCodes, Pattern: fieldPattern, MaxLength: 100, FieldOf: "list",
					ShownIf: "event", ShownFor: []string{store.EventChange}},
				{Name: "queueBy", Title: "Queue by", Type: TypeCodes, Pattern: fieldPattern, MaxLength: 100, FieldOf: "list",
					ShownIf: "event", ShownFor: recordEvents},
				{Name: "onePerObject", Title: "Only one per object", Type: TypeBool, Default: true, ShownIf: "event", ShownFor: recordEvents},
				{Name: "when", Title: "Applies when", Type: TypeCondition, MinLength: 1, MaxLength: maxConditionLen, ConditionOf: "list",
					ShownIf: "event", ShownFor: recordEvents},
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
		verifyIn:   verifyTrigger,
		verifyWith: verifyTriggerSteps,
	}
}

// verifyTrigger checks a trigger against its list: its condition fits, a
// change trigger names properties of the list that can change (the others
// name none), and it queues by fields of the list. A cycle has an interval
// instead of a list.
func verifyTrigger(c *Catalog, r Row) map[string]string {
	errs := map[string]string{}
	if r["event"] == store.EventCycle {
		if r["everyMinutes"] == nil {
			errs["everyMinutes"] = ReasonRequired
		}
		return errs
	}
	l, ok := c.workflowListOf(r)
	if !ok {
		errs["list"] = listReason(r)
		return errs
	}
	checkConditionField(c, l, r, "when", errs)
	fields := rowCodes(r["fields"])
	switch {
	case r["event"] != store.EventChange && len(fields) > 0:
		errs["fields"] = ReasonInvalid
	case r["event"] == store.EventChange && len(fields) == 0:
		errs["fields"] = ReasonRequired
	}
	for _, name := range fields {
		if f, ok := l.Field(name); !ok || f.ReadOnly || f.Immutable {
			errs["fields"] = ReasonInvalid
		}
	}
	for _, name := range rowCodes(r["queueBy"]) {
		if _, ok := l.Field(name); !ok {
			errs["queueBy"] = ReasonInvalid
		}
	}
	return errs
}

// listReason is what is wrong with the list of a trigger or step that names
// none whose records are saved through it.
func listReason(r Row) string {
	if s, _ := r["list"].(string); s == "" {
		return ReasonRequired
	}
	return ReasonInvalid
}

// verifyTriggerSteps checks a trigger against the steps of its workflow: a
// cycle only does system jobs (verifyStepTree checks the same for a step).
// The workflow of a list may have system jobs too: Dad has them done.
func verifyTriggerSteps(ctx context.Context, en *Engine, _ bson.ObjectID, r Row) (map[string]string, error) {
	wf, _ := r["workflow"].(string)
	if wf == "" || r["event"] != store.EventCycle {
		return nil, nil // required: Validate reports it
	}
	misfit := bson.D{{Key: "workflow", Value: wf}, {Key: "type", Value: bson.D{{Key: "$ne", Value: store.StepJob}}}}
	n, err := en.s.DB().Collection(store.CollWorkflowStep).CountDocuments(ctx, misfit)
	if err != nil {
		return nil, fmt.Errorf("steps of %s: %w", wf, err)
	}
	if n > 0 {
		return map[string]string{"workflow": ReasonInvalid}, nil
	}
	return nil, nil
}

func workflowStepList() *List {
	list := listField("List")
	list.Required, list.ShownIf, list.ShownFor = false, "type", recordSteps // a job has none: verifyStep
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
				{Name: "type", Title: "Type", Type: TypeChoice, Required: true, Default: store.StepClientTask, Options: allStepTypes},
				{Name: "job", Title: "Job", Type: TypeChoice, Options: systemJobs, Default: store.JobCleanupLogs, ShownIf: "type", ShownFor: []string{store.StepJob}},
				list,
				{Name: "parent", Title: "In loop", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowStep,
					ShownIf: "type", ShownFor: recordSteps},
				{Name: "onlyIf", Title: "Only if", Type: TypeString, Pattern: onlyIfPattern, MaxLength: 80, ShownIf: "type", ShownFor: recordSteps},
				{Name: "condition", Title: "Done when", Type: TypeCondition, MinLength: 1, MaxLength: maxConditionLen, ConditionOf: "list",
					ShownIf: "type", ShownFor: []string{store.StepClientTask}},
				{Name: "params", Title: "Questions", Type: TypeRows, MaxRows: 10, Join: ": ", ShownIf: "type", ShownFor: []string{store.StepApproval}, Fields: []Field{
					{Name: "name", Title: "Name", Type: TypeString, Required: true, Pattern: paramPattern, MaxLength: 40},
					{Name: "title", Title: "Question", Type: TypeString, Required: true, MinLength: 1, MaxLength: 200},
				}},
				{Name: "of", Title: "Records of", Type: TypeChoice, Options: loopScopes, Default: store.ScopeObject,
					ShownIf: "type", ShownFor: []string{store.StepLoop}},
				{Name: "fields", Title: "Fields", Type: TypeCodes, Pattern: fieldPattern, MaxLength: 100, FieldOf: "list",
					ShownIf: "type", ShownFor: []string{store.StepCopy}},
				{Name: "match", Title: "Identified by", Type: TypeCodes, Pattern: fieldPattern, MaxLength: 100, FieldOf: "list",
					ShownIf: "type", ShownFor: []string{store.StepUpsert}},
				{Name: "set", Title: "Set", Type: TypeRows, MaxRows: 20, Join: " = ", ShownIf: "type", ShownFor: []string{store.StepSystemAction, store.StepUpsert}, Fields: []Field{
					{Name: "field", Title: "Property", Type: TypeString, Required: true, Pattern: fieldPattern, MaxLength: 100, FieldOf: "list"},
					{Name: "value", Title: "Value", Type: TypeString, MinLength: 1, MaxLength: 1000, ValueFor: "field"},
					{Name: "from", Title: "From", Type: TypeString, Pattern: fromPattern, MaxLength: 140},
				}},
				{Name: "assignTo", Title: "Assign to", Type: TypeCodes, RefersTo: store.CollRole, Pattern: codePattern, MaxLength: 32,
					ShownIf: "type", ShownFor: []string{store.StepClientTask, store.StepApproval}},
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
			{Collection: store.CollWorkflowStep, Field: "parent", Title: "Steps in the loop", List: store.CollWorkflowStep},
		},
		verifyWith: verifyStepTree,
		verifyIn:   verifyStep,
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
// that fits; a system action and an upsert set properties of the list (an
// upsert also those set only on creation), each to a value it takes or from
// a field; an upsert is identified by properties it sets; a copy copies
// properties of the list that can change; a loop says whose records it goes
// through; the questions of an approval have names of their own. Cancelling
// with a warning needs the warning. A system job only says which one. How the steps go together (loops,
// approvals) verifyStepTree checks.
func verifyStep(c *Catalog, r Row) map[string]string {
	errs := map[string]string{}
	if w, _ := r["cancelWarning"].(string); r["cancel"] == store.CancelWarning && w == "" {
		errs["cancelWarning"] = ReasonRequired
	}
	if r["type"] == store.StepJob {
		if s, _ := r["job"].(string); s == "" {
			errs["job"] = ReasonRequired
		}
		return errs
	}
	l, ok := c.workflowListOf(r)
	if !ok {
		errs["list"] = listReason(r)
		return errs
	}
	checkConditionField(c, l, r, "condition", errs)
	typ, _ := r["type"].(string)
	rows := elements(r["set"])
	if s, _ := r["condition"].(string); typ == store.StepClientTask && s == "" {
		errs["condition"] = ReasonRequired
	} else if typ != store.StepClientTask && s != "" {
		errs["condition"] = ReasonInvalid
	}
	setting := typ == store.StepSystemAction || typ == store.StepUpsert
	switch {
	case setting && len(rows) == 0:
		errs["set"] = ReasonRequired
	case !setting && len(rows) > 0:
		errs["set"] = ReasonInvalid
	}
	var set []string
	for i, row := range rows {
		m, _ := row.(map[string]any)
		name, _ := m["field"].(string)
		value, _ := m["value"].(string)
		from, _ := m["from"].(string)
		set = append(set, name)
		if from != "" {
			f, ok := l.Field(name)
			switch {
			case !ok || f.ReadOnly || f.Immutable && typ != store.StepUpsert:
				errs[fmt.Sprintf("set.%d.field", i)] = ReasonInvalid
			case value != "":
				errs[fmt.Sprintf("set.%d.value", i)] = ReasonInvalid
			}
			continue
		}
		if _, reason := l.parseAssignmentFor(name, value, typ == store.StepUpsert); reason != "" {
			at := "value"
			if reason == ReasonUnknown {
				at, reason = "field", ReasonInvalid
			}
			errs[fmt.Sprintf("set.%d.%s", i, at)] = reason
		}
	}
	for _, name := range rowCodes(r["match"]) {
		if !slices.Contains(set, name) {
			errs["match"] = ReasonInvalid
		}
	}
	if fs := rowCodes(r["fields"]); typ == store.StepCopy && len(fs) == 0 {
		errs["fields"] = ReasonRequired
	} else {
		for _, name := range fs {
			if f, ok := l.Field(name); !ok || f.ReadOnly || f.Immutable {
				errs["fields"] = ReasonInvalid
			}
		}
	}
	if of, _ := r["of"].(string); typ == store.StepLoop && of == "" {
		errs["of"] = ReasonRequired
	}
	names := map[string]bool{}
	for i, row := range elements(r["params"]) {
		m, _ := row.(map[string]any)
		name, _ := m["name"].(string)
		if names[name] {
			errs[fmt.Sprintf("params.%d.name", i)] = ReasonDuplicate
		}
		names[name] = true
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

// assignment is a property a system action or an upsert sets: the field and
// its value as a save sends it (null clears it), or the field of a scope it
// comes from (from: object:<field>, <loop step>:<field>).
type assignment struct {
	field string
	value json.RawMessage
	from  string
}

// parseAssignment returns what setting the field name of l to the text value
// sends, and a reason if it cannot: ReasonUnknown for a field that is not
// there or cannot change, else the reason of its value.
func (l *List) parseAssignment(name, value string) (assignment, string) {
	return l.parseAssignmentFor(name, value, false)
}

// parseAssignmentFor is parseAssignment; create: the field may be one that
// is set only when a record is created (an upsert's).
func (l *List) parseAssignmentFor(name, value string, create bool) (assignment, string) {
	f, ok := l.Field(name)
	if !ok || f.ReadOnly || f.Immutable && !create {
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
				{Name: "code", Title: "Run", Type: TypeCode, Pattern: codePattern, MaxLength: 32, NumberRange: store.WorkflowRunRange},
				workflowField,
				{Name: "trigger", Title: "Trigger", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowTrigger},
				{Name: "event", Title: "Event", Type: TypeChoice, Options: runEvents},
				listField("List"),
				{Name: "key", Title: "Object", Type: TypeString, MaxLength: 200},
				// The values and rules come from the schema file (catalog.go).
				{Name: "status", Title: "Status", Type: TypeChoice, Required: true},
				{Name: "doneAt", Title: "Done", Type: TypeDateTime},
				{Name: "cancelledAt", Title: "Cancelled", Type: TypeDateTime},
				{Name: "failedAt", Title: "Failed", Type: TypeDateTime},
				{Name: "message", Title: "Message", Type: TypeString, MinLength: 1, MaxLength: 1000},
				{Name: "restartOf", Title: "Restart of", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowRun, NumberRange: store.WorkflowRunRange},
				{Name: "queue", Title: "Queue", Type: TypeString, MinLength: 1, MaxLength: 1000, Hidden: true},
				{Name: "queuedAt", Title: "Queued", Type: TypeDateTime, Hidden: true},
			},
			standardFields,
		)),
		DefaultSort: []Sort{{Field: "createdAt", Desc: true}},
		Search:      []string{"code", "workflow", "key"},
		Unique:      []string{"code"},
		// The _id of the object: its key is shown. The changes are values of
		// the object's fields: the approval shows them.
		Omitted: []string{"record", "changes"},
		References: []Reference{
			{Collection: store.CollWorkflowRunStep, Field: "run", Title: "Steps", List: store.CollWorkflowRunStep},
			{Collection: store.CollWorkflowRun, Field: "restartOf", Title: "Restarted as", List: store.CollWorkflowRun},
		},
		Actions: []Action{retryRunAction, cancelRunAction, restartRunAction},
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
				{Name: "run", Title: "Run", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowRun, NumberRange: store.WorkflowRunRange},
				workflowField,
				{Name: "step", Title: "Step", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWorkflowStep},
				{Name: "seq", Title: "Sequence", Type: TypeInt},
				{Name: "title", Title: "Title", Type: TypeString, MinLength: 1, MaxLength: 100},
				{Name: "type", Title: "Type", Type: TypeChoice, Options: allStepTypes},
				{Name: "job", Title: "Job", Type: TypeChoice, Options: systemJobs, Hidden: true},
				listField("List"),
				{Name: "parent", Title: "In loop", Type: TypeCode, Pattern: codePattern, MaxLength: 32, Hidden: true},
				// The values and rules come from the schema file (catalog.go).
				{Name: "status", Title: "Status", Type: TypeChoice, Required: true},
				{Name: "activatedAt", Title: "Activated", Type: TypeDateTime},
				{Name: "doneAt", Title: "Done", Type: TypeDateTime},
				{Name: "cancelledAt", Title: "Cancelled", Type: TypeDateTime},
				{Name: "failedAt", Title: "Failed", Type: TypeDateTime},
				{Name: "result", Title: "Result", Type: TypeString, MinLength: 1, MaxLength: 1000},
				{Name: "message", Title: "Message", Type: TypeString, MinLength: 1, MaxLength: 1000},
				{Name: "decision", Title: "Decision", Type: TypeChoice, Options: decisions, Hidden: true},
				{Name: "decidedBy", Title: "Decided by", Type: TypeString, MinLength: 1, MaxLength: 200, Hidden: true},
				{Name: "decidedAt", Title: "Decided", Type: TypeDateTime, Hidden: true},
				{Name: "loopDone", Title: "Records done", Type: TypeInt, Hidden: true},
				{Name: "loopTotal", Title: "Records", Type: TypeInt, Hidden: true},
			},
			standardFields,
		)),
		DefaultSort: []Sort{{Field: "run", Desc: true}, {Field: "seq"}},
		Search:      []string{"run", "step", "title", "message"},
		// The answers of an approval, by the names of its questions.
		Omitted: []string{"params"},
	}
}
