package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Approvals and retries of workflow runs (docs/DATA_MODEL.md, workflows).
//
// An approval step is a task of My tasks: its function Approve shows what
// the run will do (the fields the change changed, before and after, and how
// many records each loop of the run's object goes through) and the yes/no
// questions of the step. Approving completes the step with the answers
// (onlyIf of the later steps) and advances the run; rejecting cancels the
// run. Whoever has the task in My tasks may decide: the step's roles
// (assignTo), or all roles.
//
// Retry workflow advances a run again, e.g. once the record a loop stopped
// at was fixed.

var (
	approveTaskAction = Action{Name: "approve", Title: "Approve", Icon: "approval", Dialog: "workflowApproval",
		Right: auth.Read, prepare: prepareApproval, run: approveTask, leaves: true}
	retryRunAction = Action{Name: "retry", Title: "Retry workflow", Icon: "replay", Right: auth.Write, run: retryRun}
)

// ReasonNotApproval: the task is not an approval (at type).
const ReasonNotApproval = "notApproval"

// ApprovalChange is a field the change that started the run changed.
type ApprovalChange struct {
	// Field is the field of the object's list, to show the values with.
	Field  MetaField `json:"field"`
	Before any       `json:"before"`
	After  any       `json:"after"`
}

// ApprovalLoop is a loop of the run through records related to its object,
// with how many records it goes through as of now.
type ApprovalLoop struct {
	Step  string `json:"step"`
	Title string `json:"title"`
	List  string `json:"list"`
	Count int    `json:"count"`
}

// ApprovalData is what the dialog of Approve shows.
type ApprovalData struct {
	Run   string `json:"run"`
	Step  string `json:"step"`
	Title string `json:"title"`
	// List and Key are the run's object.
	List    string           `json:"list"`
	Key     string           `json:"key"`
	Changes []ApprovalChange `json:"changes"`
	Loops   []ApprovalLoop   `json:"loops"`
	Params  []wfParam        `json:"params"`
}

// approvalParams are the parameters of Approve: approved or rejected, and
// the answers by the names of the questions (missing: no).
type approvalParams struct {
	Decision string          `json:"decision"`
	Params   map[string]bool `json:"params"`
}

// approvalTask returns the open approval run step id with its run and the
// run's steps.
func (en *Engine) approvalTask(ctx context.Context, id bson.ObjectID) (wfRunStepDoc, wfRunDoc, []wfRunStepDoc, error) {
	db := en.s.DB()
	var st wfRunStepDoc
	var run struct {
		Run string `bson:"run"`
	}
	raw := db.Collection(store.CollWorkflowRunStep).FindOne(ctx, bson.D{{Key: "_id", Value: id}})
	if err := raw.Decode(&st); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			err = store.ErrNotFound
		}
		return st, wfRunDoc{}, nil, err
	}
	if err := raw.Decode(&run); err != nil {
		return st, wfRunDoc{}, nil, err
	}
	if st.Type != store.StepApproval {
		return st, wfRunDoc{}, nil, &ValidationError{Fields: map[string]string{"type": ReasonNotApproval}}
	}
	if st.Status != store.RunActive && st.Status != store.RunStepWIP {
		return st, wfRunDoc{}, nil, &ValidationError{Fields: map[string]string{"status": ReasonNotActive}}
	}
	var r wfRunDoc
	if err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "code", Value: run.Run}}).Decode(&r); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			err = store.ErrNotFound
		}
		return st, r, nil, err
	}
	if r.Status != store.RunActive {
		return st, r, nil, &ValidationError{Fields: map[string]string{"status": ReasonNotActive}}
	}
	var steps []wfRunStepDoc
	cur, err := db.Collection(store.CollWorkflowRunStep).Find(ctx, bson.D{{Key: "run", Value: r.Code}},
		options.Find().SetSort(bson.D{{Key: "seq", Value: 1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return st, r, nil, fmt.Errorf("run %s: %w", r.Code, err)
	}
	if err := cur.All(ctx, &steps); err != nil {
		return st, r, nil, fmt.Errorf("run %s: %w", r.Code, err)
	}
	return st, r, steps, nil
}

// prepareApproval gives the dialog of Approve its data (ApprovalData) for
// the task row.
func prepareApproval(ctx context.Context, en *Engine, row Row) (any, error) {
	id, err := bson.ObjectIDFromHex(fmt.Sprint(row["id"]))
	if err != nil {
		return nil, store.ErrNotFound
	}
	ctx = allCompanies(ctx)
	st, r, _, err := en.approvalTask(ctx, id)
	if err != nil {
		return nil, err
	}
	cfg, err := en.workflowConfig(ctx)
	if err != nil {
		return nil, err
	}
	data := ApprovalData{Run: r.Code, Step: st.Step, Title: st.Title, List: r.List, Changes: []ApprovalChange{}, Loops: []ApprovalLoop{},
		Params: []wfParam{}}
	if def, ok := cfg.byCode[st.Step]; ok {
		data.Params = append(data.Params, def.params...)
	}
	ol, obj, err := en.runObject(ctx, r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if obj != nil {
		data.Key = fmt.Sprint(obj[ol.Key])
	}
	for _, c := range r.Changes {
		// What changed: the other fields of its group go along unchanged.
		if fmt.Sprint(EncodeValue(c.Before)) == fmt.Sprint(EncodeValue(c.After)) {
			continue
		}
		ac := ApprovalChange{Field: MetaField{Field: Field{Name: c.Field, Title: c.Field}}, Before: EncodeValue(c.Before), After: EncodeValue(c.After)}
		if ol != nil {
			if f, ok := ol.Field(c.Field); ok {
				ac.Field = metaField(*f)
			}
		}
		data.Changes = append(data.Changes, ac)
	}
	if obj == nil {
		return data, nil
	}
	for _, s := range cfg.steps[r.Workflow] {
		if s.typ != store.StepLoop || s.of != store.ScopeObject || s.seq <= st.Seq {
			continue
		}
		tl, targets, err := en.stepTargets(ctx, ol, obj, s.list, true)
		if err != nil {
			continue // the run step says why, when it gets there
		}
		// The family: the other items, not the object itself.
		n := len(targets)
		if tl.ID == ol.ID && slices.ContainsFunc(targets, func(t Row) bool { return t["id"] == obj["id"] }) {
			n--
		}
		data.Loops = append(data.Loops, ApprovalLoop{Step: s.code, Title: s.title, List: tl.ID, Count: n})
	}
	return data, nil
}

// approveTask is Approve of the task id (an approval run step) at version:
// approved, it is done with the answers of params and the run goes on;
// rejected, the run is cancelled, as Cancel workflow does, whatever its
// steps say about cancelling (the approval is a step of its own).
func approveTask(ctx context.Context, en *Engine, id bson.ObjectID, version int64, raw json.RawMessage, actor string) (string, error) {
	ctx = allCompanies(ctx)
	st, r, steps, err := en.approvalTask(ctx, id)
	if err != nil {
		return "", err
	}
	if st.Version != version {
		return "", store.ErrVersionConflict
	}
	var p approvalParams
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return "", &ValidationError{Fields: map[string]string{"decision": ReasonRequired}}
	}
	if p.Decision != store.DecisionApproved && p.Decision != store.DecisionRejected {
		return "", &ValidationError{Fields: map[string]string{"decision": ReasonInvalid}}
	}
	cfg, err := en.workflowConfig(ctx)
	if err != nil {
		return "", err
	}
	def := cfg.byCode[st.Step]
	answers := bson.D{}
	for name := range p.Params {
		if !slices.ContainsFunc(def.params, func(q wfParam) bool { return q.Name == name }) {
			return "", &ValidationError{Fields: map[string]string{"params." + name: ReasonUnknown}}
		}
	}
	for _, q := range def.params {
		answers = append(answers, bson.E{Key: q.Name, Value: p.Params[q.Name]})
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	set := bson.D{{Key: "decision", Value: p.Decision}, {Key: "decidedBy", Value: truncate(actor, 200)}, {Key: "decidedAt", Value: now},
		{Key: "params", Value: answers}}
	if p.Decision == store.DecisionApproved {
		op := store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: st.ID, Version: st.Version, Set: set, Run: r.Code}
		if err := en.s.WriteVersioned(ctx, []store.VersionedOp{op}, actor); err != nil {
			return "", fmt.Errorf("approve run %s: %w", r.Code, err)
		}
		// The decision is made: what fails after it is the run's to say.
		if err := en.advance(ctx, r, newCall()); err != nil {
			slog.WarnContext(ctx, "workflow: advance run", "run", r.Code, "workflow", r.Workflow, "err", err)
		}
		return "", nil
	}
	// Rejected: the approval is cancelled with its decision, in the one
	// write of the step.
	rest := slices.DeleteFunc(slices.Clone(steps), func(s wfRunStepDoc) bool { return s.ID == st.ID })
	ops := cancelOps(r, rest, now)
	set = append(set, bson.E{Key: "status", Value: store.RunCancelled}, bson.E{Key: "cancelledAt", Value: now})
	op := store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: st.ID, Version: st.Version, Set: set, Run: r.Code}
	if st.Message != "" {
		op.Unset = []string{"message"}
	}
	ops = append(ops, op)
	ol, obj, err := en.runObject(ctx, r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if obj != nil && slices.Contains(rowCodes(obj[store.WorkflowRunsField]), r.Code) {
		ops = append(ops, objectRunsOp(ol, r, obj, withoutRun(obj[store.WorkflowRunsField], r.Code)))
	}
	if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
		return "", fmt.Errorf("reject run %s: %w", r.Code, err)
	}
	en.advanceQueue(ctx, r.Queue, newCall())
	return "", nil
}

// retryRun is Retry workflow: the run id, if active and at version, is
// advanced again.
func retryRun(ctx context.Context, en *Engine, id bson.ObjectID, version int64, _ json.RawMessage, _ string) (string, error) {
	ctx = allCompanies(ctx)
	var r wfRunDoc
	if err := en.s.DB().Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&r); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			err = store.ErrNotFound
		}
		return "", err
	}
	if reason := refuseRun(r); reason != "" {
		return "", &ValidationError{Fields: map[string]string{"status": reason}}
	}
	if r.Version != version {
		return "", store.ErrVersionConflict
	}
	if err := en.advance(ctx, r, newCall()); err != nil {
		return "", err
	}
	return "", nil
}
