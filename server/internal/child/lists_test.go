package child

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The fake backend's lists: queries are compiled (so invalid ones fail as
// they would on MongoDB) and answer one fixed row; saves are validated and
// recorded. The engine itself is tested in package list.

func (f *fakeBackend) ListQuery(_ context.Context, l *list.List, q list.Query) (list.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return list.Result{}, f.fail
	}
	if _, err := l.Compile(q); err != nil {
		return list.Result{}, err
	}
	return list.Result{Rows: []list.Row{{"id": "r1", "code": "WEB", "version": 1}}, Total: 1}, nil
}

func (f *fakeBackend) ListValues(_ context.Context, l *list.List, q list.ValuesQuery) ([]list.Value, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, _, err := l.CompileValues(q); err != nil {
		return nil, err
	}
	return []list.Value{{Value: "WEB", Count: 1}}, f.fail
}

func (f *fakeBackend) ListRow(_ context.Context, _ *list.List, id, asOf string) (list.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id != "r1" {
		return nil, store.ErrNotFound
	}
	if asOf != "" {
		return list.Row{"id": "r1", "code": "WEB", "version": 1, "asOf": asOf}, f.fail
	}
	return list.Row{"id": "r1", "code": "WEB", "version": 1}, f.fail
}

// ListDelete: r1 at version 1 is deleted; r2 is still in use.
func (f *fakeBackend) ListDelete(_ context.Context, _ *list.List, req list.DeleteRequest, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case req.ID == "r2":
		return &list.InUseError{Uses: []list.Use{{Title: "Devices", Count: 3}}}
	case req.ID != "r1":
		return store.ErrNotFound
	case req.Version != 1:
		return store.ErrVersionConflict
	}
	f.listDeletes = append(f.listDeletes, req)
	f.actor = actor
	return f.fail
}

func (f *fakeBackend) ListHistory(_ context.Context, _ *list.List, id string) (list.HistoryResult, error) {
	if id != "r1" {
		return list.HistoryResult{}, store.ErrNotFound
	}
	return list.HistoryResult{Entries: []list.HistoryEntry{{Version: 1, Op: "create", ChangedBy: "system:dad", Row: list.Row{"id": "r1"}}}}, nil
}

func (f *fakeBackend) ListSave(_ context.Context, l *list.List, req list.SaveRequest, actor string) (list.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	if req.ID != "" && req.Version != 1 {
		return nil, store.ErrVersionConflict
	}
	if _, err := l.Validate(req.Values, req.ID == ""); err != nil {
		return nil, err
	}
	f.listSaves = append(f.listSaves, req)
	f.actor = actor
	return list.Row{"id": "r1", "version": 2}, nil
}

// TestListAPI: routing, permissions of the session's role, and error answers.
func TestListAPI(t *testing.T) {
	f := newFake()
	f.user.Roles = []string{"PICK", "ADMIN"}
	f.roles = map[string][]string{
		"PICK":  {"base.devicetype:read"},
		"ADMIN": {"*"},
	}
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)

	const base = "/api/list/base.devicetype"
	c.expect("GET", base+"/meta", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)
	c.expect("GET", base+"/meta", "", http.StatusConflict, `"selectionRequired"`)

	// Read-only role: meta, query, values and rows, but no save.
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"PICK","device":"FL-1"}`, http.StatusNoContent)
	// Devices refer to device types, but the role may not read them: not offered.
	c.expect("GET", base+"/meta", "", http.StatusOK, `"canWrite":false`, `"name":"maxWeightKg"`, `"ops":[`, `"related":[]`)
	c.expect("POST", base+"/query", `{"filter":{"field":"code","op":"like","value":"W*"}}`, http.StatusOK, `"rows":[{`, `"total":1`)
	c.expect("POST", base+"/query", `{"filter":{"op":"and","items":[{"field":"nope","op":"eq","value":1}]}}`,
		http.StatusUnprocessableEntity, `"invalidFilter"`, `"path":[0]`, `"reason":"unknownField"`)
	c.expect("POST", base+"/values", `{"field":"code"}`, http.StatusOK, `"values":[{"value":"WEB","count":1}]`)
	c.expect("GET", base+"/row/r1", "", http.StatusOK, `"row":{`)
	c.expect("GET", base+"/row/r2", "", http.StatusNotFound, `"notFound"`)
	c.expect("POST", base+"/save", `{"values":{"code":"X","name":"X"}}`, http.StatusForbidden, `"forbidden"`)
	c.expect("POST", base+"/delete", `{"id":"r1","version":1}`, http.StatusForbidden, `"forbidden"`)
	c.expect("GET", base+"/history/r1", "", http.StatusForbidden, `"forbidden"`)
	c.expect("GET", base+"/row/r1?asOf=2026-01-01T00:00:00Z", "", http.StatusForbidden, `"forbidden"`)
	c.expect("POST", base+"/query", `{"asOf":"2026-01-01T00:00:00Z"}`, http.StatusForbidden, `"forbidden"`)
	c.expect("POST", base+"/values", `{"field":"code","asOf":"2026-01-01T00:00:00Z"}`, http.StatusForbidden, `"forbidden"`)

	// History only: history and past states, still no delete.
	f.mu.Lock()
	f.roles["PICK"] = []string{"base.devicetype:history"}
	f.mu.Unlock()
	c.expect("GET", base+"/meta", "", http.StatusOK, `"canWrite":false`, `"canDelete":false`, `"canHistory":true`)
	c.expect("GET", base+"/history/r1", "", http.StatusOK, `"entries":[{"version":1,"op":"create"`)
	c.expect("GET", base+"/history/r9", "", http.StatusNotFound, `"notFound"`)
	c.expect("GET", base+"/row/r1?asOf=2026-01-01T00:00:00Z", "", http.StatusOK, `"asOf":"2026-01-01T00:00:00Z"`)
	c.expect("POST", base+"/query", `{"asOf":"2026-01-01T00:00:00Z"}`, http.StatusOK, `"total":1`)
	c.expect("POST", base+"/query", `{"asOf":"yesterday"}`, http.StatusUnprocessableEntity, `"reason":"invalidAsOf"`)
	c.expect("POST", base+"/delete", `{"id":"r1","version":1}`, http.StatusForbidden, `"forbidden"`)

	// Routing.
	c.expect("GET", "/api/list/base.nothing/meta", "", http.StatusNotFound, `"unknownList"`)
	c.expect("GET", base+"/bogus", "", http.StatusNotFound)
	c.expect("GET", base+"/query", "", http.StatusMethodNotAllowed)
	c.expect("POST", base+"/meta", "{}", http.StatusMethodNotAllowed)
	c.expect("POST", base+"/query", `{"filter":`, http.StatusBadRequest, `"malformed"`)

	// A role without any right on the list.
	f.mu.Lock()
	f.roles["PICK"] = []string{"base.user:read"}
	f.mu.Unlock()
	c.expect("GET", base+"/meta", "", http.StatusForbidden, `"forbidden"`)

	// Admin: save, with validation and version errors.
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusNoContent)
	c.expect("GET", base+"/meta", "", http.StatusOK, `"canWrite":true`, `"canDelete":true`, `"canHistory":true`,
		`"related":[{"list":"base.device","field":"deviceType","title":"Devices"}]`)
	c.expect("POST", base+"/save", `{"values":{"code":"REACH","name":"Reach truck"}}`, http.StatusOK, `"row":{`)
	if len(f.listSaves) != 1 || f.actor != "user:anna" {
		t.Errorf("saves = %+v, actor %q", f.listSaves, f.actor)
	}
	c.expect("POST", base+"/save", `{"values":{"code":"bad","name":""}}`, http.StatusUnprocessableEntity,
		`"invalid"`, `"code":"pattern"`, `"name":"required"`)
	c.expect("POST", base+"/save", `{"id":"r1","version":3,"values":{"name":"x"}}`, http.StatusConflict, `"versionConflict"`)
	c.expect("POST", base+"/delete", `{"id":"r2","version":1}`, http.StatusConflict, `"inUse"`, `"uses":[{"title":"Devices","count":3}]`)
	c.expect("POST", base+"/delete", `{"id":"r1","version":2}`, http.StatusConflict, `"versionConflict"`)
	c.expect("POST", base+"/delete", `{"id":"r1","version":1}`, http.StatusNoContent)
	c.expect("GET", base+"/delete", "", http.StatusMethodNotAllowed)
	if len(f.listDeletes) != 1 {
		t.Errorf("deletes = %+v", f.listDeletes)
	}

	f.mu.Lock()
	f.fail = errors.New("down")
	f.mu.Unlock()
	c.expect("POST", base+"/query", `{}`, http.StatusServiceUnavailable, `"unavailable"`)
}
