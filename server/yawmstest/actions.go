package yawmstest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Action is what a step does. It records its verifications with t.Check;
// a returned error, or a failed check, fails the step and ends the test.
type Action func(ctx context.Context, t *T) error

// actions are the actions steps can name, by name. Files register theirs in
// init.
var actions = map[string]Action{}

func register(name string, a Action) {
	if _, ok := actions[name]; ok {
		panic("yawmstest: action registered twice: " + name)
	}
	actions[name] = a
}

// T is what an action works with: its step, the database, the sessions of
// the test's users and the state the test's steps share.
type T struct {
	run    *testRun
	def    Step
	result *StepResult
	rec    *recorder
	db     *mongo.Database
}

// DB is the test's database (of the step, with freshDatabase "step").
func (t *T) DB() *mongo.Database { return t.db }

// Definitions are the schema definitions of YaWMS (embedded).
func (t *T) Definitions() []store.Collection { return t.run.defs }

// Store is the store of the test's database.
func (t *T) Store() *store.Store { return store.New(t.db, t.run.defs) }

// Step is the definition of the step.
func (t *T) Step() Step { return t.def }

// Params decodes the step's params into v (unknown fields are refused).
// Without params v stays as it is, with its defaults.
func (t *T) Params(v any) error {
	if len(t.def.Params) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(t.def.Params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("params: %w", err)
	}
	return nil
}

// Session is a session of the step's user in the step's role.
func (t *T) Session(ctx context.Context) (*Session, error) {
	if t.def.User == "" {
		return nil, errors.New("the step names no user")
	}
	return t.SessionAs(ctx, t.def.User, t.def.Role)
}

// SessionAs is a session of a user of the test in role, kept for the
// following steps.
func (t *T) SessionAs(ctx context.Context, user, role string) (*Session, error) {
	ss, err := t.Sessions(ctx, user, role, 1)
	if err != nil {
		return nil, err
	}
	return ss[0], nil
}

// Sessions are n sessions of user in role, for requests in parallel: each
// has a Child of its own.
func (t *T) Sessions(ctx context.Context, user, role string, n int) ([]*Session, error) {
	ss, err := t.run.sessions(ctx, user, role, n)
	if err != nil {
		return nil, err
	}
	for _, s := range ss {
		s.setRecorder(t.rec)
	}
	return ss, nil
}

// TestDir is the folder of the test file: files a step reads are named
// relative to it.
func (t *T) TestDir() string { return filepath.Dir(t.run.test.file) }

// State is shared by the steps of one test, e.g. what a step generated for
// a later one to verify.
func (t *T) State() map[string]any { return t.run.state }

// Check records a verification: want and got are compared by their text
// (fmt.Sprint), so json.Number 5 equals int 5. It reports whether they agree.
func (t *T) Check(name string, want, got any) bool {
	w, g := fmt.Sprint(want), fmt.Sprint(got)
	ok := w == g
	if !ok && reflect.TypeOf(want) == reflect.TypeOf(got) {
		ok = reflect.DeepEqual(want, got)
	}
	t.result.addCheck(Check{Name: name, Want: w, Got: g, OK: ok})
	return ok
}

// Checkf records a verification that holds or not; detail says what was found.
func (t *T) Checkf(name string, ok bool, want, got string) bool {
	t.result.addCheck(Check{Name: name, Want: want, Got: got, OK: ok})
	return ok
}

// Expect records the check that ok holds, named by the formatted text: the
// counterpart of "if !ok { t.Errorf(…) }" in a Go test.
func (t *T) Expect(ok bool, format string, args ...any) bool {
	name := fmt.Sprintf(format, args...)
	want := "holds"
	got := want
	if !ok {
		got = "does not hold"
		t.Logf("FAILED: %s", name)
	}
	t.result.addCheck(Check{Name: name, Want: want, Got: got, OK: ok})
	return ok
}

// Metric records a measured value.
func (t *T) Metric(name string, value any) { t.result.addMetric(name, fmt.Sprint(value)) }

// Logf adds a line to the step's log (shown in the report and on the console).
func (t *T) Logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	t.result.addLog(line)
	t.run.out.printf("    %s\n", line)
}

// Problems collects the first problems of many records, e.g. of 1000 items,
// for one check: how many were right, and the first few that were not.
type Problems struct {
	mu    sync.Mutex
	n     int
	first []string
}

// Add records a problem.
func (p *Problems) Add(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	if len(p.first) < 10 {
		p.first = append(p.first, fmt.Sprintf(format, args...))
	}
}

// Len is the number of problems.
func (p *Problems) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

// Check records the check name over total records: all of them right, and
// logs the first problems.
func (p *Problems) Check(t *T, name string, total int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.first {
		t.Logf("%s: %s", name, f)
	}
	if p.n > len(p.first) {
		t.Logf("%s: … and %d more", name, p.n-len(p.first))
	}
	return t.Check(name, fmt.Sprintf("%d of %d right", total, total), fmt.Sprintf("%d of %d right", total-p.n, total))
}

// Parallel runs work(i, session) for i in [0, n) on the sessions, each
// session working on one item at a time. It stops at the first error and
// returns it.
func Parallel(ctx context.Context, sessions []*Session, n int, work func(ctx context.Context, i int, s *Session) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	next := make(chan int)
	errc := make(chan error, len(sessions))
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				if err := work(ctx, i, s); err != nil {
					errc <- err
					cancel()
					return
				}
			}
		}()
	}
feed:
	for i := range n {
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	close(errc)
	if err := <-errc; err != nil {
		return err
	}
	return context.Cause(ctx)
}
