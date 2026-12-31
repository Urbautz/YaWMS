package store

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The workflows of the initial data (docs/DATA_MODEL.md, workflows): created
// at the first start (Bootstrap) and, for a database from before the
// workflows, by the upgrade that creates base.workflowdefinition. A
// definition, trigger or step keeps being active or not across -init; the
// rest comes back as seeded. How workflows run is in package list
// (workflow_engine.go).

// Values of the fields of workflows.
const (
	// WorkflowTrigger event
	EventCreate = "create"
	EventChange = "change"
	EventDelete = "delete"
	// EventCycle: by time, every everyMinutes minutes (schedule.go).
	EventCycle = "cycle"
	// WorkflowStep type
	StepClientTask   = "clientTask"
	StepSystemAction = "systemAction"
	StepApproval     = "approval"
	StepLoop         = "loop"
	StepCopy         = "copy"
	StepUpsert       = "upsert"
	// StepJob: a system job (package jobs), done by a job Child: the only
	// type of step of the workflows of cyclic triggers; in a run with an
	// object Dad has it done in the background.
	StepJob = "job"
	// WorkflowStep job (package jobs)
	JobCleanupLogs     = "cleanupLogs"
	JobUpsertLocations = "upsertLocations" // the locations of the definition of the run's object (internal/location)
	// WorkflowStep of, set from: the run's object
	ScopeObject = "object"
	// ScopeParent: a loop goes through the records of the record of the loop it is in.
	ScopeParent = "parent"
	// WorkflowStep cancel: whether a run may be cancelled or restarted once
	// the step is in progress or done
	CancelAllowed   = "allowed"
	CancelWarning   = "warning"
	CancelForbidden = "forbidden"
	// WorkflowRun status
	RunActive    = "active"
	RunDone      = "done"
	RunCancelled = "cancelled"
	// RunFailed: a run of a cyclic trigger, or its step, that failed (jobruns.go).
	RunFailed = "failed"
	// WorkflowRunStep status (RunActive, RunDone, RunCancelled, and these)
	RunStepWaiting = "waiting"
	RunStepWIP     = "wip"
	RunStepSkipped = "skipped"
	// WorkflowRunStep decision of an approval
	DecisionApproved = "approved"
	DecisionRejected = "rejected"
)

// MaintainItemWorkflow is the workflow every new item goes through.
const MaintainItemWorkflow = "MAINTAIN_ITEM"

// MaintainFamilyWorkflow passes a change of the measures and weights of an
// item on to the other items of its family, once a user approved it.
const MaintainFamilyWorkflow = "MAINTAIN_FAMILY"

// LogCleanupWorkflow deletes old entries of the transaction log (sys.logs).
const LogCleanupWorkflow = "LOG_CLEANUP"

// MaintainLocationsWorkflow creates and updates the locations of a location
// definition after a change of it, of one of its groups or of its rankings.
const MaintainLocationsWorkflow = "MAINTAIN_LOCATIONS"

// Fields whose change makes MaintainLocationsWorkflow create and update the
// locations: of a definition, of a group (what its locations get) and of a
// ranking.
var (
	locationDefinitionFields = []string{"type", "dimensions", "format", "displayFormat", "storeInSelector", "checkCode", "exceptions", "derivedDimensions", "groupPatterns", "active"}
	locationGroupFields      = []string{"lengthMm", "widthMm", "heightMm", "groupWidthMm", "maxWeightMg", "maxDevices", "responsibleUser", "costCenter", "costValue"}
	locationRankingFields    = []string{"method", "sorting", "weighted", "active"}
)

// familyFields are the fields that MaintainFamilyWorkflow passes on: the
// weights and the net and gross measures (fields of the list of the items).
var familyFields = []string{"netWeightMg", "grossWeightMg",
	"net.lengthMm", "net.widthMm", "net.heightMm", "gross.lengthMm", "gross.widthMm", "gross.heightMm"}

// seedWorkflow is a workflow of the initial data with its triggers and steps.
type seedWorkflow struct {
	code, description string
	triggers          []seedTrigger
	steps             []seedWorkflowStep
}

type seedTrigger struct {
	code, description, list, event string
	fields, queueBy                []string
	onePerObject                   bool
	everyMinutes                   int64 // cycle
	when                           any   // a condition (rules.go); nil: always
}

type seedWorkflowStep struct {
	code      string
	seq       int64
	title     string
	typ, list string
	job       string // job: what it does
	condition any    // client task: a condition (rules.go)
	// parent is the loop the step is in; onlyIf an answer of an approval.
	parent, onlyIf string
	params         []seedParam  // approval
	of             string       // loop
	fields         []string     // copy
	match          []string     // upsert
	set            []seedSetRow // upsert
}

type seedParam struct{ name, title string }

// seedSetRow is a property an upsert sets: from a field of a scope.
type seedSetRow struct{ field, from string }

// optional fields of a seeded step: those it does not have are unset.
var seedStepOptional = []string{"condition", "set", "parent", "onlyIf", "params", "of", "fields", "match", "list", "job"}

// itemMeasures: the measures of prefix (gross …) are all there and above 0.
func itemMeasures(prefix string) any {
	var all []any
	for _, d := range measureNames {
		all = append(all, ruleIs(prefix+"."+d.name, "gt", 0))
	}
	return ruleAnd(all...)
}

// seedWorkflows are the workflows of the initial data.
func seedWorkflows() []seedWorkflow {
	return []seedWorkflow{{
		code: MaintainItemWorkflow, description: "Maintain item masterdata",
		triggers: []seedTrigger{{code: "ITEM_CREATED", description: "A new item gets its master data maintained",
			list: CollItem, event: EventCreate, onePerObject: true}},
		steps: []seedWorkflowStep{
			{code: "ITEM_TYPE", seq: 10, title: "Select Item Type", typ: StepClientTask, list: CollItem,
				condition: ruleIs("itemType", "ne", "UNKNOWN")},
			{code: "ITEM_MEASURES", seq: 20, title: "Set measures", typ: StepClientTask, list: CollItem,
				condition: itemMeasures("gross")},
			{code: "ITEM_HU_TYPES", seq: 30, title: "Assign Handling Unit types", typ: StepClientTask, list: CollItem,
				condition: map[string]any{"op": "count", "ref": CollItemHUT + ":sku", "cmp": "gt", "value": 0}},
		},
	}, {
		code: MaintainFamilyWorkflow, description: "Maintain item family",
		triggers: []seedTrigger{{code: "FAMILY_CHANGED", description: "A change of the measures or weights of an item goes to the other items of its family",
			list: CollItem, event: EventChange, fields: familyFields, queueBy: []string{"company", "family"},
			when: ruleNotEmpty("family")}},
		steps: []seedWorkflowStep{
			{code: "FAMILY_APPROVE", seq: 10, title: "Approve family change", typ: StepApproval, list: CollItem,
				params: []seedParam{{name: "huts", title: "Also assign / update HU types"}}},
			{code: "FAMILY_ITEMS", seq: 20, title: "Update family items", typ: StepLoop, list: CollItem, of: ScopeObject},
			{code: "FAMILY_COPY", seq: 21, title: "Copy measures and weights", typ: StepCopy, list: CollItem, parent: "FAMILY_ITEMS",
				fields: familyFields},
			{code: "FAMILY_HUTS", seq: 22, title: "HU types of the item", typ: StepLoop, list: CollItemHUT, of: ScopeObject,
				parent: "FAMILY_ITEMS", onlyIf: "FAMILY_APPROVE:huts"},
			{code: "FAMILY_HUT_UPSERT", seq: 23, title: "Assign or update HU type", typ: StepUpsert, list: CollItemHUT, parent: "FAMILY_HUTS",
				match: []string{"company", "sku", "hut"},
				set: []seedSetRow{
					{field: "company", from: "FAMILY_ITEMS:company"}, {field: "sku", from: "FAMILY_ITEMS:sku"},
					{field: "hut", from: "FAMILY_HUTS:hut"}, {field: "maxQty", from: "FAMILY_HUTS:maxQty"},
					{field: "pattern", from: "FAMILY_HUTS:pattern"}, {field: "active", from: "FAMILY_HUTS:active"},
				}},
		},
	}, {
		code: LogCleanupWorkflow, description: "Clean up the logs",
		triggers: []seedTrigger{{code: "LOG_CLEANUP_CYCLE", description: "Every 10 minutes, the log entries kept long enough are deleted",
			event: EventCycle, everyMinutes: 10}},
		steps: []seedWorkflowStep{
			{code: "LOG_CLEANUP_DELETE", seq: 10, title: "Delete old log entries", typ: StepJob, job: JobCleanupLogs},
		},
	}, {
		code: MaintainLocationsWorkflow, description: "Maintain locations",
		// One queue per definition: its runs one after the other.
		triggers: []seedTrigger{
			{code: "LOCDEF_CREATED", description: "A new location definition creates its locations",
				list: CollLocationDefinition, event: EventCreate, queueBy: []string{"code"}},
			{code: "LOCDEF_CHANGED", description: "A change of a location definition goes to its groups and locations",
				list: CollLocationDefinition, event: EventChange, fields: locationDefinitionFields, queueBy: []string{"code"}},
			{code: "LOCGROUP_CHANGED", description: "A change of a location group goes to its locations",
				list: CollLocationGroup, event: EventChange, fields: locationGroupFields, queueBy: []string{"definition"}},
			{code: "LOCRANK_CREATED", description: "A new location ranking ranks the locations of its definition",
				list: CollLocationRanking, event: EventCreate, queueBy: []string{"definition"}},
			{code: "LOCRANK_CHANGED", description: "A changed location ranking ranks the locations of its definition again",
				list: CollLocationRanking, event: EventChange, fields: locationRankingFields, queueBy: []string{"definition"}},
			{code: "LOCRANK_DELETED", description: "The ranks of a deleted location ranking are removed from the locations",
				list: CollLocationRanking, event: EventDelete, queueBy: []string{"definition"}},
		},
		steps: []seedWorkflowStep{
			{code: "LOCATIONS_UPSERT", seq: 10, title: "Create and update locations", typ: StepJob, job: JobUpsertLocations},
		},
	}}
}

// seedWorkflowsOf returns the seeded workflow with the given code.
func seedWorkflowsOf(code string) []seedWorkflow {
	return slices.DeleteFunc(seedWorkflows(), func(w seedWorkflow) bool { return w.code != code })
}

// SeedWorkflowConditions returns the conditions of the seeded triggers (when)
// and steps (condition) by code, with their lists. For tests in package list.
func SeedWorkflowConditions() (map[string]string, map[string]string, error) {
	conds, lists := map[string]string{}, map[string]string{}
	for _, w := range seedWorkflows() {
		for _, t := range w.triggers {
			js, err := ruleJSON(t.when)
			if err != nil {
				return nil, nil, err
			}
			conds[t.code], lists[t.code] = js, t.list
		}
		for _, st := range w.steps {
			js, err := ruleJSON(st.condition)
			if err != nil {
				return nil, nil, err
			}
			conds[st.code], lists[st.code] = js, st.list
		}
	}
	return conds, lists, nil
}

// SeedWorkflowDocs returns the documents of the seeded triggers and steps,
// without the fields YaWMS adds (_id, version …). For tests in package list.
func SeedWorkflowDocs() (triggers, steps []bson.D, err error) {
	for _, st := range workflowSteps() {
		d, err := st.doc()
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", st.label, err)
		}
		switch st.coll {
		case CollWorkflowTrigger:
			triggers = append(triggers, d)
		case CollWorkflowStep:
			steps = append(steps, d)
		}
	}
	return triggers, steps, nil
}

// workflowSteps are the seed steps of the workflows: each definition, then
// its steps, then its triggers.
func workflowSteps() []seedStep { return workflowSeedSteps(seedWorkflows()) }

// workflowSeedSteps are the seed steps of the workflows ws.
func workflowSeedSteps(ws []seedWorkflow) []seedStep {
	keep := []string{"active"}
	var steps []seedStep
	for _, w := range ws {
		steps = append(steps, seedStep{coll: CollWorkflow, filter: bson.D{e("code", w.code)}, label: CollWorkflow + " " + w.code, keep: keep,
			doc: func() (bson.D, error) {
				return bson.D{e("code", w.code), e("description", w.description), e("active", true)}, nil
			}})
		for _, st := range w.steps {
			// Whether a run may be cancelled is the admin's choice.
			keep := append(slices.Clone(keep), "cancel", "cancelWarning")
			// Who approves is the admin's choice too.
			if st.typ == StepApproval {
				keep = append(keep, "assignTo")
			}
			doc, err := seedStepDoc(w.code, st)
			var unset []string
			for _, f := range seedStepOptional {
				if err == nil && !hasKey(doc, f) {
					unset = append(unset, f)
				}
			}
			steps = append(steps, seedStep{coll: CollWorkflowStep, filter: bson.D{e("code", st.code)}, label: CollWorkflowStep + " " + st.code, keep: keep,
				unset: unset,
				doc: func() (bson.D, error) {
					if err != nil {
						return nil, err
					}
					return append(doc, e("cancel", CancelAllowed), e("active", true)), nil
				}})
		}
		for _, t := range w.triggers {
			st := seedStep{coll: CollWorkflowTrigger, filter: bson.D{e("code", t.code)}, label: CollWorkflowTrigger + " " + t.code, keep: keep,
				doc: func() (bson.D, error) {
					d := bson.D{e("code", t.code), e("description", t.description), e("workflow", w.code), e("event", t.event)}
					if t.event == EventCycle {
						return append(d, e("everyMinutes", t.everyMinutes), e("active", true)), nil
					}
					d = append(d, e("list", t.list))
					if len(t.fields) > 0 {
						d = append(d, e("fields", toA(t.fields)))
					}
					if len(t.queueBy) > 0 {
						d = append(d, e("queueBy", toA(t.queueBy)))
					}
					when, err := ruleJSON(t.when)
					if err != nil {
						return nil, err
					}
					d = append(d, e("onePerObject", t.onePerObject))
					if when != "" {
						d = append(d, e("when", when))
					}
					return append(d, e("active", true)), nil
				}}
			if len(t.fields) == 0 {
				st.unset = append(st.unset, "fields")
			}
			if len(t.queueBy) == 0 {
				st.unset = append(st.unset, "queueBy")
			}
			if t.when == nil {
				st.unset = append(st.unset, "when")
			}
			if t.event == EventCycle {
				st.unset = append(st.unset, "list", "onePerObject")
			} else {
				st.unset = append(st.unset, "everyMinutes")
			}
			steps = append(steps, st)
		}
	}
	return steps
}

// seedStepDoc is the document of the seeded step st of workflow, without
// cancel and active.
func seedStepDoc(workflow string, st seedWorkflowStep) (bson.D, error) {
	d := bson.D{e("code", st.code), e("workflow", workflow), e("seq", st.seq), e("title", st.title), e("type", st.typ)}
	if st.list != "" {
		d = append(d, e("list", st.list))
	}
	if st.job != "" {
		d = append(d, e("job", st.job))
	}
	cond, err := ruleJSON(st.condition)
	if err != nil {
		return nil, err
	}
	if cond != "" {
		d = append(d, e("condition", cond))
	}
	if st.parent != "" {
		d = append(d, e("parent", st.parent))
	}
	if st.onlyIf != "" {
		d = append(d, e("onlyIf", st.onlyIf))
	}
	if len(st.params) > 0 {
		ps := bson.A{}
		for _, p := range st.params {
			ps = append(ps, bson.D{e("name", p.name), e("title", p.title)})
		}
		d = append(d, e("params", ps))
	}
	if st.of != "" {
		d = append(d, e("of", st.of))
	}
	if len(st.fields) > 0 {
		d = append(d, e("fields", toA(st.fields)))
	}
	if len(st.match) > 0 {
		d = append(d, e("match", toA(st.match)))
	}
	if len(st.set) > 0 {
		rows := bson.A{}
		for _, r := range st.set {
			rows = append(rows, bson.D{e("field", r.field), e("from", r.from)})
		}
		d = append(d, e("set", rows))
	}
	return d, nil
}

func hasKey(d bson.D, key string) bool {
	return slices.ContainsFunc(d, func(x bson.E) bool { return x.Key == key })
}

func toA(ss []string) bson.A {
	a := bson.A{}
	for _, s := range ss {
		a = append(a, s)
	}
	return a
}

// upgradeWorkflow
//
//	v1: base.workflowdefinition is new: the workflows of YaWMS are created
//	    at once, so new items of a database from before go through them.
func upgradeWorkflow(ctx context.Context, s *Store, from int) error {
	if from >= 1 {
		return nil
	}
	return seedAll(ctx, s, workflowSteps())
}

// upgradeWorkflowStep
//
//	v2: cancel, allowed: runs could always be cancelled.
//	v3: assignTo is optional (missing: all roles): nothing to do.
//	v4: approvals, loops, copies and upserts: Maintain item family, which
//	    uses them, is created.
//	v6: job steps in workflows of lists: Maintain locations, which has one,
//	    is created.
func upgradeWorkflowStep(ctx context.Context, s *Store, from int) error {
	if from == 0 {
		return nil
	}
	if from < 4 {
		if err := seedAll(ctx, s, workflowSeedSteps(seedWorkflowsOf(MaintainFamilyWorkflow))); err != nil {
			return err
		}
	}
	if from < 6 {
		if err := seedAll(ctx, s, workflowSeedSteps(seedWorkflowsOf(MaintainLocationsWorkflow))); err != nil {
			return err
		}
	}
	if from >= 2 {
		return nil
	}
	var docs []struct {
		ID      bson.ObjectID `bson:"_id"`
		Version int64         `bson:"version"`
	}
	if err := findAll(ctx, s.db, CollWorkflowStep, bson.D{e("cancel", bson.D{e("$exists", false)})},
		options.Find().SetProjection(bson.D{e("version", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		if _, err := s.UpdateVersioned(ctx, CollWorkflowStep, d.ID, d.Version, bson.D{e("cancel", CancelAllowed)}, ActorDad); err != nil {
			return fmt.Errorf("workflow step %v: %w", d.ID, err)
		}
	}
	return nil
}

// upgradeWorkflowTrigger
//
//	v2: fields replaces field: a trigger's field becomes its one field.
//	v3: cycles: Clean up the logs, which uses one, is created.
func upgradeWorkflowTrigger(ctx context.Context, s *Store, from int) error {
	if from == 0 || from >= 3 {
		return nil // from 0: upgradeWorkflow creates all workflows
	}
	if err := seedAll(ctx, s, workflowSeedSteps(seedWorkflowsOf(LogCleanupWorkflow))); err != nil {
		return err
	}
	if from >= 2 {
		return nil
	}
	var docs []struct {
		ID      bson.ObjectID `bson:"_id"`
		Field   string        `bson:"field"`
		Version int64         `bson:"version"`
	}
	if err := findAll(ctx, s.db, CollWorkflowTrigger, bson.D{e("field", bson.D{e("$exists", true)})},
		options.Find().SetProjection(bson.D{e("field", 1), e("version", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		var set bson.D
		if d.Field != "" {
			set = bson.D{e("fields", bson.A{d.Field})}
		}
		if _, err := s.UpdateVersionedUnset(ctx, CollWorkflowTrigger, d.ID, d.Version, set, []string{"field"}, ActorDad); err != nil {
			return fmt.Errorf("workflow trigger %v: %w", d.ID, err)
		}
	}
	return nil
}

// upgradeWorkflowRun
//
//	v3: a cancelled run is no longer in its object's workflowRuns: those
//	cancelled before are taken out.
func upgradeWorkflowRun(ctx context.Context, s *Store, from int) error {
	if from == 0 || from >= 3 {
		return nil
	}
	var runs []struct {
		Code   string        `bson:"code"`
		List   string        `bson:"list"`
		Record bson.ObjectID `bson:"record"`
	}
	if err := findAll(ctx, s.db, CollWorkflowRun, bson.D{e("status", RunCancelled)},
		options.Find().SetProjection(bson.D{e("code", 1), e("list", 1), e("record", 1)}), &runs); err != nil {
		return err
	}
	type object struct {
		list   string
		record bson.ObjectID
	}
	cancelled := map[object][]string{}
	var order []object
	for _, r := range runs {
		o := object{r.List, r.Record}
		if _, ok := cancelled[o]; !ok {
			order = append(order, o)
		}
		cancelled[o] = append(cancelled[o], r.Code)
	}
	for _, o := range order {
		var docs []struct {
			ID      bson.ObjectID `bson:"_id"`
			Runs    []string      `bson:"workflowRuns"`
			Version int64         `bson:"version"`
		}
		// The list of a run is its collection; one that is gone has no documents.
		if err := findAll(ctx, s.db, o.list, bson.D{e("_id", o.record), e(WorkflowRunsField, bson.D{e("$in", cancelled[o])})},
			options.Find().SetProjection(bson.D{e(WorkflowRunsField, 1), e("version", 1)}), &docs); err != nil {
			return err
		}
		for _, d := range docs {
			keep := bson.A{}
			for _, c := range d.Runs {
				if !slices.Contains(cancelled[o], c) {
					keep = append(keep, c)
				}
			}
			if _, err := s.UpdateVersioned(ctx, o.list, d.ID, d.Version, bson.D{e(WorkflowRunsField, keep)}, ActorDad); err != nil {
				return fmt.Errorf("%s %v: %w", o.list, d.ID, err)
			}
		}
	}
	return nil
}
