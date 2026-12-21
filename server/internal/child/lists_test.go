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

func (f *fakeBackend) ListRow(_ context.Context, _ *list.List, id string) (list.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id != "r1" {
		return nil, store.ErrNotFound
	}
	return list.Row{"id": "r1", "code": "WEB", "version": 1}, f.fail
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
	c.expect("GET", base+"/meta", "", http.StatusOK, `"canWrite":false`, `"name":"maxWeightKg"`, `"ops":[`)
	c.expect("POST", base+"/query", `{"filter":{"field":"code","op":"like","value":"W*"}}`, http.StatusOK, `"rows":[{`, `"total":1`)
	c.expect("POST", base+"/query", `{"filter":{"op":"and","items":[{"field":"nope","op":"eq","value":1}]}}`,
		http.StatusUnprocessableEntity, `"invalidFilter"`, `"path":[0]`, `"reason":"unknownField"`)
	c.expect("POST", base+"/values", `{"field":"code"}`, http.StatusOK, `"values":[{"value":"WEB","count":1}]`)
	c.expect("GET", base+"/row/r1", "", http.StatusOK, `"row":{`)
	c.expect("GET", base+"/row/r2", "", http.StatusNotFound, `"notFound"`)
	c.expect("POST", base+"/save", `{"values":{"code":"X","name":"X"}}`, http.StatusForbidden, `"forbidden"`)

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
	c.expect("GET", base+"/meta", "", http.StatusOK, `"canWrite":true`)
	c.expect("POST", base+"/save", `{"values":{"code":"REACH","name":"Reach truck"}}`, http.StatusOK, `"row":{`)
	if len(f.listSaves) != 1 || f.actor != "user:anna" {
		t.Errorf("saves = %+v, actor %q", f.listSaves, f.actor)
	}
	c.expect("POST", base+"/save", `{"values":{"code":"bad","name":""}}`, http.StatusUnprocessableEntity,
		`"invalid"`, `"code":"pattern"`, `"name":"required"`)
	c.expect("POST", base+"/save", `{"id":"r1","version":3,"values":{"name":"x"}}`, http.StatusConflict, `"versionConflict"`)

	f.mu.Lock()
	f.fail = errors.New("down")
	f.mu.Unlock()
	c.expect("POST", base+"/query", `{}`, http.StatusServiceUnavailable, `"unavailable"`)
}
