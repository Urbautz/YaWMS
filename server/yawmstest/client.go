package yawmstest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Row is a row of a list as the API answers it. Numbers are json.Number.
type Row = map[string]any

// Session is a logged-in browser session of the test instance: its own
// cookie jar, so its own Child, as the step's user in the step's role.
type Session struct {
	base       string
	client     *http.Client
	User, Role string

	mu  sync.Mutex
	rec *recorder
}

// APIError is an answer that is not a success.
type APIError struct {
	Method, Path string
	Status       int
	Request      string // the request body, shortened
	Body         string // the answer, shortened
	Code         string // its "error"
	answer       map[string]any
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, e.Body)
	if e.Request != "" {
		s += "\n  request: " + e.Request
	}
	return s
}

// Fields are the refused fields of an "invalid" answer.
func (e *APIError) Fields() map[string]any {
	f, _ := e.answer["fields"].(map[string]any)
	return f
}

// Completed is a workflow run step that a save or action completed.
type Completed struct {
	Run      string `json:"run"`
	Workflow string `json:"workflow"`
	Step     string `json:"step"`
	Title    string `json:"title"`
	RunDone  bool   `json:"runDone"`
}

// Reply is the answer of a save or an action.
type Reply struct {
	Row       Row         `json:"row"`
	Secret    string      `json:"secret"`
	Report    string      `json:"report"` // of an action that reports what it did
	Completed []Completed `json:"completed"`
}

// QueryResult is the answer of a list query.
type QueryResult struct {
	Rows  []Row `json:"rows"`
	Total int64 `json:"total"`
}

func newSession(base, user, role string) *Session {
	jar, _ := cookiejar.New(nil)
	return &Session{base: base, User: user, Role: role, client: &http.Client{Jar: jar, Timeout: 2 * time.Minute}}
}

// Login logs a new session in. It reports whether the password must be
// changed first.
func Login(ctx context.Context, base, user, password string) (*Session, bool, error) {
	s := newSession(base, user, "")
	var res struct {
		MustChangePassword bool `json:"mustChangePassword"`
	}
	if err := s.do(ctx, http.MethodPost, "/login", map[string]string{"username": user, "password": password}, &res); err != nil {
		return nil, false, err
	}
	return s, res.MustChangePassword, nil
}

// ChangePassword sets a new password.
func (s *Session) ChangePassword(ctx context.Context, current, next string) error {
	return s.do(ctx, http.MethodPost, "/api/password", map[string]string{"currentPassword": current, "newPassword": next}, nil)
}

// Select chooses the warehouse, role and company (store.AnyCompany: any).
func (s *Session) Select(ctx context.Context, warehouse, role, company string) error {
	if err := s.do(ctx, http.MethodPost, "/api/session/selection",
		map[string]string{"warehouse": warehouse, "role": role, "company": company}, nil); err != nil {
		return err
	}
	s.Role = role
	return nil
}

// Query runs a list query.
func (s *Session) Query(ctx context.Context, list string, q map[string]any) (QueryResult, error) {
	var res QueryResult
	if _, ok := q["aggregate"]; !ok {
		q["aggregate"] = []string{}
	}
	err := s.do(ctx, http.MethodPost, "/api/list/"+list+"/query", q, &res)
	return res, err
}

// Count is the number of rows of list that match filter (nil: all).
func (s *Session) Count(ctx context.Context, list string, filter any) (int64, error) {
	q := map[string]any{"limit": 1}
	if filter != nil {
		q["filter"] = filter
	}
	res, err := s.Query(ctx, list, q)
	return res.Total, err
}

// All returns every row of list that matches filter (nil: all), page by page.
func (s *Session) All(ctx context.Context, list string, filter any) ([]Row, error) {
	const page = 500
	var out []Row
	for {
		q := map[string]any{"offset": len(out), "limit": page} // the engine sorts by _id last: stable pages
		if filter != nil {
			q["filter"] = filter
		}
		res, err := s.Query(ctx, list, q)
		if err != nil {
			return nil, err
		}
		out = append(out, res.Rows...)
		if len(res.Rows) < page || int64(len(out)) >= res.Total {
			return out, nil
		}
	}
}

// Row reads one row.
func (s *Session) Row(ctx context.Context, list, id string) (Row, error) {
	var res struct {
		Row Row `json:"row"`
	}
	err := s.do(ctx, http.MethodGet, "/api/list/"+list+"/row/"+url.PathEscape(id), nil, &res)
	return res.Row, err
}

// Create saves a new row with values.
func (s *Session) Create(ctx context.Context, list string, values map[string]any) (Reply, error) {
	return s.Save(ctx, list, "", 0, values)
}

// Save saves values: a new row without id, else a change of the row at version.
func (s *Session) Save(ctx context.Context, list, id string, version int64, values map[string]any) (Reply, error) {
	body := map[string]any{"values": values}
	if id != "" {
		body["id"], body["version"] = id, version
	}
	var res Reply
	err := s.do(ctx, http.MethodPost, "/api/list/"+list+"/save", body, &res)
	return res, err
}

// Change saves values on the row r (by its id and version).
func (s *Session) Change(ctx context.Context, list string, r Row, values map[string]any) (Reply, error) {
	return s.Save(ctx, list, Str(r["id"]), Int(r["version"]), values)
}

// Action runs the action name on the row r with params.
func (s *Session) Action(ctx context.Context, list, name string, r Row, params any) (Reply, error) {
	body := map[string]any{"id": Str(r["id"]), "version": Int(r["version"])}
	if params != nil {
		body["params"] = params
	}
	var res Reply
	err := s.do(ctx, http.MethodPost, "/api/list/"+list+"/action/"+name, body, &res)
	return res, err
}

// Collections reads the definitions of the collections (/api/collections).
func (s *Session) Collections(ctx context.Context) ([]CollectionInfo, error) {
	var res struct {
		Collections []CollectionInfo `json:"collections"`
	}
	err := s.do(ctx, http.MethodGet, "/api/collections", nil, &res)
	return res.Collections, err
}

// CollectionInfo is a collection as /api/collections lists it.
type CollectionInfo struct {
	Collection string                  `json:"collection"`
	System     bool                    `json:"system"`
	Custom     *store.CustomCollection `json:"custom"`
}

// SaveCollection saves the definition of a collection.
func (s *Session) SaveCollection(ctx context.Context, c store.CustomCollection) (store.CustomCollection, error) {
	var res struct {
		Custom store.CustomCollection `json:"custom"`
	}
	err := s.do(ctx, http.MethodPost, "/api/collections/save", c, &res)
	return res.Custom, err
}

func (s *Session) recorder() *recorder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec
}

func (s *Session) setRecorder(r *recorder) {
	s.mu.Lock()
	s.rec = r
	s.mu.Unlock()
}

const maxShown = 2000

func shorten(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > maxShown {
		return s[:maxShown] + " …"
	}
	return s
}

// do sends a request with the JSON body in (none if nil) and decodes the
// answer into out (if not nil).
func (s *Session) do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", s.base) // same origin: Mum's cross-origin protection
	start := time.Now()
	resp, err := s.client.Do(req)
	if r := s.recorder(); r != nil {
		r.add(time.Since(start))
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	if resp.StatusCode >= 300 {
		e := &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: shorten(b)}
		if path != "/login" && !strings.HasPrefix(path, "/api/password") {
			e.Request = shorten(body) // never the passwords
		}
		_ = json.Unmarshal(b, &e.answer)
		e.Code, _ = e.answer["error"].(string)
		return e
	}
	if out == nil || len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s %s: decode the answer: %w", method, path, err)
	}
	return nil
}

// IsAPIError reports whether err is an answer with the error code.
func IsAPIError(err error, code string) bool {
	var e *APIError
	return errors.As(err, &e) && e.Code == code
}

// Str is v as a string ("" for nil).
func Str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

// Int is v as a whole number (0 if it is none).
func Int(v any) int64 {
	switch x := v.(type) {
	case json.Number:
		n, _ := x.Int64()
		return n
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	}
	return 0
}

// Bool is v as a yes/no (false if it is none).
func Bool(v any) bool {
	b, _ := v.(bool)
	return b
}

// Filter helpers: conditions of the list filter (list/filter.go).

// Is is the condition "field op value".
func Is(field, op string, value any) map[string]any {
	return map[string]any{"field": field, "op": op, "value": value}
}

// And is the condition that all items hold.
func And(items ...any) map[string]any { return map[string]any{"op": "and", "items": items} }

// Meta returns the names of the fields of list.
func (s *Session) Meta(ctx context.Context, list string) ([]string, error) {
	var res struct {
		Fields []struct {
			Name string `json:"name"`
		} `json:"fields"`
	}
	if err := s.do(ctx, http.MethodGet, "/api/list/"+list+"/meta", nil, &res); err != nil {
		return nil, err
	}
	var names []string
	for _, f := range res.Fields {
		names = append(names, f.Name)
	}
	return names, nil
}

// In is the condition "field is one of values".
func In(field string, values ...any) map[string]any {
	return map[string]any{"field": field, "op": "in", "values": values}
}
