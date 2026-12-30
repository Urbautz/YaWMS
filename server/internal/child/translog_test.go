package child

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// logged runs the request against a bound handler and returns the answer and the entries.
func logged(t *testing.T, f *fakeBackend, method, path, body string) (*httptest.ResponseRecorder, []store.LogEntry) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	h := &handler{id: "c1", log: log, kind: proc.KindSession, principal: "s1", token: "tok", db: f,
		state: &sessionState{sessionID: "s1", userID: f.user.ID, username: "anna", selection: &store.Selection{Role: store.CodeName{Code: "ADMIN"}}},
		logs:  translog.NewWriter(f.InsertLogs, log)}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range map[string]string{proc.HeaderPrincipal: "s1", proc.HeaderToken: "tok", proc.HeaderRequestID: "r7",
		proc.HeaderWait: "120", "X-Forwarded-For": "10.0.0.9", "Content-Type": "application/json"} {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	h.close()
	return w, f.logs
}

func TestRequestIsLogged(t *testing.T) {
	_, logs := logged(t, newFake(), "GET", "/api/favorites", "")
	if len(logs) != 1 {
		t.Fatalf("%d entries, want 1", len(logs))
	}
	e := logs[0]
	if e.Result != store.LogOK || e.Action != "GET /api/favorites" || e.RequestID != "r7" || e.WaitMs != 120 || e.User != "anna" ||
		e.Role != "ADMIN" || e.SessionID != "s1" || e.Child != "c1" || e.RemoteAddr != "10.0.0.9" || !strings.Contains(e.Response, "favorites") {
		t.Errorf("entry %+v", e)
	}
	if _, logs := logged(t, newFake(), "GET", "/assets/app.css", ""); len(logs) != 0 {
		t.Errorf("a static file is logged: %+v", logs)
	}
}

func TestPanicIsLogged(t *testing.T) {
	f := newFake()
	w, logs := logged(t, f, "GET", "/api/list/sys.logs/no", "")
	if len(logs) != 1 || w.Code < 400 || logs[0].Error == "" || strings.HasPrefix(logs[0].Response, "{") {
		t.Errorf("sys.logs request: status %d, entries %+v; want its error but not its response", w.Code, logs)
	}

	h := &handler{id: "c1", log: slog.New(slog.DiscardHandler), state: &sessionState{username: "anna"}, db: nil}
	f = newFake()
	h.logs = translog.NewWriter(f.InsertLogs, h.log)
	rec := httptest.NewRecorder()
	h.serveLogged(rec, httptest.NewRequest("GET", "/api/favorites", nil)) // panics: no database
	h.logs.Close(time.Second)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "internal") {
		t.Errorf("answer %d %q", rec.Code, rec.Body)
	}
	if len(f.logs) != 1 || f.logs[0].Status != 500 || !strings.HasPrefix(f.logs[0].Error, "panic: ") || !strings.Contains(f.logs[0].Stack, "favorites") {
		t.Errorf("entries %+v", f.logs)
	}
}

func TestJobChild(t *testing.T) {
	f := newFake()
	useBackend(t, f, nil)
	c := startChild(t)
	send := func(m proc.Message) {
		t.Helper()
		if err := c.enc.Encode(m); err != nil {
			t.Fatal(err)
		}
	}
	send(proc.Message{Type: proc.MsgBind, Kind: proc.KindJob, PrincipalID: "J", Token: "tok"})
	if m := read(t, c.out); m.Type != proc.MsgBound {
		t.Fatalf("after bind: %+v", m)
	}
	run := func(job func(context.Context, *slog.Logger) (string, error)) proc.Message {
		t.Helper()
		f.job = job
		send(proc.Message{Type: proc.MsgRun, Trigger: "J", RequestID: "r1", WaitMs: 5})
		return read(t, c.out)
	}
	if m := run(func(context.Context, *slog.Logger) (string, error) { return "did it", nil }); m.Type != proc.MsgDone || m.Error != "" {
		t.Errorf("done: %+v", m)
	}
	if m := run(func(context.Context, *slog.Logger) (string, error) { return "", errors.New("no space") }); m.Error != "no space" {
		t.Errorf("failed: %+v", m)
	}
	if m := run(func(context.Context, *slog.Logger) (string, error) { panic("boom") }); m.Error != "panic" {
		t.Errorf("panicked: %+v", m)
	}
	started := make(chan struct{})
	f.job = func(ctx context.Context, _ *slog.Logger) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}
	send(proc.Message{Type: proc.MsgRun, Trigger: "J"})
	<-started
	send(proc.Message{Type: proc.MsgShutdown, GraceMs: 5000})
	if m := read(t, c.out); m.Type != proc.MsgDone || m.Error == "" {
		t.Errorf("stopped: %+v", m)
	}
	if err := <-c.done; err != nil {
		t.Error(err)
	}
	if len(f.logs) != 4 {
		t.Fatalf("%d entries, want 4: %+v", len(f.logs), f.logs)
	}
	for i, want := range []struct{ result, err string }{{store.LogOK, ""}, {store.LogError, "no space"}, {store.LogError, "boom"}, {store.LogError, "canceled"}} {
		if e := f.logs[i]; e.Kind != store.LogJob || e.Result != want.result || !strings.Contains(e.Error, want.err) {
			t.Errorf("entry %d: %+v, want %+v", i, e, want)
		}
	}
	if f.logs[0].Response != "did it" || f.logs[0].Action != "J" {
		t.Errorf("entry %+v", f.logs[0])
	}
}
