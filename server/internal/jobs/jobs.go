// Package jobs has the system jobs that a workflow can run
// (base.workflowstep of type job): it runs the workflow of a cyclic trigger,
// and the job step of a run with an object. A job Child calls it
// (docs/PROCESS_MODEL.md §5); Dad decides when.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/location"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// job does its work and says in a few words what it did, also if it failed
// on the way.
type job func(ctx context.Context, db *mongo.Database) (string, error)

// registry has the jobs by the values of base.workflowstep job.
var registry = map[string]job{
	store.JobCleanupLogs: cleanupLogs,
}

// Object is the object of a run (workflow.run list and record), and its
// workflow.
type Object struct {
	List     string
	Record   bson.ObjectID
	Workflow string
}

// objectJob is a job that works on the object of its run.
type objectJob func(ctx context.Context, s *store.Store, obj Object) (string, error)

// objectJobs are the jobs that need the object of their run; a run with an
// object can do the others too.
var objectJobs = map[string]objectJob{
	store.JobUpsertLocations: upsertLocations,
}

// Steps records how far a run with an object is (package list, Engine).
type Steps interface {
	// JobStepDone: the job step in progress is done, the run goes on.
	JobStepDone(ctx context.Context, run, result string) error
	// JobStepFailed: the job step in progress failed for msg, and is active again.
	JobStepFailed(ctx context.Context, run, msg string) error
}

// Run does the run (workflow.run): of a cyclic trigger its steps, one after
// the other, up to the first that fails, recording each in the run; of a run
// with an object the job step in progress (wip, store.ClaimObjectJob), which
// steps records. It returns what the steps did, a line each.
func Run(ctx context.Context, s *store.Store, log *slog.Logger, run string, steps Steps) (string, error) {
	var r struct {
		Workflow string        `bson:"workflow"`
		Event    string        `bson:"event"`
		List     string        `bson:"list"`
		Record   bson.ObjectID `bson:"record"`
	}
	if err := s.DB().Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{{Key: "code", Value: run}}).Decode(&r); err != nil {
		return "", fmt.Errorf("run %s: %w", run, err)
	}
	if r.Event != store.EventCycle {
		return runObjectJob(ctx, s, log, run, Object{List: r.List, Record: r.Record, Workflow: r.Workflow}, steps)
	}
	return runCycle(ctx, s, log, run)
}

// runObjectJob does the job step in progress of the run with the object obj.
func runObjectJob(ctx context.Context, s *store.Store, log *slog.Logger, run string, obj Object, steps Steps) (string, error) {
	var st store.JobRunStep
	err := s.DB().Collection(store.CollWorkflowRunStep).FindOne(ctx, bson.D{{Key: "run", Value: run}, {Key: "type", Value: store.StepJob},
		{Key: "status", Value: store.RunStepWIP}}).Decode(&st)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", fmt.Errorf("run %s has no job in progress", run)
	}
	if err != nil {
		return "", fmt.Errorf("run %s: %w", run, err)
	}
	do := objectJobs[st.Job]
	if j := registry[st.Job]; do == nil && j != nil {
		do = func(ctx context.Context, s *store.Store, _ Object) (string, error) { return j(ctx, s.DB()) }
	}
	fail := func(result string, err error) (string, error) {
		cctx, cancel := store.Closing(ctx)
		defer cancel()
		if rerr := steps.JobStepFailed(cctx, run, err.Error()); rerr != nil {
			log.WarnContext(ctx, "cannot record a failed job step", "run", run, "step", st.Step, "err", rerr)
		}
		return result, fmt.Errorf("step %s: %w", st.Step, err)
	}
	if do == nil {
		return fail("", fmt.Errorf("%q is not a system job of this version", st.Job))
	}
	start := time.Now()
	log.DebugContext(ctx, "job step", "run", run, "step", st.Step, "job", st.Job, "list", obj.List, "record", obj.Record.Hex())
	result, err := do(ctx, s, obj)
	if err != nil {
		return fail(result, err)
	}
	if err := steps.JobStepDone(ctx, run, result); err != nil {
		return result, fmt.Errorf("step %s: cannot record that it is done: %w", st.Step, err)
	}
	log.InfoContext(ctx, "job step done", "run", run, "step", st.Step, "job", st.Job, "result", result, "took", time.Since(start).Round(time.Millisecond))
	return st.Step + ": " + result, nil
}

// runCycle does the steps of the run of a cyclic trigger (store.StartJobRun).
func runCycle(ctx context.Context, s *store.Store, log *slog.Logger, run string) (string, error) {
	steps, err := store.JobRunSteps(ctx, s.DB(), run)
	if err != nil {
		return "", err
	}
	return runSteps(ctx, s.DB(), log, registry, steps, dbRecorder{s, run})
}

// recorder keeps how far a run is.
type recorder interface {
	// done: the active step is done; the next one starts, or the run is done.
	done(ctx context.Context, result string) error
	// failed: the active step failed, and with it the run.
	failed(ctx context.Context, result, reason string) error
}

type dbRecorder struct {
	s   *store.Store
	run string
}

func (r dbRecorder) done(ctx context.Context, result string) error {
	return store.JobStepDone(ctx, r.s, r.run, result)
}

func (r dbRecorder) failed(ctx context.Context, result, reason string) error {
	ctx, cancel := store.Closing(ctx)
	defer cancel()
	return store.FailJobRun(ctx, r.s, r.run, result, reason)
}

func runSteps(ctx context.Context, db *mongo.Database, log *slog.Logger, jobs map[string]job, steps []store.JobRunStep, rec recorder) (string, error) {
	if len(steps) == 0 {
		return "The workflow has no active steps.", rec.done(ctx, "")
	}
	var done []string
	// fail ends the run; Dad ends it if that does not work.
	fail := func(step, result string, err error) (string, error) {
		if rerr := rec.failed(ctx, result, err.Error()); rerr != nil {
			log.WarnContext(ctx, "cannot record a failed job step", "step", step, "err", rerr)
		}
		return strings.Join(done, "\n"), fmt.Errorf("step %s: %w", step, err)
	}
	for _, s := range steps {
		run := jobs[s.Job]
		if s.Type != store.StepJob || run == nil {
			return fail(s.Step, "", fmt.Errorf("%s %q is not a system job of this version", s.Type, s.Job))
		}
		start := time.Now()
		log.DebugContext(ctx, "job step", "step", s.Step, "job", s.Job)
		result, err := run(ctx, db)
		if result != "" {
			done = append(done, s.Step+": "+result)
		}
		if err != nil {
			return fail(s.Step, result, err)
		}
		if err := rec.done(ctx, result); err != nil {
			return fail(s.Step, result, fmt.Errorf("cannot record that it is done: %w", err))
		}
		log.InfoContext(ctx, "job step done", "step", s.Step, "job", s.Job, "result", result, "took", time.Since(start).Round(time.Millisecond))
	}
	return strings.Join(done, "\n"), nil
}

// cleanupLogs deletes the log entries that are older than base.config allows.
func cleanupLogs(ctx context.Context, db *mongo.Database) (string, error) {
	n, err := store.CleanupLogs(ctx, db, time.Now())
	return fmt.Sprintf("deleted %d successful and %d failed log entries without changes, and %d with changes", n.Good, n.Failed, n.Changed), err
}

// upsertLocations creates and updates the locations of the location
// definition of obj: the definition itself, or the one of a location group
// or ranking (of a deleted ranking: as it was last). A change made meanwhile
// by somebody else (a version conflict) makes it try again, a few times.
func upsertLocations(ctx context.Context, s *store.Store, obj Object) (string, error) {
	code, err := definitionOf(ctx, s.DB(), obj)
	if err != nil || code == "" {
		return "the location definition no longer exists", err
	}
	actor := "workflow:" + obj.Workflow
	var res location.Result
	for try := 1; ; try++ {
		r, err := location.Upsert(ctx, s, code, actor)
		res.Add(r)
		if err == nil || try == 3 || !errors.Is(err, store.ErrVersionConflict) && !mongo.IsDuplicateKeyError(err) {
			return code + ": " + res.String(), err
		}
	}
}

// definitionOf returns the code of the location definition of obj; "" if
// there is none any more.
func definitionOf(ctx context.Context, db *mongo.Database, obj Object) (string, error) {
	field := "definition"
	switch obj.List {
	case store.CollLocationDefinition:
		field = "code"
	case store.CollLocationGroup, store.CollLocationRanking:
	default:
		return "", fmt.Errorf("the list %s has no location definition", obj.List)
	}
	var d bson.D
	err := db.Collection(obj.List).FindOne(ctx, bson.D{{Key: "_id", Value: obj.Record}}).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		// Deleted: its last state.
		var h struct {
			Data bson.D `bson:"data"`
		}
		err = db.Collection(store.HistoryOf(obj.List)).FindOne(ctx, bson.D{{Key: "docId", Value: obj.Record}},
			options.FindOne().SetSort(bson.D{{Key: "version", Value: -1}})).Decode(&h)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return "", nil
		}
		d = h.Data
	}
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", obj.List, obj.Record.Hex(), err)
	}
	for _, f := range d {
		if f.Key == field {
			code, _ := f.Value.(string)
			if field == "definition" {
				// The definition must still be there.
				n, err := db.Collection(store.CollLocationDefinition).CountDocuments(ctx, bson.D{{Key: "code", Value: code}})
				if err != nil || n == 0 {
					return "", err
				}
			}
			return code, nil
		}
	}
	return "", nil
}
