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
	// WorkflowStep type
	StepClientTask   = "clientTask"
	StepSystemAction = "systemAction"
	// WorkflowStep cancel: whether a run may be cancelled or restarted once
	// the step is in progress or done
	CancelAllowed   = "allowed"
	CancelWarning   = "warning"
	CancelForbidden = "forbidden"
	// WorkflowRun status
	RunActive    = "active"
	RunDone      = "done"
	RunCancelled = "cancelled"
	// WorkflowRunStep status (RunActive, RunDone, RunCancelled, and these)
	RunStepWaiting = "waiting"
	RunStepWIP     = "wip"
)

// MaintainItemWorkflow is the workflow every new item goes through.
const MaintainItemWorkflow = "MAINTAIN_ITEM"

// seedWorkflow is a workflow of the initial data with its triggers and steps.
type seedWorkflow struct {
	code, description string
	triggers          []seedTrigger
	steps             []seedWorkflowStep
}

type seedTrigger struct {
	code, description, list, event, field string
	onePerObject                          bool
	when                                  any // a condition (rules.go); nil: always
}

type seedWorkflowStep struct {
	code      string
	seq       int64
	title     string
	typ, list string
	condition any // client task: a condition (rules.go)
}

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
	}}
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

// workflowSteps are the seed steps of the workflows: each definition, then
// its steps, then its triggers.
func workflowSteps() []seedStep {
	keep := []string{"active"}
	var steps []seedStep
	for _, w := range seedWorkflows() {
		steps = append(steps, seedStep{coll: CollWorkflow, filter: bson.D{e("code", w.code)}, label: CollWorkflow + " " + w.code, keep: keep,
			doc: func() (bson.D, error) {
				return bson.D{e("code", w.code), e("description", w.description), e("active", true)}, nil
			}})
		for _, st := range w.steps {
			// Whether a run may be cancelled is the admin's choice.
			keep := append(slices.Clone(keep), "cancel", "cancelWarning")
			steps = append(steps, seedStep{coll: CollWorkflowStep, filter: bson.D{e("code", st.code)}, label: CollWorkflowStep + " " + st.code, keep: keep,
				unset: []string{"set"},
				doc: func() (bson.D, error) {
					d := bson.D{e("code", st.code), e("workflow", w.code), e("seq", st.seq), e("title", st.title), e("type", st.typ), e("list", st.list)}
					cond, err := ruleJSON(st.condition)
					if err != nil {
						return nil, err
					}
					if cond != "" {
						d = append(d, e("condition", cond))
					}
					return append(d, e("cancel", CancelAllowed), e("active", true)), nil
				}})
		}
		for _, t := range w.triggers {
			st := seedStep{coll: CollWorkflowTrigger, filter: bson.D{e("code", t.code)}, label: CollWorkflowTrigger + " " + t.code, keep: keep,
				doc: func() (bson.D, error) {
					d := bson.D{e("code", t.code), e("description", t.description), e("workflow", w.code), e("list", t.list), e("event", t.event)}
					if t.field != "" {
						d = append(d, e("field", t.field))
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
			if t.field == "" {
				st.unset = append(st.unset, "field")
			}
			if t.when == nil {
				st.unset = append(st.unset, "when")
			}
			steps = append(steps, st)
		}
	}
	return steps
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
func upgradeWorkflowStep(ctx context.Context, s *Store, from int) error {
	if from == 0 || from >= 2 {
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
