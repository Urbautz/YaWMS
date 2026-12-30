package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The runs of cyclic triggers (workflow.run with event cycle, without an
// object) and their steps. Dad starts a run before it starts the Child that
// does it (StartJobRun); the Child records each step (JobStepDone,
// FailJobRun); Dad closes what a Child left open (FailJobRun, FailOpenJobRuns).
// So every start is on record, however it ended.

// maxRunText is the most characters of a message or result of a run or run step.
const maxRunText = 1000

// JobRunStep is a step of the run of a cyclic trigger.
type JobRunStep struct {
	ID      bson.ObjectID `bson:"_id"`
	Step    string        `bson:"step"`
	Type    string        `bson:"type"`
	Job     string        `bson:"job"`
	Status  string        `bson:"status"`
	Version int64         `bson:"version"`
}

type jobRun struct {
	ID      bson.ObjectID `bson:"_id"`
	Status  string        `bson:"status"`
	Version int64         `bson:"version"`
}

// StartJobRun creates the run of the cyclic trigger, with the active steps
// of its workflow, the first one active, and returns the run's code.
// ErrNotFound if there is no such trigger.
func StartJobRun(ctx context.Context, s *Store, trigger string) (string, error) {
	var t CycleTrigger
	err := s.db.Collection(CollWorkflowTrigger).FindOne(ctx, bson.D{e("code", trigger), e("event", EventCycle)}).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("trigger %s: %w", trigger, err)
	}
	steps, err := JobSteps(ctx, s.db, trigger)
	if err != nil {
		return "", err
	}
	code, err := s.NextNumber(ctx, WorkflowRunRange, ActorDad)
	if err != nil {
		return "", err
	}
	ops := []VersionedOp{{Coll: CollWorkflowRun, Insert: bson.D{
		e("code", code), e("workflow", t.Workflow), e("trigger", trigger), e("event", EventCycle), e("status", RunActive)}}}
	for i, st := range steps {
		d := bson.D{e("run", code), e("workflow", t.Workflow), e("step", st.Code), e("seq", st.Seq), e("title", st.Title), e("type", st.Type)}
		if st.Job != "" {
			d = append(d, e("job", st.Job))
		}
		if i == 0 {
			d = append(d, e("status", RunActive), e("activatedAt", nowMillis()))
		} else {
			d = append(d, e("status", RunStepWaiting))
		}
		ops = append(ops, VersionedOp{Coll: CollWorkflowRunStep, Insert: d})
	}
	if err := s.WriteVersioned(ctx, ops, ActorDad); err != nil {
		return "", fmt.Errorf("start a run of %s: %w", trigger, err)
	}
	return code, nil
}

// JobRunSteps returns the steps of the run code, by sequence.
func JobRunSteps(ctx context.Context, db *mongo.Database, code string) ([]JobRunStep, error) {
	var steps []JobRunStep
	err := findAll(ctx, db, CollWorkflowRunStep, bson.D{e("run", code)}, options.Find().SetSort(bson.D{e("seq", 1), e("_id", 1)}), &steps)
	return steps, err
}

func openJobRun(ctx context.Context, s *Store, code string) (jobRun, []JobRunStep, error) {
	var r jobRun
	err := s.db.Collection(CollWorkflowRun).FindOne(ctx, bson.D{e("code", code), e("event", EventCycle)}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return r, nil, fmt.Errorf("run %s: %w", code, ErrNotFound)
	}
	if err != nil {
		return r, nil, fmt.Errorf("run %s: %w", code, err)
	}
	steps, err := JobRunSteps(ctx, s.db, code)
	return r, steps, err
}

// JobStepDone records that the active step of the run code is done, with
// what it did, and makes the next one active; without a next one, the run is
// done. It fails if the run is not active.
func JobStepDone(ctx context.Context, s *Store, code, result string) error {
	r, steps, err := openJobRun(ctx, s, code)
	if err != nil {
		return err
	}
	if r.Status != RunActive {
		return fmt.Errorf("run %s is %s", code, r.Status)
	}
	now := nowMillis()
	var ops []VersionedOp
	next := false
	for _, st := range steps {
		var set bson.D
		switch {
		case st.Status == RunActive:
			set = withText(bson.D{e("status", RunDone), e("doneAt", now)}, "result", result)
		case st.Status == RunStepWaiting && !next:
			next = true
			set = bson.D{e("status", RunActive), e("activatedAt", now)}
		default:
			continue
		}
		ops = append(ops, VersionedOp{Coll: CollWorkflowRunStep, ID: st.ID, Version: st.Version, Set: set, Run: code})
	}
	if !next {
		ops = append(ops, VersionedOp{Coll: CollWorkflowRun, ID: r.ID, Version: r.Version, Run: code,
			Set: bson.D{e("status", RunDone), e("doneAt", now)}})
	}
	if err := s.WriteVersioned(ctx, ops, ActorDad); err != nil {
		return fmt.Errorf("run %s: %w", code, err)
	}
	return nil
}

// FailJobRun ends the run code as failed for reason: its active step failed,
// having done result, and those after it are cancelled. A run that has ended
// already stays as it is.
func FailJobRun(ctx context.Context, s *Store, code, result, reason string) error {
	r, steps, err := openJobRun(ctx, s, code)
	if err != nil || r.Status != RunActive {
		return err
	}
	now := nowMillis()
	failed := withText(bson.D{e("status", RunFailed), e("failedAt", now)}, "message", reason)
	ops := []VersionedOp{{Coll: CollWorkflowRun, ID: r.ID, Version: r.Version, Set: failed, Run: code}}
	for _, st := range steps {
		var set bson.D
		switch st.Status {
		case RunActive:
			set = withText(append(bson.D{}, failed...), "result", result)
		case RunStepWaiting:
			set = bson.D{e("status", RunCancelled), e("cancelledAt", now)}
		default:
			continue
		}
		ops = append(ops, VersionedOp{Coll: CollWorkflowRunStep, ID: st.ID, Version: st.Version, Set: set, Run: code})
	}
	if err := s.WriteVersioned(ctx, ops, ActorDad); err != nil {
		return fmt.Errorf("run %s: %w", code, err)
	}
	return nil
}

// FailOpenJobRuns ends all active runs of cyclic triggers as failed: those
// that a Dad which died left behind. Only for a Dad that has started none yet.
func FailOpenJobRuns(ctx context.Context, s *Store, reason string) (int, error) {
	var runs []struct {
		Code string `bson:"code"`
	}
	if err := findAll(ctx, s.db, CollWorkflowRun, bson.D{e("event", EventCycle), e("status", RunActive)},
		options.Find().SetProjection(bson.D{e("code", 1)}), &runs); err != nil {
		return 0, err
	}
	for i, r := range runs {
		if err := FailJobRun(ctx, s, r.Code, "", reason); err != nil {
			return i, err
		}
	}
	return len(runs), nil
}

// withText adds field with text, at most maxRunText characters, if there is any.
func withText(set bson.D, field, text string) bson.D {
	if text == "" {
		return set
	}
	if r := []rune(text); len(r) > maxRunText {
		text = string(r[:maxRunText-1]) + "…"
	}
	return append(set, e(field, text))
}

// closeTime bounds the writes that end a run, which are made even if the
// context of the run has ended.
const closeTime = 4 * time.Second

// Closing returns a context for the writes that end a run: it does not end
// with ctx.
func Closing(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), closeTime)
}
