// Package translog keeps the transaction log (sys.logs): an entry for every
// request and every job, successful or failed, with its request and response,
// how long it waited and worked, what was logged for it, and for a failure
// the full error and a stack trace.
//
// A Recorder collects one entry. It travels in the context of the request:
// whatever is logged with that context (slog's ...Context functions) also
// goes into the entry (Handler). HTTP requests and their answers are captured
// by Capture (http.go), without secrets (redact.go). A Writer (writer.go)
// stores the entries in the background.
//
// Who writes: the Child, for the requests of a logged-in session and for
// jobs; Mum, for what no such Child answers (login, logout, sessions that are
// not logged in, no free Child, a Child that failed); Dad, for a job whose
// Child failed.
package translog

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

const (
	maxShort  = 1000    // characters of action and error (the schema's maxLength)
	maxDetail = 1 << 20 // bytes of errorDetail and of stack
)

// Recorder collects the log entry of one request or job. It is safe for
// concurrent use; all methods may be called on nil and then do nothing.
type Recorder struct {
	mu      sync.Mutex
	entry   store.LogEntry
	started time.Time // of the work, after the wait
	debug   strings.Builder
	details []string
	failed  bool // Fail or Panic was called
	http    *exchange
	attempt *store.LogObject // what it is about (Attempt)
}

// New starts the entry of a request or job (store.LogRequest, store.LogJob)
// that waited for wait before it starts now.
func New(kind, action, requestID string, wait time.Duration) *Recorder {
	now := time.Now()
	wait = max(wait, 0)
	return &Recorder{started: now, entry: store.LogEntry{
		ID: bson.NewObjectID(), At: now.Add(-wait).UTC().Truncate(time.Millisecond),
		Kind: kind, Action: short(action), RequestID: requestID, WaitMs: wait.Milliseconds(),
	}}
}

type contextKey struct{}

// With returns ctx with r: what is logged with it goes into r too, and which
// records are changed with it.
func With(ctx context.Context, r *Recorder) context.Context {
	return store.WithChangeLog(context.WithValue(ctx, contextKey{}, r), r)
}

// From returns the recorder of ctx, or nil.
func From(ctx context.Context) *Recorder {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(contextKey{}).(*Recorder)
	return r
}

// Set changes further fields of the entry: who did it, where …
func (r *Recorder) Set(f func(e *store.LogEntry)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	f(&r.entry)
}

// Waited records how long the request waited for a Child; its work starts now.
func (r *Recorder) Waited(d time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entry.WaitMs, r.started = d.Milliseconds(), time.Now()
}

// Fail makes the entry a failure for the reason msg, with err in detail and
// the stack of the caller.
func (r *Recorder) Fail(msg string, err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed = true
	r.report(msg, err, string(debug.Stack()))
}

// Panic makes the entry a failure by the panic v with its stack.
func (r *Recorder) Panic(v any, stack []byte) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed = true
	err, _ := v.(error)
	r.entry.Error, r.entry.Stack = "", "" // the panic counts, not what was reported before
	r.report(fmt.Sprintf("panic: %v", v), err, string(stack))
}

// maxObjects bounds the objects of an entry; Changes counts all.
const maxObjects = 1000

// RequestID implements store.ChangeLog.
func (r *Recorder) RequestID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entry.RequestID
}

// Changed implements store.ChangeLog.
func (r *Recorder) Changed(objects []store.LogObject) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entry.Changes += int64(len(objects))
	n := min(len(objects), maxObjects-len(r.entry.Objects))
	r.entry.Objects = append(r.entry.Objects, objects[:n]...)
	r.entry.Truncated = r.entry.Truncated || n < len(objects)
}

// Attempt says which record the request is to change: the entry names it
// even if the request fails. A later call replaces an earlier one.
func (r *Recorder) Attempt(list, record, key string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attempt = &store.LogObject{List: list, Record: record, Key: key, Op: store.LogOpFailed}
}

// Refused reports whether the request was answered with an error.
func (r *Recorder) Refused() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.http != nil && r.http.out.status >= 400
}

// Failed reports whether Fail or Panic was called.
func (r *Recorder) Failed() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failed
}

// report notes a reported error; the first one names the entry's error and
// gives its stack. With r.mu held.
func (r *Recorder) report(msg string, err error, stack string) {
	r.detail(msg, err)
	if err != nil {
		if !strings.Contains(msg, err.Error()) {
			msg += ": " + err.Error()
		}
	}
	if r.entry.Error == "" {
		r.entry.Error = short(msg)
	}
	if r.entry.Stack == "" {
		r.entry.Stack = stack
	}
}

// detail notes msg with the chain of err, which it leaves out if it is noted
// already. With r.mu held.
func (r *Recorder) detail(msg string, err error) {
	if err != nil {
		c := chain(err)
		if !slices.ContainsFunc(r.details, func(d string) bool { return strings.Contains(d, c) }) {
			msg += "\n" + c
		}
	}
	r.details = append(r.details, msg)
}

// chain lists err and the errors it wraps, each with its type.
func chain(err error) string {
	var b strings.Builder
	var walk func(err error, depth int)
	walk = func(err error, depth int) {
		if err == nil || depth > 20 {
			return
		}
		fmt.Fprintf(&b, "%s%T: %s\n", strings.Repeat("  ", depth), err, err)
		if many, ok := err.(interface{ Unwrap() []error }); ok {
			for _, e := range many.Unwrap() {
				walk(e, depth+1)
			}
			return
		}
		walk(errors.Unwrap(err), depth+1)
	}
	walk(err, 0)
	return strings.TrimSuffix(b.String(), "\n")
}

// Finish ends the work and returns the entry. A job failed if Fail was
// called; a request also with a status of 400 and above.
func (r *Recorder) Finish() store.LogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.entry
	e.ProcessMs = time.Since(r.started).Milliseconds()
	ok := !r.failed
	if r.http != nil {
		r.http.finish(&e)
		ok = ok && e.Status != 0 && e.Status < 400
	}
	e.Result = store.LogResult(ok)
	if ok {
		// Problems that did not fail it are in the debug output.
		e.Error, e.Stack = "", ""
	} else {
		e.ErrorDetail = strings.Join(r.details, "\n\n")
		if !r.failed && e.Status < 500 {
			e.Stack = "" // a refusal, not a defect: the response says why
		}
	}
	if a := r.attempt; a != nil && !ok && !slices.ContainsFunc(e.Objects, func(o store.LogObject) bool { return o.List == a.List && o.Record == a.Record }) {
		e.Objects = append(slices.Clone(e.Objects), *a)
	}
	e.Debug = r.debug.String()
	return fit(e)
}

// maxEntry is how large the texts of an entry may be together: MongoDB
// refuses documents over 16 MiB.
const maxEntry = 15 << 20

// fit makes e valid for the database: texts as UTF-8, and the oldest debug
// lines left out if the entry would be too large.
func fit(e store.LogEntry) store.LogEntry {
	for _, s := range []*string{&e.Action, &e.RequestID, &e.SessionID, &e.User, &e.Role, &e.Child, &e.RemoteAddr,
		&e.Error, &e.Request, &e.Response, &e.ErrorDetail, &e.Stack, &e.Debug} {
		*s = strings.ToValidUTF8(*s, "\uFFFD")
	}
	for i := range e.Objects {
		o := &e.Objects[i]
		o.List, o.Record, o.Key = short(o.List), short(o.Record), short(o.Key)
	}
	for _, s := range []*string{&e.ErrorDetail, &e.Stack} {
		if len(*s) > maxDetail {
			*s, e.Truncated = strings.ToValidUTF8((*s)[:maxDetail], ""), true
		}
	}
	rest := len(e.Request) + len(e.Response) + len(e.ErrorDetail) + len(e.Stack) + 16<<10
	if over := len(e.Debug) + rest - maxEntry; over > 0 {
		cut := over
		if nl := strings.IndexByte(e.Debug[over:], '\n'); nl >= 0 {
			cut += nl + 1
		}
		lines := strings.Count(e.Debug[:cut], "\n")
		e.Debug = fmt.Sprintf("… %d earlier lines left out: too large for one entry\n%s", lines, strings.ToValidUTF8(e.Debug[cut:], ""))
		e.Truncated = true
	}
	return e
}

// short is s cut to maxShort characters.
func short(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if utf8.RuneCountInString(s) <= maxShort {
		return s
	}
	return string([]rune(s)[:maxShort-1]) + "…"
}
