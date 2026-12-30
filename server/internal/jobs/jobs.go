// Package jobs has the system jobs that a cyclic workflow can run
// (base.workflowstep of type job), and runs the workflow of a cyclic trigger.
// A job Child calls it (docs/PROCESS_MODEL.md §5); Dad decides when.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// job does its work and says in a few words what it did, also if it failed
// on the way.
type job func(ctx context.Context, db *mongo.Database) (string, error)

// registry has the jobs by the values of base.workflowstep job.
var registry = map[string]job{
	store.JobCleanupLogs: cleanupLogs,
}

// Run does the steps of the run (workflow.run, store.StartJobRun), one after
// the other, and stops at the first that fails. It records each step in the
// run, and returns what the steps did, a line each.
func Run(ctx context.Context, s *store.Store, log *slog.Logger, run string) (string, error) {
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
