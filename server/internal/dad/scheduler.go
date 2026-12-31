package dad

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// Cyclic workflow triggers (docs/PROCESS_MODEL.md §3): Dad reads the active
// ones, and starts a job Child for each that is due. When they ran and run
// next is in sys.schedule. Each start is a run (workflow.run): Dad creates it,
// the Child does its steps and logs it in sys.logs. Dad logs and ends the run
// only if the Child could not.

const (
	schedulePoll   = 5 * time.Second
	jobGrace       = 5 * time.Second // for a job Child to stop
	scheduleDBTime = 10 * time.Second
	stopped        = "YaWMS was stopped during the run"
)

// jobTimeout is how long a job may take; then its Child is killed. Tests shorten it.
var jobTimeout = 5 * time.Minute

// scheduleStore is what the scheduler needs of the database.
type scheduleStore interface {
	Triggers(ctx context.Context) ([]store.CycleTrigger, error)
	Schedules(ctx context.Context) (map[string]store.Schedule, error)
	Started(ctx context.Context, t store.CycleTrigger, now, next time.Time) error
	Ended(ctx context.Context, code string, at time.Time, ok bool) error
}

// scheduler starts the cyclic triggers when they are due.
type scheduler struct {
	db  scheduleStore
	max int // jobs at once
	log *slog.Logger
	now func() time.Time
	// run does the trigger code, which could start since since, and reports
	// whether it succeeded.
	run func(ctx context.Context, code string, since time.Time) bool
	// recover ends the runs that an earlier Dad left open; before the first start.
	recover func(ctx context.Context) error
	// objectJobs are the job steps of runs with an object to be done, and
	// runObject has one done (nil: none, as in the tests of cycles).
	objectJobs func(ctx context.Context) ([]store.ObjectJob, error)
	runObject  func(ctx context.Context, j store.ObjectJob)
	// again wakes the polling goroutine before the next tick: a job of an
	// object ended, the next run of its queue may go on.
	again chan struct{}

	wg      sync.WaitGroup
	mu      sync.Mutex
	running map[string]bool // by trigger code

	// Of the polling goroutine only.
	waiting   map[string]time.Time // due triggers that wait for a free slot: since when
	recovered bool                 // recover is done
	failing   bool                 // the last poll could not read the database
}

func newScheduler(db scheduleStore, maxJobs int, log *slog.Logger) *scheduler {
	return &scheduler{db: db, max: maxJobs, log: log, now: time.Now, running: map[string]bool{}, waiting: map[string]time.Time{},
		again: make(chan struct{}, 1)}
}

// startScheduler runs a scheduler in the background until the returned
// function is called; it also stops the running jobs, and may be called again.
func startScheduler(st *store.Store, exe string, maxJobs int, log *slog.Logger) (stop func()) {
	db := st.DB()
	ctx, cancel := context.WithCancel(context.Background())
	logs := translog.NewWriter(func(ctx context.Context, entries []store.LogEntry) (int, error) {
		return store.InsertLogs(ctx, db, entries)
	}, log)
	s := newScheduler(dbSchedule{db}, maxJobs, log)
	s.run = func(ctx context.Context, code string, since time.Time) bool {
		return runJob(ctx, exe, code, since, dbRuns{st}, logs, log)
	}
	s.recover = func(ctx context.Context) error {
		n, err := store.FailOpenJobRuns(ctx, st, "YaWMS stopped before the run ended")
		if n > 0 {
			log.Warn("ended workflow runs that were left open", "runs", n)
		}
		if err != nil {
			return err
		}
		n, err = store.ReleaseOpenObjectJobs(ctx, st)
		if n > 0 {
			log.Warn("jobs of workflow runs that were left in progress are done again", "jobs", n)
		}
		return err
	}
	s.objectJobs = func(ctx context.Context) ([]store.ObjectJob, error) { return store.ObjectJobs(ctx, db) }
	s.runObject = func(ctx context.Context, j store.ObjectJob) { runObjectJob(ctx, exe, st, j, logs, log) }
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.loop(ctx)
	}()
	return sync.OnceFunc(func() {
		cancel()
		<-done
		logs.Close(3 * time.Second)
	})
}

// loop polls until ctx ends, then waits for the running jobs to stop.
func (s *scheduler) loop(ctx context.Context) {
	ticker := time.NewTicker(schedulePoll)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.poll(ctx)
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-s.again:
		}
	}
	s.wg.Wait()
}

// poll starts the triggers that are due, those that are due longest first.
func (s *scheduler) poll(ctx context.Context) {
	dctx, cancel := context.WithTimeout(ctx, scheduleDBTime)
	defer cancel()
	var triggers []store.CycleTrigger
	var err error
	if !s.recovered && s.recover != nil {
		err = s.recover(dctx)
	}
	if err == nil {
		s.recovered = true
		triggers, err = s.db.Triggers(dctx)
	}
	var schedules map[string]store.Schedule
	if err == nil {
		schedules, err = s.db.Schedules(dctx)
	}
	if err != nil {
		if !s.failing && ctx.Err() == nil {
			s.log.Warn("cannot read the cyclic triggers; trying again", "err", err)
		}
		s.failing = true
		return
	}
	s.failing = false

	now := s.now()
	type dueTrigger struct {
		store.CycleTrigger
		at time.Time
	}
	var due []dueTrigger
	waiting := map[string]time.Time{}
	for _, t := range triggers {
		at := t.DueAt(schedules[t.Code])
		if at.After(now) || s.isRunning(t.Code) {
			continue
		}
		due = append(due, dueTrigger{t, at})
		waiting[t.Code] = now
		if since, ok := s.waiting[t.Code]; ok {
			waiting[t.Code] = since
		}
	}
	s.waiting = waiting
	slices.SortStableFunc(due, func(a, b dueTrigger) int { return a.at.Compare(b.at) })

	for _, t := range due {
		if !s.occupy(t.Code) {
			s.log.Debug("cyclic trigger waits: too many jobs at once", "trigger", t.Code, "maxChildren", s.max)
			return
		}
		from := t.at
		if from.IsZero() {
			from = now
		}
		// First the record: a trigger that cannot be recorded would start on every poll.
		if err := s.db.Started(dctx, t.CycleTrigger, now, t.NextAt(from, now)); err != nil {
			s.log.Warn("cyclic trigger not started; trying again", "trigger", t.Code, "err", err)
			s.free(t.Code)
			continue
		}
		since := s.waiting[t.Code]
		delete(s.waiting, t.Code)
		s.wg.Go(func() {
			defer s.free(t.Code)
			ok := s.run(ctx, t.Code, since)
			ectx, cancel := context.WithTimeout(context.Background(), scheduleDBTime)
			defer cancel()
			if err := s.db.Ended(ectx, t.Code, s.now(), ok); err != nil {
				s.log.Warn("cannot record the end of a cyclic trigger", "trigger", t.Code, "err", err)
			}
		})
	}
	s.pollObjectJobs(ctx, dctx)
}

// pollObjectJobs starts the job steps of runs with an object that are to be
// done: one per object at a time, within the jobs at once.
func (s *scheduler) pollObjectJobs(ctx, dctx context.Context) {
	if s.objectJobs == nil {
		return
	}
	jobs, err := s.objectJobs(dctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("cannot read the jobs of workflow runs; trying again", "err", err)
		}
		return
	}
	for _, j := range jobs {
		key := "object " + j.Object()
		if s.isRunning(key) {
			continue
		}
		if !s.occupy(key) {
			s.log.Debug("workflow job waits: too many jobs at once", "run", j.Run, "maxChildren", s.max)
			return
		}
		s.wg.Go(func() {
			s.runObject(ctx, j)
			s.free(key)
			select {
			case s.again <- struct{}{}:
			default: // a poll is due anyway
			}
		})
	}
}

func (s *scheduler) isRunning(code string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[code]
}

// occupy takes a slot for code, if one is free.
func (s *scheduler) occupy(code string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.running) >= s.max {
		return false
	}
	s.running[code] = true
	return true
}

func (s *scheduler) free(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, code)
}

// jobRuns are the runs of the cyclic triggers (workflow.run).
type jobRuns interface {
	// Start creates a run of trigger and returns its code.
	Start(ctx context.Context, trigger string) (string, error)
	// Fail ends the run as failed, if it has not ended.
	Fail(ctx context.Context, run, reason string) error
}

type dbRuns struct{ s *store.Store }

func (d dbRuns) Start(ctx context.Context, trigger string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, scheduleDBTime)
	defer cancel()
	return store.StartJobRun(ctx, d.s, trigger)
}

func (d dbRuns) Fail(ctx context.Context, run, reason string) error {
	ctx, cancel := store.Closing(ctx)
	defer cancel()
	return store.FailJobRun(ctx, d.s, run, "", reason)
}

// runJob starts a run of the cyclic trigger code, has a new job Child do it,
// and reports whether it succeeded. since is when it could have started.
func runJob(ctx context.Context, exe, code string, since time.Time, runs jobRuns, logs *translog.Writer, log *slog.Logger) bool {
	id := proc.NewID(8)
	rec := translog.New(store.LogJob, code, id, 0)
	rec.Set(func(e *store.LogEntry) { e.At = since.UTC().Truncate(time.Millisecond) })
	ctx, cancel := context.WithTimeout(translog.With(ctx, rec), jobTimeout)
	defer cancel()

	// failed logs a run that its Child cannot log.
	reason := "" // why the run failed
	failed := func(msg string, err error) string {
		log.Error(msg, "trigger", code, "requestId", id, "err", err)
		rec.Fail(msg, err)
		logs.Write(rec.Finish())
		return msg + ": " + err.Error()
	}
	run, err := runs.Start(ctx, code)
	if errors.Is(err, context.Canceled) {
		return false
	}
	if err != nil {
		reason = failed("cannot record the run", err)
		return false
	}
	// Runs last, when the Child is gone.
	defer func() {
		if reason == "" {
			return
		}
		if err := runs.Fail(ctx, run, reason); err != nil {
			log.Error("cannot end a failed workflow run; the next start of Dad does", "run", run, "err", err)
		}
	}()
	reason = childJob(ctx, exe, code, run, id, time.Since(since), rec, failed, log)
	return reason == ""
}

// childJob has a new job Child do the run of trigger, and returns why it
// failed ("": it did not). failed logs what the Child cannot log, and says
// why; a Dad that stops gives stopped.
func childJob(ctx context.Context, exe, trigger, run, id string, wait time.Duration, rec *translog.Recorder, failed func(string, error) string, log *slog.Logger) string {
	c, err := proc.StartChild(ctx, exe, proc.Message{Kind: proc.KindJob, PrincipalID: trigger}, log, func() {})
	rec.Waited(wait)
	if errors.Is(err, context.Canceled) {
		return stopped
	}
	if err != nil {
		return failed("cannot start a Child for the job", err)
	}
	rec.Set(func(e *store.LogEntry) { e.Child = c.ID })
	defer c.Shutdown(jobGrace)

	if err := c.Send(proc.Message{Type: proc.MsgRun, Trigger: trigger, Run: run, RequestID: id, WaitMs: wait.Milliseconds()}); err != nil {
		return failed("the job Child failed", err)
	}
	done, err := c.Await(ctx, proc.MsgDone)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		c.Kill()
		return failed("the job took too long and was killed", err)
	case errors.Is(err, context.Canceled):
		log.Info("Dad stops: the running job is stopped", "trigger", trigger) // Shutdown; the Child logs it
		return stopped
	case err != nil:
		return failed("the job Child failed", err)
	case done.Error != "":
		log.Warn("job failed", "trigger", trigger, "run", run, "requestId", id, "reason", done.Error)
		return done.Error
	}
	log.Info("job done", "trigger", trigger, "run", run, "requestId", id)
	return ""
}

// runObjectJob claims the job step j of a run with an object and has a new
// job Child do it, which records how it ended. If the Child cannot, the step
// is given back: with the reason, so it waits for Retry workflow or the next
// change; without one if Dad stops, so the next Dad does it.
func runObjectJob(ctx context.Context, exe string, st *store.Store, j store.ObjectJob, logs *translog.Writer, log *slog.Logger) {
	cctx, cancel := context.WithTimeout(ctx, scheduleDBTime)
	err := store.ClaimObjectJob(cctx, st, j)
	cancel()
	if errors.Is(err, store.ErrVersionConflict) || errors.Is(err, store.ErrNotFound) {
		return // taken, or cancelled meanwhile
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Warn("cannot start the job of a workflow run; trying again", "run", j.Run, "step", j.Step, "err", err)
		}
		return
	}
	id := proc.NewID(8)
	rec := translog.New(store.LogJob, j.Trigger, id, 0)
	jctx, jcancel := context.WithTimeout(translog.With(ctx, rec), jobTimeout)
	defer jcancel()
	failed := func(msg string, err error) string {
		log.Error(msg, "run", j.Run, "step", j.Step, "requestId", id, "err", err)
		rec.Fail(msg, err)
		logs.Write(rec.Finish())
		return msg + ": " + err.Error()
	}
	reason := childJob(jctx, exe, j.Trigger, j.Run, id, 0, rec, failed, log)
	if reason == "" {
		return
	}
	if reason == stopped {
		reason = "" // done again at the next start
	}
	rctx, rcancel := store.Closing(ctx)
	defer rcancel()
	if err := store.ReleaseObjectJob(rctx, st, j.Run, reason); err != nil {
		log.Error("cannot give back the job of a workflow run; the next start of Dad does", "run", j.Run, "err", err)
	}
}

// dbSchedule is the scheduleStore of a database.
type dbSchedule struct{ db *mongo.Database }

func (d dbSchedule) Triggers(ctx context.Context) ([]store.CycleTrigger, error) {
	return store.CycleTriggers(ctx, d.db)
}

func (d dbSchedule) Schedules(ctx context.Context) (map[string]store.Schedule, error) {
	return store.Schedules(ctx, d.db)
}

func (d dbSchedule) Started(ctx context.Context, t store.CycleTrigger, now, next time.Time) error {
	return store.ScheduleStarted(ctx, d.db, t, now, next)
}

func (d dbSchedule) Ended(ctx context.Context, code string, at time.Time, ok bool) error {
	return store.ScheduleEnded(ctx, d.db, code, at, ok)
}
