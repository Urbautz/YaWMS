package translog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// exchangeOf runs h for one request and returns its entry.
func exchangeOf(method, target, contentType, body string, h http.HandlerFunc) store.LogEntry {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Cookie", "yawms_session=cookie-secret")
	rec := New(store.LogRequest, method+" "+r.URL.Path, "r1", 0)
	w, r2 := Capture(rec, httptest.NewRecorder(), r)
	h(w, r2)
	return rec.Finish()
}

func answer(status int, contentType, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		`{"password":"pw1","a":1}`:             `{"password":"***","a":1}`,
		`{"Password" : "a\"b\\", "x":"y"}`:     `{"Password" : "***", "x":"y"}`,
		`{"newPassword":"cut of`:               `{"newPassword":"***"`,
		`{"secret":"ends in escape\`:           `{"secret":"***"`,
		`{"token":12345}`:                      `{"token":"***"}`,
		`{"token":"","passwordHint":"keep"}`:   `{"token":"***","passwordHint":"keep"}`,
		`{"note":"the password is on paper"}`:  `{"note":"the password is on paper"}`,
		"{\"currentPassword\":\"two\nlines\"}": `{"currentPassword":"***"}`,
	} {
		if got := redact(in); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecretsAreNotKept(t *testing.T) {
	for name, tt := range map[string]struct{ path, body, want string }{
		"login":              {"/login", `{"username":"Anna","password":"s3cret"}`, `{"username":"anna"}`},
		"password as name":   {"/login", `{"username":"s3cret pass!","password":"x"}`, ""},
		"malformed login":    {"/login", `{"username":"anna","password":"s3cret"`, ""},
		"change of password": {"/api/password", `{"currentPassword":"s3cret","newPassword":"s3cret2"}`, ""},
		"elsewhere":          {"/api/x", `{"token":"s3cret","n":1}`, `{"token":"***","n":1}`},
		"cut off": {"/api/x", `{"n":"` + strings.Repeat("x", maxRequest-30) + `","password":"s3cret` + strings.Repeat("y", 100) + `"}`,
			`{"n":"` + strings.Repeat("x", maxRequest-30) + `","password":"***"`},
	} {
		t.Run(name, func(t *testing.T) {
			e := exchangeOf("POST", tt.path, "application/json", tt.body, answer(200, "application/json", `{"token":"s3cret"}`))
			if e.Request != tt.want {
				t.Errorf("request %q, want %q", e.Request, tt.want)
			}
			if all := fmt.Sprintf("%+v", e); strings.Contains(all, "s3cret") || strings.Contains(all, "cookie-secret") {
				t.Errorf("a secret is in the entry: %.300s", all)
			}
		})
	}
}

func TestExchange(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		e := exchangeOf("POST", "/api/x?a=1", "application/json", `{"n":1}`, answer(200, "application/json", `{"ok":true}`))
		if e.Result != store.LogOK || e.Status != 200 || e.Request != "?a=1\n{\"n\":1}" || e.Response != `{"ok":true}` ||
			e.RequestSize != 7 || e.ResponseSize != 11 || e.Truncated || e.Error != "" || e.Stack != "" {
			t.Errorf("entry %+v", e)
		}
	})
	t.Run("refused", func(t *testing.T) {
		e := exchangeOf("POST", "/api/x", "application/json", `{}`, answer(422, "application/json", `{"error":"invalid","field":"code"}`))
		if e.Result != store.LogError || e.Error != "invalid" || !strings.Contains(e.Response, `"field":"code"`) || e.Stack != "" {
			t.Errorf("entry %+v", e)
		}
	})
	t.Run("size limits", func(t *testing.T) {
		e := exchangeOf("POST", "/api/x", "application/json", strings.Repeat("a", 100_000), answer(200, "application/json", strings.Repeat("ü", 100_000)))
		if len(e.Request) != maxRequest || e.RequestSize != 100_000 || len(e.Response) > maxResponse+3 || len(e.Response) < maxResponse-3 ||
			e.ResponseSize != 200_000 || !e.Truncated {
			t.Errorf("request %d of %d, response %d of %d, truncated %v", len(e.Request), e.RequestSize, len(e.Response), e.ResponseSize, e.Truncated)
		}
	})
	t.Run("files", func(t *testing.T) {
		e := exchangeOf("POST", "/api/notes/x", "application/pdf", "%PDF-secret", answer(200, "image/png", "PNGDATA"))
		if e.Request != "(application/pdf, not kept)" || e.RequestSize != 11 || e.Response != "(image/png, not kept)" || e.ResponseSize != 7 || e.Truncated {
			t.Errorf("entry %+v", e)
		}
		e = exchangeOf("POST", "/x", "application/json", "{}", func(w http.ResponseWriter, r *http.Request) {
			From(r.Context()).OmitRequest()
			From(r.Context()).OmitResponse()
			answer(200, "text/plain", "text file")(w, r)
		})
		if e.Request != "(application/json, not kept)" || e.Response != "(text/plain, not kept)" {
			t.Errorf("omitted: %+v", e)
		}
	})
}

func TestHandler(t *testing.T) {
	var out strings.Builder
	log := slog.New(NewHandler(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))).With("role", "child")
	cause := errors.New("connection refused")
	e := exchangeOf("GET", "/api/x", "", "", func(w http.ResponseWriter, r *http.Request) {
		log.DebugContext(r.Context(), "looking", "n", 1)
		log.Info("not for this request")
		log.ErrorContext(r.Context(), "cannot read", "err", fmt.Errorf("find item: %w", cause))
		answer(503, "application/json", `{"error":"unavailable"}`)(w, r)
	})
	if !strings.Contains(e.Debug, "looking") || !strings.Contains(e.Debug, "role=child") || strings.Contains(e.Debug, "not for this") {
		t.Errorf("debug %q", e.Debug)
	}
	if e.Error != "cannot read: find item: connection refused" || !strings.Contains(e.ErrorDetail, "*errors.errorString: connection refused") ||
		!strings.Contains(e.Stack, "TestHandler") {
		t.Errorf("error %q\ndetail %q\nstack %q", e.Error, e.ErrorDetail, e.Stack)
	}
	if !strings.Contains(out.String(), "requestId=r1") || !strings.Contains(out.String(), "not for this request") {
		t.Errorf("terminal: %s", out.String())
	}
}

func TestLevelLimitsDebug(t *testing.T) {
	log := slog.New(NewHandler(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo})))
	rec := New(store.LogJob, "J", "", 0)
	ctx := With(context.Background(), rec)
	log.DebugContext(ctx, "hidden")
	log.InfoContext(ctx, "shown")
	if e := rec.Finish(); strings.Contains(e.Debug, "hidden") || !strings.Contains(e.Debug, "shown") {
		t.Errorf("debug %q", e.Debug)
	}
}

func TestParallelRequestsStayApart(t *testing.T) {
	log := slog.New(NewHandler(slog.NewTextHandler(io.Discard, nil)))
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			rec := New(store.LogJob, "J", fmt.Sprint(i), 0)
			ctx := With(context.Background(), rec)
			for range 200 {
				log.InfoContext(ctx, "line", "of", i)
			}
			e := rec.Finish()
			if n := strings.Count(e.Debug, fmt.Sprintf("of=%d\n", i)); n != 200 || strings.Count(e.Debug, "\n") != 200 {
				t.Errorf("request %d has %d own lines of %d", i, n, strings.Count(e.Debug, "\n"))
			}
		})
	}
	wg.Wait()
}

func TestDebugLines(t *testing.T) {
	log := slog.New(NewHandler(slog.NewTextHandler(io.Discard, nil)))
	rec := New(store.LogJob, "J", "", 0)
	ctx := With(context.Background(), rec)
	for i := range 20_000 {
		log.InfoContext(ctx, "line", "n", i)
	}
	if e := rec.Finish(); strings.Count(e.Debug, "\n") != 20_000 || e.Truncated {
		t.Errorf("%d lines kept, truncated %v; want all 20000", strings.Count(e.Debug, "\n"), e.Truncated)
	}
	long := strings.Repeat("z", 1<<20)
	for range 20 {
		log.InfoContext(ctx, long)
	}
	log.InfoContext(ctx, "the last line")
	e := rec.Finish()
	if len(e.Debug) > maxEntry || !e.Truncated || !strings.HasPrefix(e.Debug, "… 2") || !strings.Contains(e.Debug, "the last line") {
		t.Errorf("%d bytes, truncated %v, starts %.60q", len(e.Debug), e.Truncated, e.Debug)
	}
}

func TestPanicAndFail(t *testing.T) {
	rec := New(store.LogJob, "J", "", 40*time.Millisecond)
	rec.Fail("job failed", errors.Join(errors.New("one"), errors.New("two")))
	e := rec.Finish()
	if e.Result != store.LogError || e.WaitMs != 40 || !strings.Contains(e.ErrorDetail, "two") || e.Stack == "" {
		t.Errorf("entry %+v", e)
	}
	rec.Panic("boom", []byte("where it was"))
	if e = rec.Finish(); e.Error != "panic: boom" || e.Stack != "where it was" {
		t.Errorf("after panic: error %q, stack %q", e.Error, e.Stack)
	}
	var none *Recorder // no recorder in the context
	none.Set(nil)
	none.Fail("x", nil)
	none.OmitResponse()
}

// TestObjects: what is written with the context is in the entry, and a failed
// request names the record it was about.
func TestObjects(t *testing.T) {
	object := func(record, op string) store.LogObject {
		return store.LogObject{List: "mas.item", Record: record, Key: "A", Op: op}
	}
	rec := New(store.LogRequest, "POST /x", "req1", 0)
	if rec.RequestID() != "req1" {
		t.Errorf("request %q", rec.RequestID())
	}
	rec.Attempt("mas.item", "1", "A")
	if e := rec.Finish(); len(e.Objects) != 0 {
		t.Errorf("a successful request names what it did not change: %+v", e.Objects)
	}
	rec.Fail("refused", nil)
	if e := rec.Finish(); len(e.Objects) != 1 || e.Objects[0] != object("1", store.LogOpFailed) || e.Changes != 0 {
		t.Errorf("failed: %d changes, %+v", e.Changes, e.Objects)
	}
	rec.Changed([]store.LogObject{object("1", "update")})
	if e := rec.Finish(); len(e.Objects) != 1 || e.Objects[0].Op != "update" || e.Changes != 1 {
		t.Errorf("changed, then failed: %d changes, %+v", e.Changes, e.Objects)
	}
	rec.Changed(slices.Repeat([]store.LogObject{object("2", "create")}, maxObjects+200))
	if e := rec.Finish(); len(e.Objects) != maxObjects || e.Changes != maxObjects+201 || !e.Truncated {
		t.Errorf("many: %d objects, %d changes, truncated %v", len(e.Objects), e.Changes, e.Truncated)
	}
}

func TestWriter(t *testing.T) {
	discard := slog.New(slog.DiscardHandler)
	t.Run("close writes the rest", func(t *testing.T) {
		var mu sync.Mutex
		n := 0
		w := NewWriter(func(_ context.Context, es []store.LogEntry) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			n += len(es)
			return 0, nil
		}, discard)
		for range 500 {
			w.Write(store.LogEntry{})
		}
		w.Close(5 * time.Second)
		w.Write(store.LogEntry{}) // after Close: ignored
		w.Close(time.Second)
		if n != 500 {
			t.Errorf("%d entries written, want 500", n)
		}
	})
	t.Run("full queue drops without blocking", func(t *testing.T) {
		var out strings.Builder
		w := NewWriter(func(ctx context.Context, es []store.LogEntry) (int, error) {
			<-ctx.Done() // the database hangs
			return len(es), ctx.Err()
		}, slog.New(slog.NewTextHandler(&out, nil)))
		start := time.Now()
		for range 3 * queueSize {
			w.Write(store.LogEntry{})
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("Write blocked for %s", d)
		}
		w.Close(50 * time.Millisecond)
		if !strings.Contains(out.String(), "log entries lost") {
			t.Errorf("the loss is not reported: %s", out.String())
		}
	})
}
