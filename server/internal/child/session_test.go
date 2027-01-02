package child

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// fakeBackend is an in-memory backend: one session, one user.
type fakeBackend struct {
	mu          sync.Mutex
	session     store.Session
	user        store.User
	password    string
	minLength   int
	options     store.SelectionOptions
	saved       *store.Selection
	roles       map[string][]string // permissions by role code
	actor       string
	fail        error // returned by every call if set
	closed      bool
	listSaves   []list.SaveRequest       // ListSave calls (lists_test.go)
	listDeletes []list.DeleteRequest     // ListDelete calls
	views       []store.SavedView        // saved views and filters (views_test.go)
	history     []store.CommandEntry     // command bar history
	notes       []fakeNote               // comments and documents (notes_test.go)
	custom      []store.CustomCollection // base.collection (collections_test.go)
	logs        []store.LogEntry         // transaction log (translog_test.go)
	job         func(ctx context.Context, log *slog.Logger) (string, error)
}

func (f *fakeBackend) Catalog(context.Context) (*list.Catalog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return testCatalog(f.custom), f.fail
}

// testCatalog holds the lists with the given definitions.
func testCatalog(custom []store.CustomCollection) *list.Catalog {
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		panic(err)
	}
	return list.NewCatalog(store.Customize(defs, custom), slices.Clone(custom))
}

func (f *fakeBackend) Session(_ context.Context, id string) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return store.Session{}, f.fail
	}
	if id != f.session.SessionID {
		return store.Session{}, store.ErrNotFound
	}
	return f.session, nil
}

func (f *fakeBackend) User(_ context.Context, id bson.ObjectID) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return store.User{}, f.fail
	}
	if id != f.user.ID {
		return store.User{}, store.ErrNotFound
	}
	return f.user, nil
}

func (f *fakeBackend) PasswordMinLength(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.minLength, f.fail
}

func (f *fakeBackend) ChangePassword(_ context.Context, id bson.ObjectID, current, next, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	if id != f.user.ID || current != f.password {
		return store.ErrWrongPassword
	}
	if err := store.CheckNewPassword(current, next, f.minLength); err != nil {
		return err
	}
	f.password, f.user.MustChangePassword, f.actor = next, false, actor
	return nil
}

func (f *fakeBackend) SetPasswordChanged(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == f.session.SessionID {
		f.session.MustChangePassword = false
	}
	return f.fail
}

func (f *fakeBackend) Options(_ context.Context, u store.User, _ string) (store.SelectionOptions, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.options, f.fail
}

func (f *fakeBackend) RolePermissions(_ context.Context, role string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	p, ok := f.roles[role]
	if !ok {
		return nil, store.ErrNotFound
	}
	return p, nil
}

func (f *fakeBackend) SaveSelection(_ context.Context, id string, userID bson.ObjectID, sel store.Selection, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	if id != f.session.SessionID || userID != f.user.ID {
		return store.ErrNotFound
	}
	f.saved, f.actor = &sel, actor
	return nil
}

func (f *fakeBackend) SavePreferences(_ context.Context, userID bson.ObjectID, p store.Preferences, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	if userID != f.user.ID {
		return store.ErrNotFound
	}
	if err := p.Check(); err != nil {
		return err
	}
	f.user.Preferences, f.actor = &p, actor
	return nil
}

func (f *fakeBackend) SetFavorite(_ context.Context, userID bson.ObjectID, id string, favorite bool, actor string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	if userID != f.user.ID {
		return nil, store.ErrNotFound
	}
	if _, ok := auth.ItemByID(id); favorite && !ok {
		return nil, store.ErrUnknownMenuPoint
	}
	has := slices.Contains(f.user.Favorites, id)
	switch {
	case favorite && !has && len(f.user.Favorites) >= store.MaxFavorites:
		return nil, store.ErrTooManyFavorites
	case favorite && !has:
		f.user.Favorites = append(slices.Clone(f.user.Favorites), id)
	case !favorite && has:
		f.user.Favorites = slices.DeleteFunc(slices.Clone(f.user.Favorites), func(s string) bool { return s == id })
	}
	f.actor = actor
	return slices.Clone(f.user.Favorites), nil
}

func (f *fakeBackend) AddToScratchpad(_ context.Context, userID bson.ObjectID, e store.ScratchpadEntry, actor string) ([]store.ScratchpadEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	if userID != f.user.ID {
		return nil, store.ErrNotFound
	}
	if len(e.Remark) > 500 {
		return nil, &store.ScratchpadError{Field: "remark"}
	}
	rest := slices.DeleteFunc(slices.Clone(f.user.Scratchpad), func(x store.ScratchpadEntry) bool { return x.List == e.List && x.ID == e.ID })
	if len(rest) >= store.MaxScratchpad {
		return nil, store.ErrScratchpadFull
	}
	f.user.Scratchpad, f.actor = append([]store.ScratchpadEntry{e}, rest...), actor
	return slices.Clone(f.user.Scratchpad), nil
}

func (f *fakeBackend) RemoveFromScratchpad(_ context.Context, userID bson.ObjectID, list, id, actor string) ([]store.ScratchpadEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	f.user.Scratchpad = slices.DeleteFunc(slices.Clone(f.user.Scratchpad), func(x store.ScratchpadEntry) bool { return x.List == list && x.ID == id })
	f.actor = actor
	return slices.Clone(f.user.Scratchpad), nil
}

func (f *fakeBackend) InsertLogs(_ context.Context, entries []store.LogEntry) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logs = append(f.logs, entries...)
	return 0, nil
}

func (f *fakeBackend) RunJobs(ctx context.Context, log *slog.Logger, _ string) (string, error) {
	return f.job(ctx, log)
}

func (f *fakeBackend) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

func newFake() *fakeBackend {
	uid := bson.NewObjectID()
	return &fakeBackend{
		session: store.Session{SessionID: "s1", UserID: uid, Username: "anna", DisplayName: "Anna <Admin>", MustChangePassword: true},
		user: store.User{ID: uid, Username: "anna", DisplayName: "Anna <Admin>", MustChangePassword: true, Active: true,
			Companies:     []string{store.AccessAll},
			LastSelection: &store.LastSelection{Warehouse: "WH2", Role: "PICK", Device: "FL-1", Company: "ACME"}},
		password:  "initial-pw",
		minLength: 5,
		options: store.SelectionOptions{
			Warehouses: []store.CodeName{{Code: "WH1", Name: "Lager München"}, {Code: "WH2", Name: "Lager Wien"}},
			Companies:  []store.CodeName{{Code: "ACME", Name: "Acme Corp"}},
			Roles: []store.RoleOption{
				{Code: "ADMIN", Name: "Administrator", DeviceTypes: []string{}},
				{Code: "PICK", Name: "Picker", DeviceTypes: []string{"FORKLIFT"}},
			},
			Devices: []store.DeviceOption{{Code: "FL-1", Name: "Forklift 1", DeviceType: "FORKLIFT"}},
		},
	}
}

// useBackend makes bind use b (or fail with err) for the rest of the test.
func useBackend(t *testing.T, b backend, err error) {
	t.Helper()
	orig := openBackend
	openBackend = func(context.Context, *config.Config) (backend, error) { return b, err }
	t.Cleanup(func() { openBackend = orig })
}

// testChild is a Child running in-process over pipes.
type testChild struct {
	t      *testing.T
	enc    *json.Encoder
	out    *bufio.Scanner
	client *http.Client
	done   chan error
}

func startChild(t *testing.T) *testChild {
	t.Helper()
	dir, err := os.MkdirTemp("", "yw") // short: socket paths are limited to ~100 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &testChild{t: t, enc: json.NewEncoder(inW), out: bufio.NewScanner(outR), done: make(chan error, 1)}
	go func() {
		c.done <- Run(context.Background(), &config.Config{RuntimeDir: dir, MongoDatabase: "yawms_test"}, slog.New(slog.DiscardHandler), "t", "1.2.3", inR, outW)
		outW.Close()
	}()
	t.Cleanup(func() { inW.Close() }) // EOF stops the Child
	ready := read(t, c.out)
	c.client = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", ready.Socket)
		},
	}}
	return c
}

// bindUser binds the Child to session s1 of the fake's user.
func (c *testChild) bindUser(f *fakeBackend) {
	c.t.Helper()
	if err := c.enc.Encode(proc.Message{Type: proc.MsgBind, Kind: proc.KindSession, PrincipalID: "s1", Token: "tok",
		UserID: f.user.ID.Hex(), Username: "anna", DisplayName: "Anna <Admin>"}); err != nil {
		c.t.Fatal(err)
	}
	if m := read(c.t, c.out); m.Type != proc.MsgBound {
		c.t.Fatalf("after bind: %+v, want bound", m)
	}
}

// do sends a request as the bound principal; body, if not "", is sent as JSON.
func (c *testChild) do(method, path, body string) (int, string) {
	c.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, "http://child"+path, rd)
	req.Header.Set(proc.HeaderPrincipal, "s1")
	req.Header.Set(proc.HeaderToken, "tok")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (c *testChild) expect(method, path, body string, status int, contains ...string) string {
	c.t.Helper()
	got, text := c.do(method, path, body)
	if got != status {
		c.t.Errorf("%s %s %s: status %d, want %d; body %q", method, path, body, got, status, text)
	}
	for _, s := range contains {
		if !strings.Contains(text, s) {
			c.t.Errorf("%s %s %s: body lacks %q: %q", method, path, body, s, text)
		}
	}
	return text
}

// TestSessionFlow walks a logged-in session through all steps: change the
// password, choose warehouse, role and device, then the home page.
func TestSessionFlow(t *testing.T) {
	f := newFake()
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)

	// 1. The password must be changed first; nothing else is possible.
	for _, p := range []string{"/", "/select", "/password"} {
		body := c.expect("GET", p, "", http.StatusOK, "Change your password", `data-min-length="5"`, "At least 5 characters",
			"Anna &lt;Admin&gt;", `value="anna"`, `/assets/password.js`, `data-required="true"`, "before you continue")
		if strings.Contains(body, "{{") || strings.Contains(body, `href="/">Cancel`) {
			t.Errorf("%s: unexpanded template or Cancel offered: %q", p, body)
		}
	}
	c.expect("GET", "/api/session/options", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusConflict)
	c.expect("GET", "/api/password", "", http.StatusMethodNotAllowed)
	if got, _ := c.do("POST", "/api/password", ""); got != http.StatusUnsupportedMediaType {
		t.Errorf("POST without JSON: status %d, want 415", got)
	}
	c.expect("POST", "/api/password", `{"currentPassword":`, http.StatusBadRequest, `"malformed"`)
	c.expect("POST", "/api/password", `{"currentPassword":"nope","newPassword":"secret-1"}`, http.StatusUnprocessableEntity, `"wrongPassword"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"äöü1"}`, http.StatusUnprocessableEntity,
		`"tooShort"`, `"minLength":5`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"initial-pw"}`, http.StatusUnprocessableEntity, `"unchanged"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"äöüßx"}`, http.StatusNoContent)
	if f.password != "äöüßx" || f.session.MustChangePassword || f.actor != "user:anna" {
		t.Errorf("after change: password %q, session must change %v, actor %q", f.password, f.session.MustChangePassword, f.actor)
	}

	// 2. Choose the workplace; the last choice is preselected.
	c.expect("GET", "/", "", http.StatusOK, "Choose your workplace", `/assets/select.js`, `id="warehouse"`)
	if body := c.expect("GET", "/select", "", http.StatusOK, "Choose your workplace"); strings.Contains(body, `href="/">Cancel`) {
		t.Error("Cancel offered before a choice was made")
	}
	var opts struct {
		store.SelectionOptions
		Selected selectionCodes `json:"selected"`
	}
	if err := json.Unmarshal([]byte(c.expect("GET", "/api/session/options", "", http.StatusOK)), &opts); err != nil {
		t.Fatal(err)
	}
	if len(opts.Warehouses) != 2 || len(opts.Companies) != 1 || len(opts.Roles) != 2 || len(opts.Devices) != 1 ||
		opts.Selected != (selectionCodes{Warehouse: "WH2", Role: "PICK", Device: "FL-1", Company: "ACME"}) {
		t.Errorf("options = %+v", opts)
	}
	for _, bad := range []struct{ body, field, reason string }{
		{`{"warehouse":"WH9","role":"ADMIN"}`, "warehouse", "invalid"},
		{`{"warehouse":"","role":"ADMIN"}`, "warehouse", "required"},
		{`{"warehouse":"WH1","role":"BOSS"}`, "role", "invalid"},
		{`{"warehouse":"WH1","role":"PICK"}`, "device", "required"},
		{`{"warehouse":"WH1","role":"PICK","device":"FL-9"}`, "device", "invalid"},
		{`{"warehouse":"WH1","role":"ADMIN","device":"FL-1"}`, "device", "invalid"},
		{`{"warehouse":"WH1","role":"ADMIN","company":"BETA"}`, "company", "invalid"},
	} {
		c.expect("POST", "/api/session/selection", bad.body, http.StatusUnprocessableEntity,
			`"invalidSelection"`, `"field":"`+bad.field+`"`, `"reason":"`+bad.reason+`"`)
	}
	if f.saved != nil {
		t.Fatalf("invalid choice saved: %+v", f.saved)
	}
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"PICK","device":"FL-1","company":"ACME"}`, http.StatusNoContent)
	want := store.Selection{Warehouse: store.CodeName{Code: "WH1", Name: "Lager München"},
		Role: store.CodeName{Code: "PICK", Name: "Picker"}, Device: &store.CodeName{Code: "FL-1", Name: "Forklift 1"},
		Company: store.CodeName{Code: "ACME", Name: "Acme Corp"}}
	if f.saved == nil || f.saved.Warehouse != want.Warehouse || f.saved.Role != want.Role || *f.saved.Device != *want.Device ||
		f.saved.Company != want.Company {
		t.Errorf("saved %+v, want %+v", f.saved, want)
	}

	// 3. Home: the app with the main menu, showing the choice; the menu
	// changes it (POST /api/session/selection) and offers /password.
	body := c.expect("GET", "/", "", http.StatusOK, "Anna &lt;Admin&gt;", `id="main-menu"`, `/assets/app.css`, `/assets/home.js`,
		`id="menu-warehouse" input-id="menu-warehouse-input" icon="warehouse" label="Warehouse" show="code" initial-value="WH1" initial-label="Lager München">`,
		`id="menu-company" input-id="menu-company-input" icon="domain" label="Company" show="code" initial-value="ACME" initial-label="Acme Corp">`,
		`initial-value="PICK" initial-label="Picker">`, `initial-value="FL-1" initial-label="Forklift 1">`,
		`<p class="menu-popup-user">anna</p>`, `href="/password"`, `id="logout"`,
		// tab rail, work area, message bar, and the start page of a new tab
		`id="tablist" role="tablist"`, `id="tab-new"`, `<main class="workarea" id="main"`, `id="msgbar"`, `<template id="tab-start">`, `<template id="tab-function">`,
		// the instance and the version, in the message bar
		`<span class="msgbar-instance" title="Instance · version">yawms_test · 1.2.3</span>`)
	if strings.Contains(body, "{{") || strings.Contains(body, "login.css") {
		t.Errorf("home: unexpanded template or card styles: %q", body)
	}
	// Changing the password voluntarily: the same page, with Cancel.
	c.expect("GET", "/password", "", http.StatusOK, "Change your password", `data-required="false"`, `href="/">Cancel`, "Signed in as Anna &lt;Admin&gt;")
	c.expect("GET", "/select", "", http.StatusOK, "Choose your workplace", `href="/">Cancel`)
	c.expect("GET", "/api/session/options", "", http.StatusOK, `"selected":{"warehouse":"WH1","role":"PICK","device":"FL-1","company":"ACME"}`)
	// No company: any.
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH2","role":"ADMIN"}`, http.StatusNoContent)
	if f.saved.Device != nil || f.saved.Company != (store.CodeName{Code: store.AnyCompany}) {
		t.Errorf("device kept for a role without devices, or not any company: %+v", f.saved)
	}
	c.expect("GET", "/", "", http.StatusOK, `initial-value="WH2" initial-label="Lager Wien">`, `initial-value="ADMIN" initial-label="Administrator">`,
		`initial-value="*" initial-label="All your companies" initial-short="Any">`,
		// a role without devices: the device field starts hidden
		`id="menu-device" input-id="menu-device-input" icon="devices" label="Device" show="code" hidden>`)
	c.expect("POST", "/api/password", `{"currentPassword":"äöüßx","newPassword":"again-pw"}`, http.StatusNoContent)
	c.expect("GET", "/", "", http.StatusOK, `id="tablist"`) // a voluntary change leaves the choice as it is

	c.expect("GET", "/nope", "", http.StatusNotFound)
	c.expect("GET", "/api/nope", "", http.StatusNotFound)
	c.expect("GET", "/assets/select.js", "", http.StatusOK)
}

// TestPasswordAttempts: after maxWrongPasswords wrong current passwords the
// session refuses further attempts, even the right one.
func TestPasswordAttempts(t *testing.T) {
	f := newFake()
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)
	for range maxWrongPasswords {
		c.expect("POST", "/api/password", `{"currentPassword":"nope","newPassword":"secret-1"}`, http.StatusUnprocessableEntity)
	}
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"secret-1"}`, http.StatusTooManyRequests, `"tooManyAttempts"`)
	if f.password != "initial-pw" {
		t.Error("password changed after too many attempts")
	}
}

// TestNoPasswordChange: a session that need not change the password starts
// with the choice; one already chosen goes straight home.
func TestNoPasswordChange(t *testing.T) {
	f := newFake()
	f.session.MustChangePassword = false
	f.session.Warehouse = &store.CodeName{Code: "WH1", Name: "Lager München"}
	f.session.Role = &store.CodeName{Code: "ADMIN", Name: "Administrator"}
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)
	c.expect("GET", "/", "", http.StatusOK, `id="tablist"`, `initial-value="WH1" initial-label="Lager München">`)

	// The user was deactivated meanwhile.
	f.mu.Lock()
	f.user.Active = false
	f.mu.Unlock()
	c.expect("GET", "/api/session/options", "", http.StatusForbidden, `"userInactive"`)

	// The database is down.
	f.mu.Lock()
	f.user.Active, f.fail = true, errors.New("down")
	f.mu.Unlock()
	c.expect("GET", "/api/session/options", "", http.StatusServiceUnavailable, `"unavailable"`)
}

// TestPreferences: the user's settings are read and saved through
// /api/preferences and embedded in the home page.
func TestPreferences(t *testing.T) {
	f := newFake()
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)
	const valid = `{"decimalSeparator":",","thousandsSeparator":".","currencyPosition":"after","currencySpace":true,` +
		`"currencyDecimals":"currency","currencyNegative":"trailing","dateFormat":"DD.MM.YYYY","timeFormat":"24h",` +
		`"showSeconds":true,"timeZone":"Europe/Vienna","weightUnit":"lb","lengthUnit":"in"}`

	// Not before the password is changed.
	c.expect("GET", "/api/preferences", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/preferences", valid, http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("GET", "/api/languages", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)

	// None saved yet: null, and the page embeds null. No selection is needed.
	c.expect("GET", "/api/preferences", "", http.StatusOK, `{"preferences":null}`)
	c.expect("PUT", "/api/preferences", valid, http.StatusMethodNotAllowed)
	c.expect("POST", "/api/preferences", strings.Replace(valid, `"thousandsSeparator":"."`, `"thousandsSeparator":","`, 1),
		http.StatusUnprocessableEntity, `"invalidPreferences"`, `"field":"thousandsSeparator"`)
	c.expect("POST", "/api/preferences", strings.Replace(valid, "Europe/Vienna", "Mars/Olympus", 1),
		http.StatusUnprocessableEntity, `"field":"timeZone"`)
	c.expect("POST", "/api/preferences", `{"decimalSeparator":","}`, http.StatusUnprocessableEntity, `"invalidPreferences"`)
	if f.user.Preferences != nil {
		t.Fatalf("invalid preferences saved: %+v", f.user.Preferences)
	}
	c.expect("POST", "/api/preferences", valid, http.StatusNoContent)
	if p := f.user.Preferences; p == nil || p.WeightUnit != "lb" || p.TimeZone != "Europe/Vienna" || !p.ShowSeconds || f.actor != "user:anna" {
		t.Fatalf("saved %+v by %q", p, f.actor)
	}
	c.expect("GET", "/api/preferences", "", http.StatusOK, `"weightUnit":"lb"`, `"currencyNegative":"trailing"`)
	c.expect("POST", "/api/preferences", strings.Replace(valid, `"lengthUnit":"in"`, `"lengthUnit":"in","contentLanguage":"DE"`, 1),
		http.StatusUnprocessableEntity, `"field":"contentLanguage"`)
	c.expect("POST", "/api/preferences", strings.Replace(valid, `"lengthUnit":"in"`, `"lengthUnit":"in","contentLanguage":"pt-br"`, 1), http.StatusNoContent)
	if p := f.user.Preferences; p == nil || p.ContentLanguage != "pt-br" {
		t.Fatalf("content language: %+v", p)
	}

	// The languages to choose from for texts in several languages.
	c.expect("POST", "/api/languages", "", http.StatusMethodNotAllowed)
	c.expect("GET", "/api/languages", "", http.StatusOK, `{"languages":[{"code":"en","name":"English"},{"code":"de","name":"German"}]}`)

	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusNoContent)
	c.expect("GET", "/", "", http.StatusOK, `<script type="application/json" id="preferences">`, `"timeZone":"Europe/Vienna"`, `"lengthUnit":"in"`)

	f.mu.Lock()
	f.user.Active = false
	f.mu.Unlock()
	c.expect("POST", "/api/preferences", valid, http.StatusForbidden, `"userInactive"`)
}

// TestFavorites: the starred menu points are read and changed through
// /api/favorites and embedded in the home page.
func TestFavorites(t *testing.T) {
	f := newFake()
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)

	// Not before the password is changed.
	c.expect("GET", "/api/favorites", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/favorites", `{"id":"base.user","favorite":true}`, http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)

	// None yet: an empty list, not null. No selection is needed.
	c.expect("GET", "/api/favorites", "", http.StatusOK, `{"favorites":[]}`)
	c.expect("PUT", "/api/favorites", `{"id":"base.user","favorite":true}`, http.StatusMethodNotAllowed)
	c.expect("POST", "/api/favorites", `{"id":"base.user"}`, http.StatusBadRequest, `"malformed"`)
	c.expect("POST", "/api/favorites", `{"favorite":true}`, http.StatusBadRequest, `"malformed"`)
	c.expect("POST", "/api/favorites", `{"id":"base.nothing","favorite":true}`, http.StatusUnprocessableEntity, `"unknownMenuPoint"`)
	c.expect("POST", "/api/favorites", `{"id":"base.user","favorite":true}`, http.StatusOK, `{"favorites":["base.user"]}`)
	c.expect("POST", "/api/favorites", `{"id":"base.role","favorite":true}`, http.StatusOK, `{"favorites":["base.user","base.role"]}`)
	c.expect("POST", "/api/favorites", `{"id":"base.user","favorite":false}`, http.StatusOK, `{"favorites":["base.role"]}`)
	if f.actor != "user:anna" {
		t.Errorf("changed by %q", f.actor)
	}
	c.expect("GET", "/api/favorites", "", http.StatusOK, `{"favorites":["base.role"]}`)

	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusNoContent)
	c.expect("GET", "/", "", http.StatusOK, `<script type="application/json" id="favorites">["base.role"]</script>`)

	f.mu.Lock()
	f.user.Favorites = make([]string, store.MaxFavorites)
	f.mu.Unlock()
	c.expect("POST", "/api/favorites", `{"id":"base.user","favorite":true}`, http.StatusUnprocessableEntity, `"tooManyFavorites"`, `"max":50`)

	f.mu.Lock()
	f.user.Active = false
	f.mu.Unlock()
	c.expect("POST", "/api/favorites", `{"id":"base.user","favorite":false}`, http.StatusForbidden, `"userInactive"`)
}

// TestScratchpad: objects are put on and taken off the scratchpad through
// /api/scratchpad, which is embedded in the home page.
func TestScratchpad(t *testing.T) {
	f := newFake()
	f.user.Roles = []string{"PICK", "ADMIN"}
	f.roles = map[string][]string{
		"PICK":  {"base.devicetype:read"},
		"ADMIN": {"*"},
	}
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)
	const dt = `{"op":"add","list":"base.devicetype","id":"665f1c2e9b1d4a0012345678","code":"FORKLIFT","name":"Forklift","remark":"check"}`

	c.expect("GET", "/api/scratchpad", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/scratchpad", dt, http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)

	// Reading needs no selection; adding does (it checks the role's rights).
	c.expect("GET", "/api/scratchpad", "", http.StatusOK, `{"entries":[]}`)
	c.expect("POST", "/api/scratchpad", dt, http.StatusConflict, `"selectionRequired"`)
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH2","role":"PICK","device":"FL-1"}`, http.StatusNoContent)

	c.expect("POST", "/api/scratchpad", `{"op":"move","list":"base.devicetype","id":"x"}`, http.StatusBadRequest, `"malformed"`)
	c.expect("POST", "/api/scratchpad", `{"op":"add","list":"base.devicetype"}`, http.StatusBadRequest, `"malformed"`)
	c.expect("POST", "/api/scratchpad", `{"op":"add","list":"base.nothing","id":"x","code":"x"}`, http.StatusUnprocessableEntity,
		`"invalidEntry"`, `"field":"list"`)
	c.expect("POST", "/api/scratchpad", `{"op":"add","list":"base.device","id":"x","code":"x"}`, http.StatusForbidden, `"forbidden"`)
	c.expect("POST", "/api/scratchpad", `{"op":"add","list":"base.devicetype","id":"x","code":"x","remark":"`+strings.Repeat("x", 501)+`"}`,
		http.StatusUnprocessableEntity, `"field":"remark"`)
	c.expect("POST", "/api/scratchpad", dt, http.StatusOK,
		`{"entries":[{"list":"base.devicetype","listTitle":"Device types","listIcon":"category","id":"665f1c2e9b1d4a0012345678","code":"FORKLIFT","name":"Forklift","remark":"check",`)
	if f.actor != "user:anna" {
		t.Errorf("changed by %q", f.actor)
	}
	c.expect("GET", "/", "", http.StatusOK, `<script type="application/json" id="scratchpad">[{"list":"base.devicetype","listTitle":"Device types"`)

	// Taking off needs no rights on the list.
	f.mu.Lock()
	f.roles["PICK"] = nil
	f.mu.Unlock()
	c.expect("POST", "/api/scratchpad", `{"op":"remove","list":"base.devicetype","id":"665f1c2e9b1d4a0012345678"}`, http.StatusOK, `{"entries":[]}`)

	f.mu.Lock()
	f.roles["PICK"] = []string{"base.devicetype:read"}
	f.user.Scratchpad = make([]store.ScratchpadEntry, store.MaxScratchpad)
	f.mu.Unlock()
	c.expect("POST", "/api/scratchpad", dt, http.StatusUnprocessableEntity, `"scratchpadFull"`, `"max":100`)
}

// TestBindFails: a bind that cannot be served ends the Child with an error,
// so Mum sees the failure at once.
func TestBindFails(t *testing.T) {
	other := newFake()
	other.session.UserID = bson.NewObjectID()
	for _, tc := range []struct {
		name string
		b    backend
		err  error
		m    func(*fakeBackend) proc.Message
	}{
		{"user without id", newFake(), nil, func(*fakeBackend) proc.Message {
			return proc.Message{Type: proc.MsgBind, Kind: proc.KindSession, PrincipalID: "s1", Token: "tok", Username: "anna"}
		}},
		{"database down", nil, errors.New("down"), nil},
		{"session missing", newFake(), nil, func(f *fakeBackend) proc.Message {
			return proc.Message{Type: proc.MsgBind, Kind: proc.KindSession, PrincipalID: "s9", Token: "tok", UserID: f.user.ID.Hex(), Username: "anna"}
		}},
		{"session of another user", other, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useBackend(t, tc.b, tc.err)
			c := startChild(t)
			f, _ := tc.b.(*fakeBackend)
			if f == nil {
				f = newFake()
			}
			m := proc.Message{Type: proc.MsgBind, Kind: proc.KindSession, PrincipalID: "s1", Token: "tok", UserID: f.user.ID.Hex(), Username: "anna"}
			if tc.m != nil {
				m = tc.m(f)
			}
			if err := c.enc.Encode(m); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-c.done:
				if err == nil {
					t.Fatal("Run ended without an error")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Child still running after a failed bind")
			}
			if f, ok := tc.b.(*fakeBackend); ok && tc.m == nil && !f.closed {
				t.Error("backend not closed after a failed bind")
			}
		})
	}
}

// TestMenuAPI: the main menu follows the permissions of the session's role.
func TestMenuAPI(t *testing.T) {
	f := newFake()
	f.user.Roles = []string{"PICK", "ADMIN"}
	f.roles = map[string][]string{
		"PICK":  {"base.user:write.password", "base.warehouse:read"},
		"ADMIN": {"*"},
	}
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)

	c.expect("GET", "/api/menu", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)
	c.expect("GET", "/api/menu", "", http.StatusConflict, `"selectionRequired"`)
	c.expect("POST", "/api/menu", "{}", http.StatusMethodNotAllowed)

	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"PICK","device":"FL-1"}`, http.StatusNoContent)
	var m menuResponse
	if err := json.Unmarshal([]byte(c.expect("GET", "/api/menu", "", http.StatusOK, `"role":"PICK"`)), &m); err != nil {
		t.Fatal(err)
	}
	if m.Areas[0].ID != "base" || len(m.Areas[0].Items) != 2 {
		t.Fatalf("PICK menu: %+v", m.Areas[0])
	}
	var rights []string
	for _, r := range m.Areas[0].Items[1].Rights { // base.user comes after base.warehouse
		rights = append(rights, r.Name)
	}
	if m.Areas[0].Items[0].ID != "base.warehouse" || m.Areas[0].Items[1].ID != "base.user" || strings.Join(rights, ",") != "read,write.password" {
		t.Errorf("PICK items: %+v", m.Areas[0].Items)
	}

	// The chosen role counts, not all roles of the user.
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusNoContent)
	body := c.expect("GET", "/api/menu", "", http.StatusOK, `"role":"ADMIN"`, `"id":"base.config"`, `"write.permissions"`)
	if strings.Count(body, `"name":"write"`) != 29 {
		t.Errorf("ADMIN should have write on all 17 Base, 5 Masterdata, 4 Topology, 2 Workflow and 1 System items: %s", body)
	}

	// A role taken away from the user, or deleted, grants nothing.
	for _, change := range []func(){
		func() { f.user.Roles = []string{"PICK"} },
		func() { f.user.Roles = []string{"PICK", "ADMIN"}; delete(f.roles, "ADMIN") },
	} {
		f.mu.Lock()
		change()
		f.mu.Unlock()
		if body := c.expect("GET", "/api/menu", "", http.StatusOK); strings.Contains(body, `"id":"base"`) {
			t.Errorf("menu without a valid role shows Base: %s", body)
		}
	}

	f.mu.Lock()
	f.fail = errors.New("down")
	f.mu.Unlock()
	c.expect("GET", "/api/menu", "", http.StatusServiceUnavailable, `"unavailable"`)
}
