package list

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The system jobs of the runs with an object (docs/DATA_MODEL.md,
// Workflows): Dad takes the active job step of such a run (wip,
// store.ClaimObjectJob) and has a job Child do it (package jobs), which then
// says here that it is done, and the run goes on, or that it has to be done
// again.

// ErrNoJob: the run has no job step that a job Child does (wip).
var ErrNoJob = errors.New("the run has no job in progress")

// jobStep returns the active run with an object code and its job step in
// progress.
func (en *Engine) jobStep(ctx context.Context, code string) (wfRunDoc, wfRunStepDoc, error) {
	var r wfRunDoc
	var st wfRunStepDoc
	db := en.s.DB()
	err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "code", Value: code}, {Key: "status", Value: store.RunActive},
		{Key: "event", Value: bson.D{{Key: "$ne", Value: store.EventCycle}}}}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return r, st, fmt.Errorf("run %s: %w", code, ErrNoJob)
	}
	if err != nil {
		return r, st, fmt.Errorf("run %s: %w", code, err)
	}
	err = db.Collection(store.CollWorkflowRunStep).FindOne(ctx, bson.D{{Key: "run", Value: code}, {Key: "type", Value: store.StepJob},
		{Key: "status", Value: store.RunStepWIP}}).Decode(&st)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return r, st, fmt.Errorf("run %s: %w", code, ErrNoJob)
	}
	if err != nil {
		return r, st, fmt.Errorf("run %s: %w", code, err)
	}
	return r, st, nil
}

// JobStepDone records that the job step in progress of the run code is
// done, having done result, and advances the run: its next step, or its end.
func (en *Engine) JobStepDone(ctx context.Context, code, result string) error {
	r, st, err := en.jobStep(ctx, code)
	if err != nil {
		return err
	}
	set := bson.D{{Key: "status", Value: store.RunDone}, {Key: "doneAt", Value: time.Now().UTC().Truncate(time.Millisecond)}}
	if result != "" {
		set = append(set, bson.E{Key: "result", Value: truncate(result, 1000)})
	}
	op := store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: st.ID, Version: st.Version, Set: set, Run: r.Code}
	if st.Message != "" {
		op.Unset = []string{"message"}
	}
	if err := en.s.WriteVersioned(ctx, []store.VersionedOp{op}, ActorWorkflow(r.Workflow)); err != nil {
		return fmt.Errorf("run %s: %w", code, err)
	}
	return en.advance(allRecords(ctx), r, newCall())
}

// JobStepFailed puts the job step in progress of the run code back to
// active, with the message why it failed. Dad does not take it up again
// until the message is gone: Retry workflow, or the next change of the
// object, checks the step again (checkStep), which clears it.
func (en *Engine) JobStepFailed(ctx context.Context, code, msg string) error {
	r, st, err := en.jobStep(ctx, code)
	if err != nil {
		return err
	}
	set := bson.D{{Key: "status", Value: store.RunActive}, {Key: "message", Value: truncate(msg, 1000)}}
	op := store.VersionedOp{Coll: store.CollWorkflowRunStep, ID: st.ID, Version: st.Version, Set: set, Run: r.Code}
	if err := en.s.WriteVersioned(ctx, []store.VersionedOp{op}, ActorWorkflow(r.Workflow)); err != nil {
		return fmt.Errorf("run %s: %w", code, err)
	}
	return nil
}
