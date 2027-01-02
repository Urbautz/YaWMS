package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The workflow engine (docs/DATA_MODEL.md, workflows). It runs in the
// request that changes a record, in the session's Child: there is no job
// queue yet.
//
//  1. Triggers: when a record is saved through its list (created, or a
//     property changed) or a system action changes it, the active triggers
//     of its list and event whose condition holds start runs of their
//     workflows. A run gets its code from the number range WORKFLOW_RUN and
//     a run step per active step of the workflow, the first one active; the
//     record names the run in workflowRuns. All of this is written in the
//     transaction of the record's change. A delete starts its runs after
//     the delete.
//  2. Advancing: after every change (saves, deletes, actions, system
//     actions) the active runs of the record, and of the records that it
//     refers to as one of their relations (an item HU type: its item), are
//     advanced: the active step is checked, and when it is done the next one
//     becomes active and is checked, until one is not done or the run is.
//     A client task is done when its condition holds; a system action sets
//     its properties. What fails is kept as the run step's message, and
//     tried again at the next change; it never fails the change itself.
//
// The writes of system actions start and advance runs too, nested at most
// maxWorkflowDepth deep. Their history entries name the run (workflowRun),
// with the actor workflow:<workflow code>.

// maxWorkflowDepth bounds how deep system actions trigger further ones.
const maxWorkflowDepth = 5

// maxStepTargets bounds the records a step is about, and the records a
// change advances the runs of.
const maxStepTargets = 1000

// ActorWorkflow is the actor of the changes a workflow makes.
func ActorWorkflow(workflow string) string { return "workflow:" + workflow }

// wfCall is one change and what it causes: how deep in system actions it
// is, and the runs being advanced (so a system action's own change does not
// advance its run again).
type wfCall struct {
	depth int
	busy  map[string]bool
}

func newCall() *wfCall { return &wfCall{busy: map[string]bool{}} }

func (c *wfCall) deeper() *wfCall { return &wfCall{depth: c.depth + 1, busy: c.busy} }

// --- the configuration: triggers and steps ---

type wfTrigger struct {
	code, workflow, list, event string
	fields, queueBy             []string
	onePerObject                bool
	when                        *Node // nil: always
}

type wfStep struct {
	code, workflow, title, typ, list string
	seq                              int64
	active                           bool
	condition                        *Node
	set                              []assignment
	// parent is the loop the step is in; onlyIf the answer of an approval
	// (<step>:<param>) without which it is skipped.
	parent, onlyIf string
	of             string   // loop: object or a loop it is in
	params         []wfParam // approval: its questions
	fields         []string // copy
	match          []string // upsert
	job            string   // system job (package jobs)
}

// wfParam is a yes/no question of an approval.
type wfParam struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// wfConfig is the configuration of the workflows at one moment.
type wfConfig struct {
	// triggers are the active triggers of active workflows that fit their
	// lists, by list and event (wfKey).
	triggers map[string][]wfTrigger
	// steps are the active steps of each workflow that fit their lists, by
	// sequence; byCode all steps that fit, also inactive ones.
	steps  map[string][]wfStep
	byCode map[string]wfStep
	// children are the active steps in each loop, by sequence.
	children map[string][]wfStep
}

func wfKey(list, event string) string { return list + "\x00" + event }

// workflowSet is the configuration, read again when one of its collections
// changes.
type workflowSet struct {
	mu    sync.Mutex
	stamp string
	cfg   *wfConfig
}

type wfDefinitionDoc struct {
	Code   string `bson:"code"`
	Active bool   `bson:"active"`
}

type wfTriggerDoc struct {
	Code         string   `bson:"code"`
	Workflow     string   `bson:"workflow"`
	List         string   `bson:"list"`
	Event        string   `bson:"event"`
	Fields       []string `bson:"fields"`
	QueueBy      []string `bson:"queueBy"`
	OnePerObject bool     `bson:"onePerObject"`
	When         string   `bson:"when"`
	Active       bool     `bson:"active"`
}

type wfStepDoc struct {
	Code      string `bson:"code"`
	Workflow  string `bson:"workflow"`
	Seq       int64  `bson:"seq"`
	Title     string `bson:"title"`
	Type      string `bson:"type"`
	List      string `bson:"list"`
	Condition string `bson:"condition"`
	Set       []struct {
		Field string `bson:"field"`
		Value string `bson:"value"`
		From  string `bson:"from"`
	} `bson:"set"`
	Parent string `bson:"parent"`
	OnlyIf string `bson:"onlyIf"`
	Of     string `bson:"of"`
	Params []wfParamDoc `bson:"params"`
	Fields []string     `bson:"fields"`
	Match  []string     `bson:"match"`
	Job    string       `bson:"job"`
	Active bool         `bson:"active"`
}

// wfParamDoc is a question of an approval (base.workflowstep params).
type wfParamDoc struct {
	Name  string `bson:"name"`
	Title string `bson:"title"`
}

// workflowConfig returns the configuration of the workflows as it is now.
func (en *Engine) workflowConfig(ctx context.Context) (*wfConfig, error) {
	db := en.s.DB()
	stamp := ""
	for _, coll := range []string{store.CollWorkflow, store.CollWorkflowTrigger, store.CollWorkflowStep} {
		var ids []struct {
			ID      bson.ObjectID `bson:"_id"`
			Version int64         `bson:"version"`
		}
		cur, err := db.Collection(coll).Find(ctx, bson.D{},
			options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetProjection(bson.D{{Key: "version", Value: 1}}))
		if err != nil {
			return nil, fmt.Errorf("workflows: %w", err)
		}
		if err := cur.All(ctx, &ids); err != nil {
			return nil, fmt.Errorf("workflows: %w", err)
		}
		stamp += fmt.Sprint(ids)
	}
	en.workflows.mu.Lock()
	defer en.workflows.mu.Unlock()
	if en.workflows.cfg != nil && en.workflows.stamp == stamp {
		return en.workflows.cfg, nil
	}
	var defs []wfDefinitionDoc
	var triggers []wfTriggerDoc
	var steps []wfStepDoc
	for _, q := range []struct {
		coll string
		out  any
	}{{store.CollWorkflow, &defs}, {store.CollWorkflowTrigger, &triggers}, {store.CollWorkflowStep, &steps}} {
		cur, err := db.Collection(q.coll).Find(ctx, bson.D{}, options.Find().SetSort(bson.D{{Key: "code", Value: 1}}))
		if err != nil {
			return nil, fmt.Errorf("workflows: %w", err)
		}
		if err := cur.All(ctx, q.out); err != nil {
			return nil, fmt.Errorf("workflows: %w", err)
		}
	}
	active := map[string]bool{}
	for _, d := range defs {
		active[d.Code] = d.Active
	}
	cfg := &wfConfig{triggers: map[string][]wfTrigger{}, steps: map[string][]wfStep{}, byCode: map[string]wfStep{}, children: map[string][]wfStep{}}
	for _, d := range triggers {
		if t, ok := en.cat.parseTrigger(d); ok && d.Active && active[d.Workflow] {
			cfg.triggers[wfKey(t.list, t.event)] = append(cfg.triggers[wfKey(t.list, t.event)], t)
		}
	}
	for _, d := range steps {
		st, ok := en.cat.parseStep(d)
		if !ok {
			continue
		}
		cfg.byCode[st.code] = st
	}
	for _, code := range slices.Sorted(maps.Keys(cfg.byCode)) {
		// A step in a loop is left out with its loop: inactive, gone or no loop.
		if st := cfg.byCode[code]; cfg.inUse(st) {
			cfg.steps[st.workflow] = append(cfg.steps[st.workflow], st)
			if st.parent != "" {
				cfg.children[st.parent] = append(cfg.children[st.parent], st)
			}
		}
	}
	for _, s := range cfg.steps {
		slices.SortStableFunc(s, func(a, b wfStep) int { return int(a.seq - b.seq) })
	}
	for _, s := range cfg.children {
		slices.SortStableFunc(s, func(a, b wfStep) int { return int(a.seq - b.seq) })
	}
	en.workflows.stamp, en.workflows.cfg = stamp, cfg
	return cfg, nil
}

// inUse reports whether the step st is in the runs that start: it is active,
// and so are the loops it is in, in its workflow.
func (cfg *wfConfig) inUse(st wfStep) bool {
	for range maxLoopDepth + 1 {
		if !st.active {
			return false
		}
		if st.parent == "" {
			return true
		}
		p, ok := cfg.byCode[st.parent]
		if !ok || p.typ != store.StepLoop || p.workflow != st.workflow {
			return false
		}
		st = p
	}
	return false
}

// maxLoopDepth bounds how deep loops are in each other.
const maxLoopDepth = 10

// parseTrigger returns the trigger of d, if it fits its list (verifyTrigger).
// Not a cycle: Dad starts those, and they have no runs (package dad).
func (c *Catalog) parseTrigger(d wfTriggerDoc) (wfTrigger, bool) {
	if d.Event == store.EventCycle {
		return wfTrigger{}, false
	}
	r := Row{"list": d.List, "event": d.Event, "fields": toAnys(d.Fields), "queueBy": toAnys(d.QueueBy), "when": d.When}
	if len(verifyTrigger(c, r)) > 0 {
		return wfTrigger{}, false
	}
	t := wfTrigger{code: d.Code, workflow: d.Workflow, list: d.List, event: d.Event, fields: d.Fields, queueBy: d.QueueBy, onePerObject: d.OnePerObject}
	if d.When != "" {
		var n Node
		if json.Unmarshal([]byte(d.When), &n) != nil {
			return wfTrigger{}, false
		}
		t.when = &n
	}
	return t, true
}

// parseStep returns the step of d, if it fits its list (verifyStep). A
// system job has no list: a job Child does it (package jobs), never in a loop.
func (c *Catalog) parseStep(d wfStepDoc) (wfStep, bool) {
	if d.Type == store.StepJob {
		if d.Job == "" || d.Parent != "" {
			return wfStep{}, false
		}
		return wfStep{code: d.Code, workflow: d.Workflow, title: d.Title, typ: d.Type, seq: d.Seq, active: d.Active, job: d.Job}, true
	}
	set := []any{}
	for _, a := range d.Set {
		m := map[string]any{"field": a.Field, "value": a.Value}
		if a.From != "" {
			m["from"] = a.From
		}
		set = append(set, m)
	}
	params := []any{}
	var names []wfParam
	for _, p := range d.Params {
		params = append(params, map[string]any{"name": p.Name, "title": p.Title})
		names = append(names, wfParam{Name: p.Name, Title: p.Title})
	}
	r := Row{"list": d.List, "type": d.Type, "condition": d.Condition, "set": set, "params": params, "of": d.Of,
		"fields": toAnys(d.Fields), "match": toAnys(d.Match)}
	if len(verifyStep(c, r)) > 0 {
		return wfStep{}, false
	}
	l := c.lists[d.List]
	st := wfStep{code: d.Code, workflow: d.Workflow, title: d.Title, typ: d.Type, list: d.List, seq: d.Seq, active: d.Active,
		parent: d.Parent, onlyIf: d.OnlyIf, of: d.Of, params: names, fields: d.Fields, match: d.Match}
	if d.Condition != "" {
		var n Node
		if json.Unmarshal([]byte(d.Condition), &n) != nil {
			return wfStep{}, false
		}
		st.condition = &n
	}
	for _, a := range d.Set {
		if a.From != "" {
			st.set = append(st.set, assignment{field: a.Field, from: a.From})
			continue
		}
		as, _ := l.parseAssignmentFor(a.Field, a.Value, d.Type == store.StepUpsert)
		st.set = append(st.set, as)
	}
	return st, true
}

// toAnys returns ss as the values of a codes field of a row.
func toAnys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// --- 1. triggers ---

// newRuns returns the runs that the triggers of l start for the record id
// on event, with state the record after the change (on delete: the last
// state) and before the record before it (change only): their codes, and
// the writes of the runs and their steps.
func (en *Engine) newRuns(ctx context.Context, l *List, event string, id bson.ObjectID, before, state Row, actor string) ([]string, []store.VersionedOp, error) {
	cfg, err := en.workflowConfig(ctx)
	if err != nil {
		return nil, nil, err
	}
	triggers := cfg.triggers[wfKey(l.ID, event)]
	if len(triggers) == 0 {
		return nil, nil, nil
	}
	ctx = allRecords(ctx)
	ev := &evaluator{c: en.cat, db: en.s.DB(), loc: time.UTC, fetched: map[string]Row{}}
	var codes []string
	var ops []store.VersionedOp
	for _, t := range triggers {
		// What a run of the workflow writes starts no run of it again.
		if actor == ActorWorkflow(t.workflow) {
			continue
		}
		var changes bson.A
		if event == store.EventChange {
			changes = changedFields(t.fields, before, state)
			if len(changes) == 0 {
				continue
			}
		}
		if t.when != nil {
			ok, err := ev.holds(ctx, l, t.when, state)
			if err != nil {
				return nil, nil, fmt.Errorf("trigger %s: %w", t.code, err)
			}
			if !ok {
				continue
			}
		}
		if t.onePerObject && event != store.EventCreate {
			n, err := en.s.DB().Collection(store.CollWorkflowRun).CountDocuments(ctx,
				bson.D{{Key: "trigger", Value: t.code}, {Key: "record", Value: id}}, options.Count().SetLimit(1))
			if err != nil {
				return nil, nil, fmt.Errorf("trigger %s: runs: %w", t.code, err)
			}
			if n > 0 {
				continue
			}
		}
		code, err := en.s.NextNumber(ctx, store.WorkflowRunRange, actor)
		if err != nil {
			return nil, nil, fmt.Errorf("trigger %s: %w", t.code, err)
		}
		var more bson.D
		if len(changes) > 0 {
			more = append(more, bson.E{Key: "changes", Value: changes})
		}
		if q, ok := queueOf(t, state); ok {
			more = append(more, bson.E{Key: "queue", Value: q}, bson.E{Key: "queuedAt", Value: time.Now().UTC().Truncate(time.Millisecond)})
		}
		ops = append(ops, runOps(code, t.workflow, t.code, event, l, id, state, cfg.steps[t.workflow], "", more)...)
		codes = append(codes, code)
	}
	return codes, ops, nil
}

// changedFields returns the fields of fields whose value differs between
// before and state, the record before and after a change: each with its
// value before and after (missing: none), in the order of fields. A field of
// an embedded object (gross.lengthMm) comes with the other fields of the
// object among fields, changed or not: measures go together (all three or
// none), so they are copied together. None if nothing changed.
func changedFields(fields []string, before, state Row) bson.A {
	groups := map[string]bool{}
	changed := false
	for _, f := range fields {
		if fmt.Sprint(before[f]) != fmt.Sprint(state[f]) {
			changed = true
			if top, _, ok := strings.Cut(f, "."); ok {
				groups[top] = true
			}
		}
	}
	out := bson.A{}
	if !changed {
		return out
	}
	for _, f := range fields {
		b, a := before[f], state[f]
		top, _, _ := strings.Cut(f, ".")
		if fmt.Sprint(b) == fmt.Sprint(a) && !groups[top] {
			continue
		}
		c := bson.D{{Key: "field", Value: f}}
		if b != nil {
			c = append(c, bson.E{Key: "before", Value: b})
		}
		if a != nil {
			c = append(c, bson.E{Key: "after", Value: a})
		}
		out = append(out, c)
	}
	return out
}

// queueOf returns the queue of the runs that the trigger t starts for the
// record state: its workflow and the values of its queueBy fields; none if
// it has none or the record lacks one of them.
func queueOf(t wfTrigger, state Row) (string, bool) {
	if len(t.queueBy) == 0 {
		return "", false
	}
	q := t.workflow
	for _, f := range t.queueBy {
		v := state[f]
		if v == nil || v == "" {
			return "", false
		}
		q += "/" + fmt.Sprint(v)
	}
	return truncate(q, 1000), true
}

// runOps returns the writes that start the run code of workflow (started by
// trigger on event, or by a restart of the run restartOf) for the record id
// of l, state as it is, with the further fields more of the run (changes,
// queue): the run, and a run step per step, the first one not in a loop
// active. Without steps the run is done at once.
func runOps(code, workflow, trigger, event string, l *List, id bson.ObjectID, state Row, steps []wfStep, restartOf string, more bson.D) []store.VersionedOp {
	now := time.Now().UTC().Truncate(time.Millisecond)
	run := bson.D{
		{Key: "code", Value: code}, {Key: "workflow", Value: workflow}, {Key: "trigger", Value: trigger},
		{Key: "event", Value: event}, {Key: "list", Value: l.ID}, {Key: "record", Value: id},
	}
	if key := fmt.Sprint(state[l.Key]); state[l.Key] != nil {
		run = append(run, bson.E{Key: "key", Value: truncate(key, 200)})
	}
	if restartOf != "" {
		run = append(run, bson.E{Key: "restartOf", Value: restartOf})
	}
	run = append(run, more...)
	if len(steps) == 0 {
		run = append(run, bson.E{Key: "status", Value: store.RunDone}, bson.E{Key: "doneAt", Value: now})
	} else {
		run = append(run, bson.E{Key: "status", Value: store.RunActive})
	}
	ops := []store.VersionedOp{{Coll: store.CollWorkflowRun, Insert: run}}
	first := slices.IndexFunc(steps, func(st wfStep) bool { return st.parent == "" })
	for i, st := range steps {
		rs := bson.D{
			{Key: "run", Value: code}, {Key: "workflow", Value: workflow}, {Key: "step", Value: st.code}, {Key: "seq", Value: st.seq},
			{Key: "title", Value: st.title}, {Key: "type", Value: st.typ},
		}
		if st.list != "" {
			rs = append(rs, bson.E{Key: "list", Value: st.list})
		}
		if st.job != "" {
			rs = append(rs, bson.E{Key: "job", Value: st.job})
		}
		if st.parent != "" {
			rs = append(rs, bson.E{Key: "parent", Value: st.parent})
		}
		if i == first {
			rs = append(rs, bson.E{Key: "status", Value: store.RunActive}, bson.E{Key: "activatedAt", Value: now})
		} else {
			rs = append(rs, bson.E{Key: "status", Value: store.RunStepWaiting})
		}
		ops = append(ops, store.VersionedOp{Coll: store.CollWorkflowRunStep, Insert: rs})
	}
	return ops
}

// withRuns returns the value of workflowRuns of a record that had runs and
// now has codes too: at most the newest store.MaxWorkflowRuns.
func withRuns(had any, codes []string) bson.A {
	all := slices.Concat(rowCodes(had), codes)
	if len(all) > store.MaxWorkflowRuns {
		all = all[len(all)-store.MaxWorkflowRuns:]
	}
	out := bson.A{}
	for _, c := range all {
		out = append(out, c)
	}
	return out
}

// change writes the changes ch to the record oid of l (row: as it is, at
// version), with the runs they start, and then advances the runs: the
// change of a save, or by the workflow run run (its system action).
func (en *Engine) change(ctx context.Context, l *List, oid bson.ObjectID, row Row, version int64, ch Changes, actor, run string, call *wfCall) error {
	codes, runOps, err := en.newRuns(ctx, l, store.EventChange, oid, row, row.with(ch), actor)
	if err != nil {
		return fmt.Errorf("list %s: %w", l.ID, err)
	}
	set := ch.Set
	if len(codes) > 0 {
		set = append(slices.Clone(set), bson.E{Key: store.WorkflowRunsField, Value: withRuns(row[store.WorkflowRunsField], codes)})
	}
	ops := append([]store.VersionedOp{{Coll: l.Collection, ID: oid, Version: version, Set: set, Unset: ch.Unset, Run: run}}, runOps...)
	if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
		return en.writeError(l, ch.Set, err)
	}
	if after, err := en.row(ctx, l, oid.Hex()); err == nil {
		en.afterWrite(ctx, l, oid, after, call)
	}
	return nil
}

// --- 2. advancing ---

type wfRunDoc struct {
	ID       bson.ObjectID `bson:"_id"`
	Code     string        `bson:"code"`
	Workflow string        `bson:"workflow"`
	Trigger  string        `bson:"trigger"`
	Event    string        `bson:"event"`
	List     string        `bson:"list"`
	Record   bson.ObjectID `bson:"record"`
	Status   string        `bson:"status"`
	Changes  []wfChange    `bson:"changes"`
	Queue    string        `bson:"queue"`
	QueuedAt time.Time     `bson:"queuedAt"`
	Version  int64         `bson:"version"`
}

// wfChange is a field that the change which started a run changed
// (workflow.run changes): its value before and after, nil for none.
type wfChange struct {
	Field  string `bson:"field"`
	Before any    `bson:"before"`
	After  any    `bson:"after"`
}

type wfRunStepDoc struct {
	ID       bson.ObjectID   `bson:"_id"`
	Step     string          `bson:"step"`
	Seq      int64           `bson:"seq"`
	Title    string          `bson:"title"`
	Type     string          `bson:"type"`
	List     string          `bson:"list"`
	Parent   string          `bson:"parent"`
	Status   string          `bson:"status"`
	Message  string          `bson:"message"`
	Decision string          `bson:"decision"`
	Params   map[string]bool `bson:"params"`
	Version  int64           `bson:"version"`
}

// afterWrite advances the active runs of the record id of l (state: as it
// is now, or was last) and of the records that refer to it as one of their
// relations. Errors are logged: they never fail the change.
func (en *Engine) afterWrite(ctx context.Context, l *List, id bson.ObjectID, state Row, call *wfCall) {
	ctx = allRecords(ctx)
	records := []bson.ObjectID{id}
	owners, err := en.relationOwners(ctx, l, state)
	if err != nil {
		slog.WarnContext(ctx, "workflow: records related to a change", "list", l.ID, "id", id.Hex(), "err", err)
	}
	records = append(records, owners...)
	cur, err := en.s.DB().Collection(store.CollWorkflowRun).Find(ctx,
		bson.D{{Key: "record", Value: bson.D{{Key: "$in", Value: records}}}, {Key: "status", Value: store.RunActive}},
		options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		slog.WarnContext(ctx, "workflow: runs of a change", "list", l.ID, "id", id.Hex(), "err", err)
		return
	}
	var runs []wfRunDoc
	if err := cur.All(ctx, &runs); err != nil {
		slog.WarnContext(ctx, "workflow: runs of a change", "list", l.ID, "id", id.Hex(), "err", err)
		return
	}
	for _, r := range runs {
		if call.busy[r.Code] {
			continue
		}
		if err := en.advance(ctx, r, call); err != nil {
			slog.WarnContext(ctx, "workflow: advance run", "run", r.Code, "workflow", r.Workflow, "err", err)
		}
	}
}

// relationOwners returns the records that have the record state of l among
// their relations (a reference of their list to l's collection, e.g. the
// item of an item HU type), of lists that have active runs. Siblings (the
// items of a family) are not relations of each other here.
func (en *Engine) relationOwners(ctx context.Context, l *List, state Row) ([]bson.ObjectID, error) {
	var out []bson.ObjectID
	db := en.s.DB()
	for _, id := range slices.Sorted(maps.Keys(en.cat.lists)) {
		m := en.cat.lists[id]
		for _, r := range m.References {
			if r.Siblings || r.Collection != l.Collection || r.List == "" || state[r.Field] == nil {
				continue
			}
			n, err := db.Collection(store.CollWorkflowRun).CountDocuments(ctx,
				bson.D{{Key: "list", Value: m.ID}, {Key: "status", Value: store.RunActive}}, options.Count().SetLimit(1))
			if err != nil {
				return out, err
			}
			if n == 0 {
				continue
			}
			key := bson.D{{Key: "$in", Value: toBSONCodes(state[r.Field])}}
			filter := bson.D{{Key: m.Key, Value: key}}
			for _, there := range slices.Sorted(maps.Keys(r.With)) {
				filter = append(filter, bson.E{Key: r.With[there], Value: state[there]})
			}
			var docs []struct {
				ID bson.ObjectID `bson:"_id"`
			}
			cur, err := db.Collection(m.Collection).Find(ctx, filter, options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}).SetLimit(maxStepTargets))
			if err != nil {
				return out, err
			}
			if err := cur.All(ctx, &docs); err != nil {
				return out, err
			}
			for _, d := range docs {
				out = append(out, d.ID)
			}
		}
	}
	return out, nil
}

// toBSONCodes returns the value of a key field (a code, or the codes of a
// codes field) as bson.A.
func toBSONCodes(v any) bson.A {
	out := bson.A{}
	for _, e := range elements(v) {
		out = append(out, e)
	}
	return out
}

// errStep is why a step cannot be checked or done; its text is the
// message of the run step, set further fields of it (how far a loop got).
type errStep struct {
	msg string
	set bson.D
}

func (e *errStep) Error() string { return e.msg }

// stepResult is what checking the active step of a run gave.
type stepResult struct {
	// done: the step is done; skipped: it is not done, as an approval said
	// no (onlyIf).
	done, skipped bool
	// set are further fields of the run step (how far a loop got).
	set bson.D
	// ops are the writes of the run steps in a loop that the loop did.
	ops []store.VersionedOp
}

// advance advances the run r: checks its active step and, while one is done,
// the next. The steps in loops are done by their loops. A version conflict
// means a parallel change advances it: that one goes on. A run of a queue
// does its steps other than approvals only when no older run of the queue
// is active; when it ends, the next run of the queue goes on.
func (en *Engine) advance(ctx context.Context, r wfRunDoc, call *wfCall) error {
	call.busy[r.Code] = true
	defer delete(call.busy, r.Code)
	actor := ActorWorkflow(r.Workflow)
	runSteps := en.s.DB().Collection(store.CollWorkflowRunStep)
	for range 10000 { // each round finishes a step, or returns
		var all []wfRunStepDoc
		cur, err := runSteps.Find(ctx, bson.D{{Key: "run", Value: r.Code}}, options.Find().SetSort(bson.D{{Key: "seq", Value: 1}, {Key: "_id", Value: 1}}))
		if err != nil {
			return err
		}
		if err := cur.All(ctx, &all); err != nil {
			return err
		}
		steps := slices.DeleteFunc(slices.Clone(all), func(s wfRunStepDoc) bool { return s.Parent != "" })
		at := slices.IndexFunc(steps, func(s wfRunStepDoc) bool { return s.Status == store.RunActive || s.Status == store.RunStepWIP })
		waiting := slices.IndexFunc(steps, func(s wfRunStepDoc) bool { return s.Status == store.RunStepWaiting })
		if at < 0 {
			ops := []store.VersionedOp{}
			if waiting >= 0 {
				ops = append(ops, activate(steps[waiting], r.Code))
			} else {
				ops = append(ops, finish(r))
			}
			if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
				return ignoreConflict(err)
			}
			if waiting < 0 {
				en.advanceQueue(ctx, r.Queue, call)
				return nil
			}
			continue
		}
		st := steps[at]
		if st.Type != store.StepApproval && r.Queue != "" {
			older, err := en.olderInQueue(ctx, r)
			if err != nil {
				return err
			}
			if older != "" {
				return en.stepMessage(ctx, r, st, fmt.Sprintf("Waits for run %s.", older), nil)
			}
		}
		res, err := en.checkStep(ctx, r, st, all, call)
		var es *errStep
		switch {
		case errors.As(err, &es):
			return en.stepMessage(ctx, r, st, es.msg, es.set)
		case err != nil:
			return err
		case !res.done && !res.skipped:
			return en.stepMessage(ctx, r, st, "", nil)
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		set := bson.D{{Key: "status", Value: store.RunDone}, {Key: "doneAt", Value: now}}
		if res.skipped {
			set = bson.D{{Key: "status", Value: store.RunStepSkipped}}
		}
		set = append(set, res.set...)
		var unset []string
		if st.Message != "" {
			unset = []string{"message"}
		}
		ops := append([]store.VersionedOp{{Coll: store.CollWorkflowRunStep, ID: st.ID, Version: st.Version, Set: set, Unset: unset, Run: r.Code}}, res.ops...)
		ended := false
		if next := slices.IndexFunc(steps[at+1:], func(s wfRunStepDoc) bool { return s.Status == store.RunStepWaiting }); next >= 0 {
			ops = append(ops, activate(steps[at+1+next], r.Code))
		} else if !slices.ContainsFunc(steps, func(s wfRunStepDoc) bool { return s.ID != st.ID && !stepFinished(s.Status) }) {
			ops = append(ops, finish(r))
			ended = true
		}
		if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
			return ignoreConflict(err)
		}
		if !res.skipped {
			noteCompleted(ctx, CompletedStep{Run: r.Code, Workflow: r.Workflow, Step: st.Step, Title: st.Title, RunDone: ended})
		}
		if ended {
			en.advanceQueue(ctx, r.Queue, call)
			return nil
		}
	}
	return nil
}

// stepFinished reports whether a run step of the status is behind the run:
// done or skipped.
func stepFinished(status string) bool { return status == store.RunDone || status == store.RunStepSkipped }

// olderInQueue returns the code of an active run of the queue of r that is
// before r, if there is one.
func (en *Engine) olderInQueue(ctx context.Context, r wfRunDoc) (string, error) {
	var older struct {
		Code string `bson:"code"`
	}
	err := en.s.DB().Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{
		{Key: "queue", Value: r.Queue}, {Key: "status", Value: store.RunActive},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "queuedAt", Value: bson.D{{Key: "$lt", Value: r.QueuedAt}}}},
			bson.D{{Key: "queuedAt", Value: r.QueuedAt}, {Key: "_id", Value: bson.D{{Key: "$lt", Value: r.ID}}}},
		}},
	}, options.FindOne().SetSort(bson.D{{Key: "queuedAt", Value: 1}, {Key: "_id", Value: 1}}).SetProjection(bson.D{{Key: "code", Value: 1}})).Decode(&older)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("queue %s: %w", r.Queue, err)
	}
	return older.Code, nil
}

// advanceQueue advances the oldest active run of the queue (none: ""), now
// that the one before it ended. Errors are logged.
func (en *Engine) advanceQueue(ctx context.Context, queue string, call *wfCall) {
	if queue == "" {
		return
	}
	ctx = allRecords(ctx)
	var r wfRunDoc
	err := en.s.DB().Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "queue", Value: queue}, {Key: "status", Value: store.RunActive}},
		options.FindOne().SetSort(bson.D{{Key: "queuedAt", Value: 1}, {Key: "_id", Value: 1}})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "workflow: next run of a queue", "queue", queue, "err", err)
		return
	}
	if call.busy[r.Code] {
		return
	}
	if err := en.advance(ctx, r, call); err != nil {
		slog.WarnContext(ctx, "workflow: advance run", "run", r.Code, "workflow", r.Workflow, "err", err)
	}
}

// activate is the write that makes the waiting run step s active.
func activate(s wfRunStepDoc, run string) store.VersionedOp {
	return store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: s.ID, Version: s.Version, Run: run,
		Set: bson.D{{Key: "status", Value: store.RunActive}, {Key: "activatedAt", Value: time.Now().UTC().Truncate(time.Millisecond)}}}
}

// finish is the write that makes the run r done.
func finish(r wfRunDoc) store.VersionedOp {
	return store.VersionedOp{Coll: store.CollWorkflowRun, ID: r.ID, Version: r.Version, Run: r.Code,
		Set: bson.D{{Key: "status", Value: store.RunDone}, {Key: "doneAt", Value: time.Now().UTC().Truncate(time.Millisecond)}}}
}

func ignoreConflict(err error) error {
	if errors.Is(err, store.ErrVersionConflict) || errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// stepMessage sets the message of the run step st (none: ""), and the
// further fields set.
func (en *Engine) stepMessage(ctx context.Context, r wfRunDoc, st wfRunStepDoc, msg string, set bson.D) error {
	msg = truncate(msg, 1000)
	if msg == st.Message && len(set) == 0 {
		return nil
	}
	op := store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: st.ID, Version: st.Version, Run: r.Code, Set: set}
	if msg == "" {
		if st.Message != "" {
			op.Unset = []string{"message"}
		}
	} else {
		op.Set = append(slices.Clone(set), bson.E{Key: "message", Value: msg})
	}
	return ignoreConflict(en.s.WriteVersioned(ctx, []store.VersionedOp{op}, ActorWorkflow(r.Workflow)))
}

// checkStep checks the run step st of the run r (all: its run steps): a
// client task is done when its condition holds for the records it is about,
// a system action when it has set its properties, an approval when a user
// approved it, a loop when it has done the steps in it for each of its
// records. A step whose approval said no (onlyIf) is skipped, with the
// steps in it. An *errStep says why it cannot be.
func (en *Engine) checkStep(ctx context.Context, r wfRunDoc, st wfRunStepDoc, all []wfRunStepDoc, call *wfCall) (stepResult, error) {
	cfg, err := en.workflowConfig(ctx)
	if err != nil {
		return stepResult{}, err
	}
	def, ok := cfg.byCode[st.Step]
	if !ok || def.list != st.List || def.typ != st.Type {
		return stepResult{}, &errStep{msg: fmt.Sprintf("The step %s does not exist any more, or no longer fits its list.", st.Step)}
	}
	answers := runAnswers(all)
	if def.onlyIf != "" && !answers[def.onlyIf] {
		return stepResult{skipped: true, ops: loopStepOps(cfg, r, st.Step, all, answers, true)}, nil
	}
	if st.Type == store.StepApproval {
		return stepResult{done: st.Decision == store.DecisionApproved}, nil
	}
	if st.Type == store.StepJob {
		// Dad has a job Child do it (package jobs), which then says it is
		// done (JobStepDone). Checking it again clears its message, so Dad
		// takes it up again after a failure.
		return stepResult{}, nil
	}
	ol, ok := en.cat.Get(r.List)
	if !ok {
		return stepResult{}, &errStep{msg: fmt.Sprintf("The list %s does not exist.", r.List)}
	}
	obj, err := en.row(ctx, ol, r.Record.Hex())
	if errors.Is(err, store.ErrNotFound) {
		return stepResult{}, &errStep{msg: "The object was deleted."}
	}
	if err != nil {
		return stepResult{}, err
	}
	scope := wfScope{store.ScopeObject: {l: ol, row: obj}}
	switch st.Type {
	case store.StepClientTask:
		tl, targets, err := en.stepTargets(ctx, ol, obj, st.List, false)
		if err != nil {
			return stepResult{}, err
		}
		if len(targets) == 0 {
			return stepResult{}, nil
		}
		ev := &evaluator{c: en.cat, db: en.s.DB(), loc: time.UTC, fetched: map[string]Row{}}
		for _, t := range targets {
			ok, err := ev.holds(ctx, tl, def.condition, t)
			if err != nil {
				return stepResult{}, &errStep{msg: err.Error()}
			}
			if !ok {
				return stepResult{}, nil
			}
		}
		return stepResult{done: true}, nil
	case store.StepSystemAction:
		if call.depth >= maxWorkflowDepth {
			return stepResult{}, &errStep{msg: fmt.Sprintf("Updates of objects started each other more than %d deep.", maxWorkflowDepth)}
		}
		tl, targets, err := en.stepTargets(ctx, ol, obj, st.List, false)
		if err != nil {
			return stepResult{}, err
		}
		for _, t := range targets {
			if err := en.applyAction(ctx, tl, t, def, r, scope, call); err != nil {
				var es *errStep
				if errors.As(err, &es) {
					return stepResult{}, err
				}
				return stepResult{}, &errStep{msg: fmt.Sprintf("%s %v: %v", tl.ID, t[tl.Key], err)}
			}
		}
		return stepResult{done: true}, nil
	case store.StepLoop:
		if call.depth >= maxWorkflowDepth {
			return stepResult{}, &errStep{msg: fmt.Sprintf("Updates of objects started each other more than %d deep.", maxWorkflowDepth)}
		}
		done, total, err := en.runLoop(ctx, r, cfg, def, scope, answers, call, 0)
		progress := bson.D{{Key: "loopDone", Value: int64(done)}, {Key: "loopTotal", Value: int64(total)}}
		var es *errStep
		if errors.As(err, &es) {
			es.set = progress
			return stepResult{}, es
		}
		if err != nil {
			return stepResult{}, err
		}
		return stepResult{done: true, set: progress, ops: loopStepOps(cfg, r, st.Step, all, answers, false)}, nil
	case store.StepCopy, store.StepUpsert:
		return stepResult{}, &errStep{msg: fmt.Sprintf("The step %s is not in a loop.", st.Step)}
	}
	return stepResult{}, &errStep{msg: fmt.Sprintf("Steps of the type %s are not done yet.", st.Type)}
}

// runAnswers returns the answers of the approvals of a run (its run steps
// all) that were approved, by <step>:<param>.
func runAnswers(all []wfRunStepDoc) map[string]bool {
	out := map[string]bool{}
	for _, s := range all {
		if s.Decision != store.DecisionApproved {
			continue
		}
		for name, yes := range s.Params {
			out[s.Step+":"+name] = yes
		}
	}
	return out
}

// loopStepOps are the writes of the run steps (of all) in the loop step
// loop of the run r, once the loop is done or skipped: done, or skipped
// where an approval said no or the loop is skipped (skip).
func loopStepOps(cfg *wfConfig, r wfRunDoc, loop string, all []wfRunStepDoc, answers map[string]bool, skip bool) []store.VersionedOp {
	parents := map[string]string{}
	for _, s := range all {
		parents[s.Step] = s.Parent
	}
	// skipped reports whether the step code, in loop, is skipped.
	var skipped func(code string, depth int) bool
	skipped = func(code string, depth int) bool {
		if code == loop {
			return skip
		}
		if def, ok := cfg.byCode[code]; ok && def.onlyIf != "" && !answers[def.onlyIf] {
			return true
		}
		return depth < maxLoopDepth && skipped(parents[code], depth+1)
	}
	inLoop := func(code string) bool {
		for range maxLoopDepth {
			code = parents[code]
			if code == loop {
				return true
			}
			if code == "" {
				return false
			}
		}
		return false
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	var ops []store.VersionedOp
	for _, s := range all {
		if s.Parent == "" || !inLoop(s.Step) || stepFinished(s.Status) || s.Status == store.RunCancelled {
			continue
		}
		set := bson.D{{Key: "status", Value: store.RunDone}, {Key: "doneAt", Value: now}}
		if skipped(s.Step, 0) {
			set = bson.D{{Key: "status", Value: store.RunStepSkipped}}
		}
		op := store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: s.ID, Version: s.Version, Set: set, Run: r.Code}
		if s.Message != "" {
			op.Unset = []string{"message"}
		}
		ops = append(ops, op)
	}
	return ops
}

// stepTargets returns the list list and the records of it a step of a run on
// the object obj of the list ol is about: the object itself, or the records
// of list related to it in exactly one way (they refer to it, or it names
// them). A loop (loop) goes through related records only: of the object's
// own list, its family (siblings), the object among them, so that a run
// puts back what an older run of its queue wrote over its object's own
// change. At most maxStepTargets; a loop with more fails.
func (en *Engine) stepTargets(ctx context.Context, ol *List, obj Row, list string, loop bool) (*List, []Row, error) {
	tl, ok := en.cat.Get(list)
	if !ok {
		return nil, nil, &errStep{msg: fmt.Sprintf("The list %s does not exist.", list)}
	}
	if tl.ID == ol.ID && !loop {
		return tl, []Row{obj}, nil
	}
	var filters []bson.D
	for _, r := range ol.References {
		switch {
		case r.List != tl.ID || r.Collection != tl.Collection:
		case r.Siblings:
			filters = append(filters, r.family(obj))
		default:
			filters = append(filters, r.match(obj[ol.Key], obj))
		}
	}
	for _, f := range ol.Fields {
		if f.RefersTo == tl.ID && (f.Type == TypeCode || f.Type == TypeCodes) {
			filters = append(filters, bson.D{{Key: tl.Key, Value: bson.D{{Key: "$in", Value: toBSONCodes(obj[f.Name])}}}})
		}
	}
	if len(filters) != 1 {
		return nil, nil, &errStep{msg: fmt.Sprintf("%s is not related to %s in exactly one way.", tl.Title, ol.Title)}
	}
	cur, err := en.s.DB().Collection(tl.Collection).Find(ctx, filters[0],
		options.Find().SetProjection(tl.projection()).SetSort(bson.D{{Key: "_id", Value: 1}}).SetLimit(maxStepTargets+1))
	if err != nil {
		return nil, nil, err
	}
	var docs []bson.D
	if err := cur.All(ctx, &docs); err != nil {
		return nil, nil, err
	}
	if len(docs) > maxStepTargets {
		if loop {
			return nil, nil, &errStep{msg: fmt.Sprintf("%s has more than %d records to go through.", tl.Title, maxStepTargets)}
		}
		docs = docs[:maxStepTargets]
	}
	rows := make([]Row, 0, len(docs))
	for _, d := range docs {
		rows = append(rows, tl.encode(d))
	}
	return tl, rows, nil
}

// applyAction sets the properties of the system action def on the record
// row of l, by the run r, with the values of from taken from scope: with
// the checks of a save (warnings count as confirmed); nothing if it has
// them already.
func (en *Engine) applyAction(ctx context.Context, l *List, row Row, def wfStep, r wfRunDoc, scope wfScope, call *wfCall) error {
	values, err := scope.values(def.set)
	if err != nil {
		return err
	}
	return en.applyValues(ctx, l, row, values, r, call)
}

// applyValues sets values (as a save sends them) on the record row of l, by
// the run r: with the checks of a save (warnings count as confirmed);
// nothing if it has them already.
func (en *Engine) applyValues(ctx context.Context, l *List, row Row, values map[string]json.RawMessage, r wfRunDoc, call *wfCall) error {
	oid, err := bson.ObjectIDFromHex(fmt.Sprint(row["id"]))
	if err != nil {
		return err
	}
	ch, err := l.Validate(values, false)
	if err != nil {
		return err
	}
	if err := en.checkReferences(ctx, l, ch.Set); err != nil {
		return err
	}
	l.applyShownIf(row, &ch, false)
	l.dropEmptyGroups(row, &ch)
	dropUnchanged(row, &ch)
	if len(ch.Set) == 0 && len(ch.Unset) == 0 {
		return nil
	}
	if err := en.checkLocks(ctx, l, oid, false); err != nil {
		return err
	}
	if l.guard != nil {
		if err := l.guard(ctx, en.s.DB(), oid, ch.Set, false); err != nil {
			return err
		}
	}
	var we *WarningError
	if err := en.verify(ctx, l, oid, row, ch, SaveRequest{}); err != nil && !errors.As(err, &we) {
		return err
	}
	if l.onSave != nil {
		ch = l.onSave(Changes{Set: slices.Clone(ch.Set), Unset: slices.Clone(ch.Unset)}, false)
	}
	version, _ := row["version"].(int64)
	return en.change(ctx, l, oid, row, version, ch, ActorWorkflow(r.Workflow), r.Code, call.deeper())
}

// dropUnchanged removes from ch what row has already: values it has, and
// fields to remove that it does not have.
func dropUnchanged(row Row, ch *Changes) {
	ch.Set = slices.DeleteFunc(ch.Set, func(e bson.E) bool {
		v, has := row[e.Key]
		return has && fmt.Sprint(v) == fmt.Sprint(EncodeValue(e.Value))
	})
	ch.Unset = slices.DeleteFunc(ch.Unset, func(k string) bool {
		_, has := row[k]
		return !has
	})
}

// truncate returns s cut to at most n characters.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
