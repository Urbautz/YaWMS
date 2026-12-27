package yawmstest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// TB is what the tests moved here from the Go test files work with: the
// methods of testing.T they use. Errorf records a failed check, Fatalf ends
// the step. Passing assertions are not recorded one by one: a step of such a
// test records "no assertion failed" at its end.
type TB struct {
	t        *T
	ctx      context.Context
	db       *mongo.Database
	parent   *TB
	subs     int
	mu       sync.Mutex
	failed   int
	cleanups []func()
}

// fatal is what Fatalf panics with; the step recovers it.
type fatal struct{ msg string }

// tbAction makes an action of a test written against TB.
func tbAction(fn func(t *TB)) Action {
	return func(ctx context.Context, t *T) (err error) {
		tb := &TB{t: t, ctx: ctx, db: t.DB()}
		defer func() {
			for _, c := range slices.Backward(tb.cleanups) {
				c()
			}
			if p := recover(); p != nil {
				f, ok := p.(fatal)
				if !ok {
					panic(p)
				}
				err = fmt.Errorf("%s", f.msg)
			}
			if err == nil {
				t.Check("assertions that failed", 0, tb.failed)
			}
		}()
		fn(tb)
		return nil
	}
}

func (tb *TB) Helper()   {}
func (tb *TB) Parallel() {}

// Context is the step's context.
func (tb *TB) Context() context.Context { return tb.ctx }

// Errorf records a failed assertion.
func (tb *TB) Errorf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	for x := tb; x != nil; x = x.parent {
		x.mu.Lock()
		x.failed++
		x.mu.Unlock()
	}
	tb.t.result.addCheck(Check{Name: msg, Want: "holds", Got: "does not hold"})
	tb.t.Logf("FAILED: %s", msg)
}

// Error records a failed assertion.
func (tb *TB) Error(args ...any) { tb.Errorf("%s", fmt.Sprint(args...)) }

// Fatalf ends the step with the message.
func (tb *TB) Fatalf(format string, args ...any) { panic(fatal{fmt.Sprintf(format, args...)}) }

// Fatal ends the step with the message.
func (tb *TB) Fatal(args ...any) { panic(fatal{fmt.Sprint(args...)}) }

// Logf adds a line to the step's log.
func (tb *TB) Logf(format string, args ...any) { tb.t.Logf(format, args...) }

// Failed reports whether an assertion failed.
func (tb *TB) Failed() bool {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	return tb.failed > 0
}

// Cleanup runs f at the end of the step, the last added first.
func (tb *TB) Cleanup(f func()) { tb.cleanups = append(tb.cleanups, f) }

// Run runs a part of the step on a database of its own, new as the
// step's (yawmstest_<test>_<step>_<n>); a failure in it is a failure of
// the step.
func (tb *TB) Run(name string, f func(t *TB)) bool {
	tb.subs++
	sub := &TB{t: tb.t, ctx: tb.ctx, db: tb.db, parent: tb}
	if tb.db != nil {
		db, err := tb.t.run.freshDatabase(tb.ctx, fmt.Sprintf("%s_%d", tb.db.Name(), tb.subs))
		if err != nil {
			tb.Fatalf("%s: %v", name, err)
		}
		sub.db = db
		defer func() { _ = tb.t.run.dropDatabase(db) }()
	}
	before := tb.failed
	defer func() {
		for _, c := range slices.Backward(sub.cleanups) {
			c()
		}
	}()
	f(sub)
	return tb.failed == before
}

// testDB is the step's context and database (for the moved tests).
func testDB(t *TB) (context.Context, *mongo.Database) { return t.ctx, t.db }

// loadDefs are the schema definitions of YaWMS.
func loadDefs(t *TB) []store.Collection { return t.t.Definitions() }
