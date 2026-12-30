package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The functions of a workflow run (docs/DATA_MODEL.md, workflows): Cancel
// workflow, and Restart workflow, which cancels the run and starts the
// workflow again for the same object. Only an active run can be cancelled.
// Each step of the run that is in progress or done says whether that is
// allowed (base.workflowstep cancel): allowed, after its warning is
// confirmed, or not at all. The dialog (Action.Dialog) shows the warnings,
// or the steps that forbid it; the action checks them again.

var (
	cancelRunAction = Action{Name: "cancel", Title: "Cancel workflow", Icon: "cancel", Dialog: "workflowCancel",
		Right: auth.Write, prepare: prepareCancel, run: cancelRun}
	restartRunAction = Action{Name: "restart", Title: "Restart workflow", Icon: "restart_alt", Dialog: "workflowCancel",
		Right: auth.Write, prepare: prepareCancel, run: restartRun}
)

// Reasons the functions of a run are refused for (ValidationError).
const (
	// ReasonNotActive: the run is done or cancelled (at status).
	ReasonNotActive = "notActive"
	// ReasonJobRun: the run was started by time; a Child is doing it (at status).
	ReasonJobRun = "jobRun"
	// ReasonCancelForbidden: a step in progress or done forbids it (at steps).
	ReasonCancelForbidden = "cancelForbidden"
	// ReasonObjectGone: a restart needs the object (at record).
	ReasonObjectGone = "objectGone"
)

// CancelStep is a step of the run that is in progress or done and asks for
// a warning to be confirmed, or forbids cancelling.
type CancelStep struct {
	Step    string `json:"step"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Warning string `json:"warning,omitempty"`
}

// CancelData is what the dialog of the functions shows.
type CancelData struct {
	Run       string       `json:"run"`
	Forbidden []CancelStep `json:"forbidden"`
	Warnings  []CancelStep `json:"warnings"`
}

// cancelParams are the parameters of the functions: the warnings confirmed.
type cancelParams struct {
	Confirmed bool `json:"confirmed"`
}

// refuseRun returns why the functions of a run are refused for r; "" if they are not.
func refuseRun(r wfRunDoc) string {
	switch {
	case r.Status != store.RunActive:
		return ReasonNotActive
	case r.Event == store.EventCycle:
		return ReasonJobRun
	}
	return ""
}

// cancelCheck returns the run id, if active, its steps by sequence, and what
// its steps in progress or done say about cancelling it.
func (en *Engine) cancelCheck(ctx context.Context, id bson.ObjectID) (wfRunDoc, []wfRunStepDoc, CancelData, error) {
	db := en.s.DB()
	var r wfRunDoc
	if err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&r); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			err = store.ErrNotFound
		}
		return r, nil, CancelData{}, err
	}
	if reason := refuseRun(r); reason != "" {
		return r, nil, CancelData{}, &ValidationError{Fields: map[string]string{"status": reason}}
	}
	var steps []wfRunStepDoc
	cur, err := db.Collection(store.CollWorkflowRunStep).Find(ctx, bson.D{{Key: "run", Value: r.Code}},
		options.Find().SetSort(bson.D{{Key: "seq", Value: 1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return r, nil, CancelData{}, fmt.Errorf("run %s: %w", r.Code, err)
	}
	if err := cur.All(ctx, &steps); err != nil {
		return r, nil, CancelData{}, fmt.Errorf("run %s: %w", r.Code, err)
	}
	data := CancelData{Run: r.Code, Forbidden: []CancelStep{}, Warnings: []CancelStep{}}
	var started []string
	for _, s := range steps {
		if s.Status == store.RunStepWIP || s.Status == store.RunDone {
			started = append(started, s.Step)
		}
	}
	if len(started) == 0 {
		return r, steps, data, nil
	}
	var defs []stepCancelDoc
	cur, err = db.Collection(store.CollWorkflowStep).Find(ctx, bson.D{{Key: "code", Value: bson.D{{Key: "$in", Value: started}}}},
		options.Find().SetProjection(bson.D{{Key: "code", Value: 1}, {Key: "cancel", Value: 1}, {Key: "cancelWarning", Value: 1}}))
	if err != nil {
		return r, nil, CancelData{}, fmt.Errorf("run %s: steps: %w", r.Code, err)
	}
	if err := cur.All(ctx, &defs); err != nil {
		return r, nil, CancelData{}, fmt.Errorf("run %s: steps: %w", r.Code, err)
	}
	byCode := map[string]stepCancelDoc{}
	for _, d := range defs {
		byCode[d.Code] = d
	}
	for _, s := range steps {
		if s.Status != store.RunStepWIP && s.Status != store.RunDone {
			continue
		}
		// A step that is gone allows it.
		def := byCode[s.Step]
		cs := CancelStep{Step: s.Step, Title: s.Title, Status: s.Status}
		switch def.Cancel {
		case store.CancelForbidden:
			data.Forbidden = append(data.Forbidden, cs)
		case store.CancelWarning:
			cs.Warning = def.Warning
			data.Warnings = append(data.Warnings, cs)
		}
	}
	return r, steps, data, nil
}

// stepCancelDoc is what a step (base.workflowstep) says about cancelling.
type stepCancelDoc struct {
	Code    string `bson:"code"`
	Cancel  string `bson:"cancel"`
	Warning string `bson:"cancelWarning"`
}

// prepareCancel gives the dialog of the functions its data (CancelData).
func prepareCancel(ctx context.Context, en *Engine, row Row) (any, error) {
	id, err := bson.ObjectIDFromHex(fmt.Sprint(row["id"]))
	if err != nil {
		return nil, store.ErrNotFound
	}
	_, _, data, err := en.cancelCheck(ctx, id)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// allowCancel checks the run id at version before it is cancelled: none of
// its steps forbids it, and the warnings are confirmed (params).
func (en *Engine) allowCancel(ctx context.Context, id bson.ObjectID, version int64, params json.RawMessage) (wfRunDoc, []wfRunStepDoc, error) {
	r, steps, data, err := en.cancelCheck(ctx, id)
	if err != nil {
		return r, nil, err
	}
	if r.Version != version {
		return r, nil, store.ErrVersionConflict
	}
	var p cancelParams
	if len(params) > 0 && json.Unmarshal(params, &p) != nil {
		return r, nil, &ValidationError{Fields: map[string]string{"confirmed": ReasonInvalid}}
	}
	switch {
	case len(data.Forbidden) > 0:
		return r, nil, &ValidationError{Fields: map[string]string{"steps": ReasonCancelForbidden}}
	case len(data.Warnings) > 0 && !p.Confirmed:
		return r, nil, &ValidationError{Fields: map[string]string{"confirmed": ReasonRequired}}
	}
	return r, steps, nil
}

// cancelOps are the writes that cancel the run r: it, and its steps that
// are not done.
func cancelOps(r wfRunDoc, steps []wfRunStepDoc, now time.Time) []store.VersionedOp {
	ops := []store.VersionedOp{{Coll: store.CollWorkflowRun, ID: r.ID, Version: r.Version,
		Set: bson.D{{Key: "status", Value: store.RunCancelled}, {Key: "cancelledAt", Value: now}}}}
	for _, s := range steps {
		if s.Status == store.RunDone || s.Status == store.RunCancelled {
			continue
		}
		op := store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: s.ID, Version: s.Version,
			Set: bson.D{{Key: "status", Value: store.RunCancelled}, {Key: "cancelledAt", Value: now}}}
		if s.Message != "" {
			op.Unset = []string{"message"}
		}
		ops = append(ops, op)
	}
	return ops
}

// cancelRun is Cancel workflow: the run id and its steps that are not done
// become cancelled, and the run is taken out of its object's workflowRuns
// (if the object is still there), in one transaction.
func cancelRun(ctx context.Context, en *Engine, id bson.ObjectID, version int64, params json.RawMessage, actor string) (string, error) {
	r, steps, err := en.allowCancel(ctx, id, version, params)
	if err != nil {
		return "", err
	}
	ops := cancelOps(r, steps, time.Now().UTC().Truncate(time.Millisecond))
	ol, obj, err := en.runObject(ctx, r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if obj != nil && slices.Contains(rowCodes(obj[store.WorkflowRunsField]), r.Code) {
		ops = append(ops, objectRunsOp(ol, r, obj, withoutRun(obj[store.WorkflowRunsField], r.Code)))
	}
	if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
		return "", fmt.Errorf("cancel run %s: %w", r.Code, err)
	}
	en.advanceQueue(allCompanies(ctx), r.Queue, newCall())
	return "", nil
}

// runObject returns the object of the run r, whatever companies ctx may
// see, with its list; store.ErrNotFound if it or its list is gone.
func (en *Engine) runObject(ctx context.Context, r wfRunDoc) (*List, Row, error) {
	ol, ok := en.cat.lists[r.List]
	if !ok {
		return nil, nil, store.ErrNotFound
	}
	obj, err := en.row(allCompanies(ctx), ol, r.Record.Hex())
	if err != nil {
		return nil, nil, err
	}
	return ol, obj, nil
}

// objectRunsOp is the write that gives the object obj of the run r (of
// list ol) the runs codes, named in its history as made through r.
func objectRunsOp(ol *List, r wfRunDoc, obj Row, codes bson.A) store.VersionedOp {
	version, _ := obj["version"].(int64)
	return store.VersionedOp{Coll: ol.Collection, ID: r.Record, Version: version, Run: r.Code,
		Set: bson.D{{Key: store.WorkflowRunsField, Value: codes}}}
}

// withoutRun returns the value of workflowRuns of a record that had runs,
// without the run code.
func withoutRun(had any, code string) bson.A {
	out := bson.A{}
	for _, c := range rowCodes(had) {
		if c != code {
			out = append(out, c)
		}
	}
	return out
}

// restartRun is Restart workflow: the run id is cancelled and the workflow
// starts again for its object, with the steps it has now, in one
// transaction; the new run names the old one (restartOf), and the object
// has it in its workflowRuns instead of the old one. Steps that hold
// already are done at once.
func restartRun(ctx context.Context, en *Engine, id bson.ObjectID, version int64, params json.RawMessage, actor string) (string, error) {
	r, steps, err := en.allowCancel(ctx, id, version, params)
	if err != nil {
		return "", err
	}
	ol, obj, err := en.runObject(ctx, r)
	if errors.Is(err, store.ErrNotFound) {
		return "", &ValidationError{Fields: map[string]string{"record": ReasonObjectGone}}
	}
	if err != nil {
		return "", err
	}
	ctx = allCompanies(ctx)
	cfg, err := en.workflowConfig(ctx)
	if err != nil {
		return "", err
	}
	code, err := en.s.NextNumber(ctx, store.WorkflowRunRange, actor)
	if err != nil {
		return "", fmt.Errorf("restart run %s: %w", r.Code, err)
	}
	ops := cancelOps(r, steps, time.Now().UTC().Truncate(time.Millisecond))
	// The new run does what the old one was to do, in its place in the queue.
	var more bson.D
	if len(r.Changes) > 0 {
		changes := bson.A{}
		for _, c := range r.Changes {
			d := bson.D{{Key: "field", Value: c.Field}}
			if c.Before != nil {
				d = append(d, bson.E{Key: "before", Value: c.Before})
			}
			if c.After != nil {
				d = append(d, bson.E{Key: "after", Value: c.After})
			}
			changes = append(changes, d)
		}
		more = append(more, bson.E{Key: "changes", Value: changes})
	}
	if r.Queue != "" {
		more = append(more, bson.E{Key: "queue", Value: r.Queue}, bson.E{Key: "queuedAt", Value: r.QueuedAt})
	}
	ops = append(ops, runOps(code, r.Workflow, r.Trigger, r.Event, ol, r.Record, obj, cfg.steps[r.Workflow], r.Code, more)...)
	ops = append(ops, objectRunsOp(ol, r, obj, withRuns(withoutRun(obj[store.WorkflowRunsField], r.Code), []string{code})))
	if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
		return "", fmt.Errorf("restart run %s: %w", r.Code, err)
	}
	call := newCall()
	if after, err := en.row(ctx, ol, r.Record.Hex()); err == nil {
		en.afterWrite(ctx, ol, r.Record, after, call)
	}
	en.advanceQueue(ctx, r.Queue, call)
	return "", nil
}
