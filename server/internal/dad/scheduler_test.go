package dad

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"testing"
	"sync"
	"testing/synctest"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

type fakeSchedule struct {
	triggers  []store.CycleTrigger
	schedules map[string]store.Schedule
	ended     map[string]bool
	fail      error
}

func (f *fakeSchedule) Triggers(context.Context) ([]store.CycleTrigger, error) {
	return f.triggers, f.fail
}
func (f *fakeSchedule) Schedules(context.Context) (map[string]store.Schedule, error) {
	return maps.Clone(f.schedules), nil
}
func (f *fakeSchedule) Started(_ context.Context, t store.CycleTrigger, now, next time.Time) error {
	f.schedules[t.Code] = store.Schedule{Trigger: t.Code, EveryMinutes: t.EveryMinutes, StartedAt: now, NextAt: next}
	return nil
}
func (f *fakeSchedule) Ended(_ context.Context, code string, _ time.Time, ok bool) error {
	f.ended[code] = ok
	return nil
}

// Everything runs in a synctest bubble: time passes only when all wait.
func inScheduler(t *testing.T, maxJobs int, triggers []store.CycleTrigger, test func(t *testing.T, f *fakeSchedule, s *scheduler, ran *[]string, jobTime *time.Duration)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSchedule{triggers: triggers, schedules: map[string]store.Schedule{}, ended: map[string]bool{}}
		s := newScheduler(f, maxJobs, slog.New(slog.DiscardHandler))
		var ran []string
		var jobTime time.Duration
		s.run = func(ctx context.Context, code string, _ time.Time) bool {
			s.mu.Lock()
			ran = append(ran, code)
			d := jobTime
			s.mu.Unlock()
			select {
			case <-time.After(d):
				return true
			case <-ctx.Done():
				return false
			}
		}
		test(t, f, s, &ran, &jobTime)
	})
}

func TestSchedulerCycle(t *testing.T) {
	inScheduler(t, 2, []store.CycleTrigger{{Code: "A", EveryMinutes: 10}}, func(t *testing.T, f *fakeSchedule, s *scheduler, ran *[]string, _ *time.Duration) {
		ctx, cancel := context.WithCancel(t.Context())
		go s.loop(ctx)
		check := func(when string, want int) {
			t.Helper()
			synctest.Wait()
			if len(*ran) != want {
				t.Errorf("%s: %d runs, want %d", when, len(*ran), want)
			}
		}
		check("never ran: at once", 1)
		time.Sleep(9 * time.Minute)
		check("not due", 1)
		time.Sleep(61 * time.Second)
		check("due", 2)
		time.Sleep(50 * time.Minute)
		check("an hour", 7)
		if !f.ended["A"] {
			t.Error("the end is not recorded")
		}
		cancel()
	})
}

func TestSchedulerRestart(t *testing.T) {
	inScheduler(t, 2, []store.CycleTrigger{{Code: "A", EveryMinutes: 10}, {Code: "B", EveryMinutes: 10}}, func(t *testing.T, f *fakeSchedule, s *scheduler, ran *[]string, _ *time.Duration) {
		now := time.Now()
		f.schedules["A"] = store.Schedule{EveryMinutes: 10, StartedAt: now.Add(-3 * time.Hour), NextAt: now.Add(-170 * time.Minute)}
		f.schedules["B"] = store.Schedule{EveryMinutes: 10, StartedAt: now.Add(-4 * time.Minute), NextAt: now.Add(6 * time.Minute)}
		for range 3 {
			s.poll(t.Context())
			synctest.Wait()
		}
		if !slices.Equal(*ran, []string{"A"}) {
			t.Errorf("ran %v; want A once for all it missed, and B not yet", *ran)
		}
		if next := f.schedules["A"].NextAt; !next.Equal(now.Add(10 * time.Minute)) {
			t.Errorf("A runs next at %s", next)
		}
		// A shorter interval counts from the last start.
		f.triggers[1].EveryMinutes = 3
		s.poll(t.Context())
		synctest.Wait()
		if !slices.Equal(*ran, []string{"A", "B"}) {
			t.Errorf("after the change of the interval: ran %v", *ran)
		}
	})
}

func TestSchedulerLimits(t *testing.T) {
	inScheduler(t, 1, []store.CycleTrigger{{Code: "A", EveryMinutes: 1}, {Code: "B", EveryMinutes: 60}}, func(t *testing.T, f *fakeSchedule, s *scheduler, ran *[]string, jobTime *time.Duration) {
		*jobTime = 90 * time.Second
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() { s.loop(ctx); close(stopped) }()
		time.Sleep(80 * time.Second)
		synctest.Wait()
		if !slices.Equal(*ran, []string{"A"}) {
			t.Errorf("ran %v; want only A: it must not overlap itself, and only one job may run", *ran)
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if !slices.Equal(*ran, []string{"A", "B"}) {
			t.Errorf("ran %v; want B, which was due first, before A again", *ran)
		}
		cancel()
		<-stopped // waits for the running job, which ends with ctx
		if ok, there := f.ended["B"]; ok || !there {
			t.Errorf("the stopped job is recorded as ok=%v (recorded: %v)", ok, there)
		}
	})
}

func TestSchedulerDatabaseDown(t *testing.T) {
	inScheduler(t, 1, []store.CycleTrigger{{Code: "A", EveryMinutes: 1}}, func(t *testing.T, f *fakeSchedule, s *scheduler, ran *[]string, _ *time.Duration) {
		f.fail = errors.New("down")
		s.poll(t.Context())
		f.fail = nil
		s.poll(t.Context())
		synctest.Wait()
		if len(*ran) != 1 {
			t.Errorf("ran %v; want A once the database is back", *ran)
		}
	})
}

// Jobs of runs with an object: one per object at a time, within the jobs at
// once, and the next poll as soon as one ends.
func TestSchedulerObjectJobs(t *testing.T) {
	inScheduler(t, 2, nil, func(t *testing.T, f *fakeSchedule, s *scheduler, _ *[]string, _ *time.Duration) {
		job := func(run, record string) store.ObjectJob {
			var id bson.ObjectID
			copy(id[:], record)
			return store.ObjectJob{Run: run, List: "base.locationdefinition", Record: id}
		}
		var mu sync.Mutex
		pending := []store.ObjectJob{job("1", "a"), job("2", "a"), job("3", "b"), job("4", "c")}
		var ran []string
		s.objectJobs = func(context.Context) ([]store.ObjectJob, error) {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(pending), nil
		}
		s.runObject = func(_ context.Context, j store.ObjectJob) {
			mu.Lock()
			ran = append(ran, j.Run)
			mu.Unlock()
			time.Sleep(time.Second)
			mu.Lock()
			pending = slices.DeleteFunc(pending, func(p store.ObjectJob) bool { return p.Run == j.Run })
			mu.Unlock()
		}
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() { s.loop(ctx); close(stopped) }()
		synctest.Wait()
		mu.Lock()
		if !slices.Equal(slices.Sorted(slices.Values(ran)), []string{"1", "3"}) {
			t.Errorf("at once ran %v; want 1 and 3: one of the object a, and two at once", ran)
		}
		mu.Unlock()
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		mu.Lock()
		if len(ran) != 4 || len(pending) != 2 {
			t.Errorf("after 1.5s ran %v, %d pending; want all four started without waiting for the next tick", ran, len(pending))
		}
		mu.Unlock()
		cancel()
		<-stopped
	})
}
