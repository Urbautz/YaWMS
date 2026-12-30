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

	wg      sync.WaitGroup
	mu      sync.Mutex
	running map[string]bool // by trigger code

	// Of the polling goroutine only.
	waiting   map[string]time.Time // due triggers that wait for a free slot: since when
	recovered bool                 // recover is done
	failing   bool                 // the last poll could not read the database
}

func newScheduler(db scheduleStore, maxJobs int, log *slog.Logger) *scheduler {
	return &scheduler{db: db, max: maxJobs, log: log, now: time.Now, running: map[string]bool{}, waiting: map[string]time.Time{}}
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
		return err
	}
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
	failed := func(msg string, err error) bool {
		log.Error(msg, "trigger", code, "requestId", id, "err", err)
		rec.Fail(msg, err)
		logs.Write(rec.Finish())
		reason = msg + ": " + err.Error()
		return false
	}
	run, err := runs.Start(ctx, code)
	if errors.Is(err, context.Canceled) {
		return false
	}
	if err != nil {
		return failed("cannot record the run", err)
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
	c, err := proc.StartChild(ctx, exe, proc.Message{Kind: proc.KindJob, PrincipalID: code}, log, func() {})
	wait := time.Since(since)
	rec.Waited(wait)
	if errors.Is(err, context.Canceled) {
		reason = stopped
		return false
	}
	if err != nil {
		return failed("cannot start a Child for the job", err)
	}
	rec.Set(func(e *store.LogEntry) { e.Child = c.ID })
	defer c.Shutdown(jobGrace)

	if err := c.Send(proc.Message{Type: proc.MsgRun, Trigger: code, Run: run, RequestID: id, WaitMs: wait.Milliseconds()}); err != nil {
		return failed("the job Child failed", err)
	}
	done, err := c.Await(ctx, proc.MsgDone)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		c.Kill()
		return failed("the job took too long and was killed", err)
	case errors.Is(err, context.Canceled):
		log.Info("Dad stops: the running job is stopped", "trigger", code) // Shutdown; the Child logs it
		reason = stopped
		return false
	case err != nil:
		return failed("the job Child failed", err)
	case done.Error != "":
		log.Warn("job failed", "trigger", code, "run", run, "requestId", id, "reason", done.Error)
		reason = done.Error
		return false
	}
	log.Info("job done", "trigger", code, "run", run, "requestId", id)
	return true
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
