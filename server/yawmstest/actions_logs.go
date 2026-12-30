package yawmstest

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

func init() {
	register("logs.requests", logsRequests)
	register("logs.rights", logsRights)
	register("logs.cleanup", logsCleanup)
	register("logs.changes", logsChanges)
	register("logs.jobRun", logsJobRun)
}

// findLog waits for the newest entry that matches filter: entries are
// written in the background.
func (t *T) findLog(ctx context.Context, wait time.Duration, filter bson.D) (store.LogEntry, error) {
	var l store.LogEntry
	for deadline := time.Now().Add(wait); ; {
		err := t.DB().Collection(store.CollLogs).FindOne(ctx, filter, options.FindOne().SetSort(bson.D{e("at", -1)})).Decode(&l)
		if err == nil || time.Now().After(deadline) {
			return l, err
		}
		select {
		case <-ctx.Done():
			return l, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// logsRequests: successful, refused and failed requests are logged, with
// their times and without passwords.
func logsRequests(ctx context.Context, t *T) error {
	const wrong = "Wrong-Password-77"
	start := time.Now().Add(-time.Second)
	since := e("at", bson.D{e("$gte", start)})
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	if _, err := s.Query(ctx, "base.warehouse", map[string]any{}); err != nil {
		return err
	}
	l, err := t.findLog(ctx, 5*time.Second, bson.D{since, e("action", "POST /api/list/base.warehouse/query")})
	if err != nil {
		return fmt.Errorf("entry of the query: %w", err)
	}
	t.Check("query: result", "ok", l.Result)
	t.Check("query: user and role", t.Step().User+" "+t.Step().Role, l.User+" "+l.Role)
	t.Expect(l.Status == 200 && l.RequestID != "" && l.SessionID != "" && l.Child != "" && l.RemoteAddr == "127.0.0.1", "query: who and where: %+v", l)
	t.Expect(strings.Contains(l.Response, "WH1") && l.ResponseSize > 0, "the response is kept")
	t.Logf("debug output of the query: %d lines", strings.Count(l.Debug, "\n"))

	_, err = s.Create(ctx, "base.warehouse", map[string]any{"code": "not valid!"})
	t.Expect(err != nil, "an invalid warehouse is refused")
	l, err = t.findLog(ctx, 5*time.Second, bson.D{since, e("action", "POST /api/list/base.warehouse/save")})
	if err != nil {
		return fmt.Errorf("entry of the refused save: %w", err)
	}
	t.Check("refused save: result", "error 422", fmt.Sprintf("%s %d", l.Result, l.Status))
	t.Expect(strings.Contains(l.Request, "not valid!") && l.Error != "" && strings.Contains(l.Response, "fields"), "refused save: request and reason: %q %q", l.Error, l.Response)

	_, _, err = Login(ctx, s.base, "nobody", wrong)
	t.Expect(err != nil, "a wrong login is refused")
	l, err = t.findLog(ctx, 5*time.Second, bson.D{since, e("action", "POST /login"), e("result", "error")})
	if err != nil {
		return fmt.Errorf("entry of the failed login: %w", err)
	}
	t.Check("failed login", `nobody 401 {"username":"nobody"}`, fmt.Sprintf("%s %d %s", l.User, l.Status, l.Request))

	// The first request of a session waits for its Child.
	n := newSession(s.base, "", "")
	if err := n.do(ctx, http.MethodGet, "/api/menu", nil, nil); err == nil {
		t.Expect(false, "the menu without a login is refused")
	}
	l, err = t.findLog(ctx, 5*time.Second, bson.D{since, e("action", "GET /api/menu"), e("status", 401)})
	if err != nil {
		return fmt.Errorf("entry of the first request: %w", err)
	}
	t.Expect(l.WaitMs > 0, "the first request waited for its Child: %d ms", l.WaitMs)
	t.Metric("wait for a new Child (ms)", l.WaitMs)

	// No password anywhere, not even that of the setup.
	cur, err := t.DB().Collection(store.CollLogs).Find(ctx, bson.D{})
	if err != nil {
		return err
	}
	var all []bson.Raw
	if err := cur.All(ctx, &all); err != nil {
		return err
	}
	bad := 0
	for _, d := range all {
		for _, pw := range []string{wrong, "Test-admin-1", "Test-clerk-1", s.cookie()} {
			if pw != "" && strings.Contains(string(d), pw) {
				bad++
			}
		}
	}
	t.Check("entries with a password or session token", 0, bad)
	t.Metric("entries", len(all))
	return nil
}

// cookie is the session token of s.
func (s *Session) cookie() string {
	req, err := http.NewRequest(http.MethodGet, s.base, nil)
	if err != nil {
		return ""
	}
	for _, c := range s.client.Jar.Cookies(req.URL) {
		return c.Value
	}
	return ""
}

// logsRights: the menu point Logs lists the entries without their long
// texts and shows them in the record; without the right there is none.
func logsRights(ctx context.Context, t *T) error {
	admin, err := t.SessionAs(ctx, "admin", "ADMIN")
	if err != nil {
		return err
	}
	res, err := admin.Query(ctx, store.CollLogs, map[string]any{"limit": 5})
	if err != nil {
		return err
	}
	if !t.Expect(len(res.Rows) > 0, "the list has entries") {
		return nil
	}
	_, has := res.Rows[0]["response"]
	t.Expect(!has, "the list has no long texts")
	row, err := admin.Row(ctx, store.CollLogs, Str(res.Rows[0]["id"]))
	if err != nil {
		return err
	}
	t.Expect(Str(row["action"]) != "", "the record opens")
	res, err = admin.Query(ctx, store.CollLogs, map[string]any{"filter": Is("result", "eq", "error")})
	if err != nil {
		return err
	}
	ok := len(res.Rows) > 0
	for _, r := range res.Rows {
		ok = ok && Str(r["result"]) == "error"
	}
	t.Expect(ok, "filter by result")
	err = admin.do(ctx, http.MethodPost, "/api/list/"+store.CollLogs+"/save", map[string]any{"values": map[string]any{"action": "x"}}, nil)
	t.Expect(err != nil, "nobody writes the log: %v", err)
	l, err := t.findLog(ctx, 5*time.Second, bson.D{e("action", "POST /api/list/sys.logs/query"), e("result", "ok")})
	if err != nil {
		return err
	}
	t.Expect(l.ResponseSize > 0 && strings.HasSuffix(l.Response, "not kept)"), "the log does not contain itself: %.80q", l.Response)

	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	var menu map[string]any
	if err := s.do(ctx, http.MethodGet, "/api/menu", nil, &menu); err != nil {
		return err
	}
	t.Expect(!strings.Contains(fmt.Sprint(menu), store.CollLogs), "no menu point without the right")
	_, err = s.Query(ctx, store.CollLogs, map[string]any{})
	t.Expect(err != nil && strings.Contains(err.Error(), " 403 "), "the API refuses without the right: %v", err)
	return nil
}

// logsChanges: the history of a changed record names the request, whose log
// entry names the record; a failed change is found by the record too; a role
// without the log gets no request in the history.
func logsChanges(ctx context.Context, t *T) error {
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	rows, err := s.All(ctx, store.CollWarehouse, Is("code", "eq", "WH1"))
	if err != nil || len(rows) != 1 {
		return fmt.Errorf("warehouse WH1: %d rows, %w", len(rows), err)
	}
	id := Str(rows[0]["id"])
	r, err := s.Change(ctx, store.CollWarehouse, rows[0], map[string]any{"name": "Logged"})
	if err != nil {
		return err
	}
	type history struct {
		Entries []struct {
			Version   int64  `json:"version"`
			RequestID string `json:"requestId"`
		} `json:"entries"`
	}
	path := "/api/list/" + store.CollWarehouse + "/history/" + id
	var h history
	if err := s.do(ctx, http.MethodGet, path, nil, &h); err != nil {
		return err
	}
	if !t.Expect(len(h.Entries) > 0 && h.Entries[0].RequestID != "", "the history names the request") {
		return nil
	}
	l, err := t.findLog(ctx, 5*time.Second, bson.D{e("requestId", h.Entries[0].RequestID)})
	if err != nil {
		return fmt.Errorf("entry of the change: %w", err)
	}
	t.Check("objects of the change", fmt.Sprintf("[{base.warehouse %s WH1 update %d}] 1", id, Int(r.Row["version"])), fmt.Sprintf("%v %d", l.Objects, l.Changes))

	_, err = s.Change(ctx, store.CollWarehouse, rows[0], map[string]any{"name": "Stale"})
	t.Expect(IsAPIError(err, "versionConflict"), "a change of an old version is refused: %v", err)
	l, err = t.findLog(ctx, 5*time.Second, bson.D{e("objects.record", id), e("result", store.LogError)})
	if err != nil {
		return fmt.Errorf("entry of the failed change: %w", err)
	}
	t.Check("objects of the failed change", fmt.Sprintf("[{base.warehouse %s WH1 failed 0}] 0", id), fmt.Sprintf("%v %d", l.Objects, l.Changes))
	res, err := s.Query(ctx, store.CollLogs, map[string]any{"filter": Is("objects", "like", "WH1")})
	if err != nil {
		return err
	}
	t.Expect(res.Total >= 2, "the log can be filtered by the object: %d entries", res.Total)

	notes := "/api/notes/" + store.CollWarehouse + "/" + id
	if err := s.do(ctx, http.MethodPost, notes+"/comments", map[string]any{"text": "logged"}, nil); err != nil {
		return err
	}
	type noteHistory struct {
		Changes []struct {
			RequestID string `json:"requestId"`
		} `json:"changes"`
	}
	var n noteHistory
	if err := s.do(ctx, http.MethodGet, notes+"/history", nil, &n); err != nil {
		return err
	}
	t.Expect(len(n.Changes) == 1 && n.Changes[0].RequestID != "", "the history of the comments names the request: %+v", n)

	clerk, err := t.SessionAs(ctx, "clerk", "MASTERDATA")
	if err != nil {
		return err
	}
	n = noteHistory{}
	if err := clerk.do(ctx, http.MethodGet, notes+"/history", nil, &n); err != nil {
		return err
	}
	t.Expect(len(n.Changes) == 1 && n.Changes[0].RequestID == "", "without the right to the log, that of the comments has none: %+v", n)
	h = history{}
	if err := clerk.do(ctx, http.MethodGet, path, nil, &h); err != nil {
		return err
	}
	ok := len(h.Entries) > 0
	for _, x := range h.Entries {
		ok = ok && x.RequestID == ""
	}
	t.Expect(ok, "without the right to the log, the history has no requests")
	return nil
}

// logsJobRun: a run that a cyclic trigger started and that is active.
func logsJobRun(ctx context.Context, t *T) error {
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		return err
	}
	st := store.New(t.DB(), defs)
	code, err := store.StartJobRun(ctx, st, "LOG_CLEANUP_CYCLE")
	if err != nil {
		return err
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	rows, err := s.All(ctx, store.CollWorkflowRun, Is("code", "eq", code))
	if err != nil || len(rows) != 1 {
		return fmt.Errorf("run %s: %d rows, %w", code, len(rows), err)
	}
	t.Check("status", store.RunActive, rows[0]["status"])
	tasks, err := s.Count(ctx, list.ListMyTasks, Is("run", "eq", code))
	if err != nil {
		return err
	}
	t.Check("tasks of the run", int64(0), tasks)
	for _, name := range []string{"cancel", "restart", "retry"} {
		_, err := s.Action(ctx, store.CollWorkflowRun, name, rows[0], map[string]any{"confirmed": true})
		t.Expect(err != nil && strings.Contains(err.Error(), list.ReasonJobRun), "%s is refused: %v", name, err)
	}
	return store.FailJobRun(ctx, st, code, "", "ended by the test")
}

// logsCleanup: the cleanup runs in the changed cycle, deletes what is too
// old, and its runs are logged.
func logsCleanup(ctx context.Context, t *T) error {
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	jobs := func() (int64, error) {
		return t.DB().Collection(store.CollLogs).CountDocuments(ctx, bson.D{e("kind", store.LogJob)})
	}
	if _, err := t.findLog(ctx, 20*time.Second, bson.D{e("kind", store.LogJob)}); err != nil {
		return fmt.Errorf("the first run, due at the start: %w", err)
	}
	before, err := jobs()
	if err != nil {
		return err
	}
	now := time.Now()
	entry := func(result string, age time.Duration) store.LogEntry {
		return store.LogEntry{ID: bson.NewObjectID(), At: now.Add(-age), Result: result, Kind: store.LogRequest, Action: "old " + result}
	}
	if _, err := store.InsertLogs(ctx, t.DB(), []store.LogEntry{entry(store.LogOK, time.Hour), entry(store.LogError, time.Hour)}); err != nil {
		return err
	}
	rows, err := s.All(ctx, store.CollWorkflowTrigger, Is("code", "eq", "LOG_CLEANUP_CYCLE"))
	if err != nil || len(rows) != 1 {
		return fmt.Errorf("the trigger: %d rows, %w", len(rows), err)
	}
	if _, err := s.Change(ctx, store.CollWorkflowTrigger, rows[0], map[string]any{"everyMinutes": 1}); err != nil {
		return err
	}
	for deadline := time.Now().Add(90 * time.Second); ; {
		n, err := jobs()
		if err != nil {
			return err
		}
		if n > before {
			break
		}
		if time.Now().After(deadline) {
			t.Expect(false, "the cleanup runs within a minute of the change")
			return nil
		}
		time.Sleep(time.Second)
	}
	l, err := t.findLog(ctx, time.Second, bson.D{e("kind", store.LogJob)})
	if err != nil {
		return err
	}
	t.Check("run: result", "ok LOG_CLEANUP_CYCLE", l.Result+" "+l.Action)
	t.Expect(l.Child != "" && strings.Contains(l.Response, "deleted 1 successful and 0 failed"), "run: what it did: %q", l.Response)
	t.Metric("wait for the job Child (ms)", l.WaitMs)
	// The run is on record, with what it did.
	runs, err := s.All(ctx, store.CollWorkflowRun, Is("event", "eq", store.EventCycle))
	if err != nil {
		return err
	}
	jobEntries, err := jobs()
	if err != nil {
		return err
	}
	done := 0
	for _, r := range runs {
		steps, err := s.All(ctx, store.CollWorkflowRunStep, Is("run", "eq", Str(r["code"])))
		if err != nil {
			return err
		}
		if r["status"] == store.RunDone && len(steps) == 1 && steps[0]["status"] == store.RunDone && strings.HasPrefix(Str(steps[0]["result"]), "deleted ") {
			done++
		}
	}
	t.Expect(int64(done) >= jobEntries, "each of the %d jobs has a run that is done with its result: %d", jobEntries, done)
	t.Expect(slices.ContainsFunc(l.Objects, func(o store.LogObject) bool { return o.List == store.CollWorkflowRun && o.Op == "update" }),
		"the log entry names the run: %+v", l.Objects)
	for result, want := range map[string]int64{store.LogOK: 0, store.LogError: 1} {
		n, err := t.DB().Collection(store.CollLogs).CountDocuments(ctx, bson.D{e("action", "old "+result)})
		if err != nil {
			return err
		}
		t.Check("old entries left: "+result, want, n)
	}
	return nil
}
