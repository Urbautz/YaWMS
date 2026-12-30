package mum

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/password"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// loginFront returns a front whose user store holds anna (active, password
// "secret") and olaf (inactive, same password), and whose sessions are
// stored in memory. It returns the users too, for changes during a test.
func loginFront(t *testing.T) (*front, map[string]store.LoginUser) {
	t.Helper()
	hash, err := password.Hash("secret")
	if err != nil {
		t.Fatal(err)
	}
	users := map[string]store.LoginUser{
		"anna": {ID: bson.NewObjectID(), Username: "anna", DisplayName: "Anna Admin", PasswordHash: hash, Active: true, MustChangePassword: true},
		"olaf": {ID: bson.NewObjectID(), Username: "olaf", PasswordHash: hash, Active: false},
	}
	f := newFront("unused", 10, slog.New(slog.DiscardHandler))
	f.findUser = func(_ context.Context, name string) (store.LoginUser, error) {
		u, ok := users[name]
		if !ok {
			return u, store.ErrNotFound
		}
		return u, nil
	}
	f.persist = &memSessions{m: map[string]store.Session{}}
	return f, users
}

// memSessions is a sessionStore in memory.
type memSessions struct {
	mu   sync.Mutex
	m    map[string]store.Session
	fail error // returned by Create, if set
}

func (m *memSessions) Create(_ context.Context, s store.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.m[s.TokenHash] = s
	return nil
}

func (m *memSessions) Find(_ context.Context, hash string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.m[hash]
	if !ok || !s.ExpiresAt.After(time.Now()) {
		return s, store.ErrNotFound
	}
	return s, nil
}

func (m *memSessions) Touch(_ context.Context, hash string, lastSeen, expires time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.m[hash]; ok {
		s.LastSeenAt, s.ExpiresAt = lastSeen, expires
		m.m[hash] = s
	}
	return nil
}

func (m *memSessions) Delete(_ context.Context, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, hash)
	return nil
}

func (m *memSessions) Ended(_ context.Context, hashes []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, h := range hashes {
		if _, ok := m.m[h]; !ok {
			out = append(out, h)
		}
	}
	return out, nil
}

func (m *memSessions) len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.m)
}

// post sends a JSON POST from client 10.0.0.1 to f; mod may change the request first.
func post(f *front, path, body string, mod func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://yawms.test"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.0.0.1:50000"
	if mod != nil {
		mod(req)
	}
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	return rec
}

func withCookie(token string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: token}) }
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == SessionCookie {
			return ck
		}
	}
	return nil
}

func TestLoginRejects(t *testing.T) {
	f, _ := loginFront(t)
	cases := []struct {
		name string
		body string
		mod  func(*http.Request)
		want int
	}{
		{"GET", "", func(r *http.Request) { r.Method = http.MethodGet }, http.StatusMethodNotAllowed},
		{"form post", "username=anna&password=secret", func(r *http.Request) {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}, http.StatusUnsupportedMediaType},
		{"cross-site", `{"username":"anna","password":"secret"}`, func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}, http.StatusForbidden},
		{"other origin", `{"username":"anna","password":"secret"}`, func(r *http.Request) {
			r.Header.Set("Origin", "http://evil.test")
		}, http.StatusForbidden},
		{"malformed", `{"username":`, nil, http.StatusBadRequest},
		{"wrong password", `{"username":"anna","password":"nope"}`, nil, http.StatusUnauthorized},
		{"unknown user", `{"username":"nobody","password":"secret"}`, nil, http.StatusUnauthorized},
		{"inactive user", `{"username":"olaf","password":"secret"}`, nil, http.StatusUnauthorized},
		{"invalid username", `{"username":"Not A Name!","password":"secret"}`, nil, http.StatusUnauthorized},
		{"empty password", `{"username":"anna","password":""}`, nil, http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := post(f, "/login", c.body, c.mod)
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d (body %s)", rec.Code, c.want, rec.Body)
			}
			if sessionCookie(rec) != nil {
				t.Error("a refused login set a session cookie")
			}
		})
	}
}

func TestLoginAndLogout(t *testing.T) {
	f, _ := loginFront(t)
	anon, anonToken := f.newSession(nil) // the anonymous session that served the login page
	f.register(anon)

	// Usernames are trimmed and lowercased like the stored ones.
	rec := post(f, "/login", `{"username":"  Anna ","password":"secret"}`, withCookie(anonToken))
	if rec.Code != http.StatusOK {
		t.Fatalf("login: status %d, body %s", rec.Code, rec.Body)
	}
	var res loginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Username != "anna" || res.DisplayName != "Anna Admin" || !res.MustChangePassword {
		t.Errorf("response = %+v", res)
	}

	ck := sessionCookie(rec)
	if ck == nil || ck.Value == "" || ck.Value == anonToken || !ck.HttpOnly {
		t.Fatalf("login cookie = %+v; want a new HttpOnly token", ck)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(ck)
	s := f.lookup(req)
	if s == nil || s.user == nil || s.user.username != "anna" || s.user.displayName != "Anna Admin" {
		t.Fatalf("session after login = %+v", s)
	}
	old := httptest.NewRequest(http.MethodGet, "/", nil)
	old.AddCookie(&http.Cookie{Name: SessionCookie, Value: anonToken})
	if f.lookup(old) != nil {
		t.Error("the anonymous session still exists after login")
	}

	rec = post(f, "/logout", `{}`, func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.AddCookie(ck)
	})
	if rec.Code != http.StatusForbidden || f.lookup(req) == nil {
		t.Fatalf("cross-site logout: status %d; want 403 and the session kept", rec.Code)
	}

	rec = post(f, "/logout", `{}`, withCookie(ck.Value))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout: status %d", rec.Code)
	}
	if f.lookup(req) != nil {
		t.Error("session still exists after logout")
	}
	if c := sessionCookie(rec); c == nil || c.MaxAge >= 0 {
		t.Errorf("logout cookie = %+v; want it deleted", c)
	}
}

func TestLoginRateLimit(t *testing.T) {
	f, _ := loginFront(t)
	now := time.Now()
	f.attempts.now = func() time.Time { return now }

	for i := range maxUserFailures {
		if rec := post(f, "/login", `{"username":"anna","password":"nope"}`, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d, want 401", i+1, rec.Code)
		}
	}
	rec := post(f, "/login", `{"username":"anna","password":"secret"}`, nil)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("after %d failures: status %d, Retry-After %q; want 429 with Retry-After",
			maxUserFailures, rec.Code, rec.Header().Get("Retry-After"))
	}

	now = now.Add(failureWindow)
	if rec := post(f, "/login", `{"username":"anna","password":"secret"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("after the window: status %d, want 200", rec.Code)
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter()
	now := time.Now()
	l.now = func() time.Time { return now }

	// The client limit applies across usernames.
	for i := range maxClientFailures {
		l.fail("10.0.0.1", "user"+string(rune('a'+i)))
	}
	if l.retryAfter("10.0.0.1", "someone") <= 0 {
		t.Error("client over its limit is not refused")
	}
	if l.retryAfter("10.0.0.2", "someone") != 0 {
		t.Error("another client is refused")
	}

	// A success clears the username, not the client.
	l.fail("10.0.0.3", "anna")
	l.succeeded("anna")
	if e := l.entries["user anna"]; e != nil {
		t.Errorf("user entry after success = %+v", e)
	}
	if e := l.entries["client 10.0.0.3"]; e == nil || e.n != 1 {
		t.Errorf("client entry after success = %+v", e)
	}

	now = now.Add(failureWindow)
	if l.retryAfter("10.0.0.1", "someone") != 0 {
		t.Error("still refused after the window")
	}
	l.prune()
	if len(l.entries) != 0 {
		t.Errorf("%d entries left after prune", len(l.entries))
	}
}

// login logs anna in on f and returns the session cookie.
func login(t *testing.T, f *front) *http.Cookie {
	t.Helper()
	rec := post(f, "/login", `{"username":"anna","password":"secret"}`, nil)
	ck := sessionCookie(rec)
	if rec.Code != http.StatusOK || ck == nil {
		t.Fatalf("login: status %d, body %s", rec.Code, rec.Body)
	}
	return ck
}

func lookupBy(f *front, ck *http.Cookie) *session {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(ck)
	return f.lookup(req)
}

func TestSessionStored(t *testing.T) {
	f, users := loginFront(t)
	mem := f.persist.(*memSessions)
	ck := login(t, f)

	doc, err := mem.Find(context.Background(), store.HashSessionToken(ck.Value))
	if err != nil {
		t.Fatalf("session not stored: %v", err)
	}
	if doc.Username != "anna" || doc.UserID != users["anna"].ID || !doc.MustChangePassword ||
		doc.RemoteAddr != "10.0.0.1" || !doc.ExpiresAt.After(time.Now().Add(f.idle)) {
		t.Errorf("stored session = %+v", doc)
	}
	if doc.TokenHash == ck.Value {
		t.Error("the token itself was stored")
	}

	// A restarted Mum (empty memory) restores the session from the store.
	f2 := newFront("unused", 10, slog.New(slog.DiscardHandler))
	f2.persist, f2.findUser = f.persist, f.findUser
	s := lookupBy(f2, ck)
	if s == nil || s.id != doc.SessionID || s.user == nil || s.user.id != users["anna"].ID {
		t.Fatalf("restored session = %+v", s)
	}
	if lookupBy(f2, ck) != s {
		t.Error("second lookup did not reuse the restored session")
	}

	// Logout deletes it from the store.
	if rec := post(f2, "/logout", `{}`, withCookie(ck.Value)); rec.Code != http.StatusNoContent {
		t.Fatalf("logout: status %d", rec.Code)
	}
	if mem.len() != 0 {
		t.Error("stored session left after logout")
	}
	f3 := newFront("unused", 10, slog.New(slog.DiscardHandler))
	f3.persist, f3.findUser = f.persist, f.findUser
	if lookupBy(f3, ck) != nil {
		t.Error("session restored after logout")
	}
}

func TestStoredSessionOfInactiveUser(t *testing.T) {
	f, users := loginFront(t)
	ck := login(t, f)

	anna := users["anna"]
	anna.Active = false
	users["anna"] = anna

	f2 := newFront("unused", 10, slog.New(slog.DiscardHandler))
	f2.persist, f2.findUser = f.persist, f.findUser
	if lookupBy(f2, ck) != nil {
		t.Fatal("session of a deactivated user was restored")
	}
	if f.persist.(*memSessions).len() != 0 {
		t.Error("the stored session of a deactivated user was kept")
	}
}

// TestDropEnded: a session that is no longer stored (its device was taken
// over) ends on the next heartbeat; the others stay, anonymous ones too.
func TestDropEnded(t *testing.T) {
	f, _ := loginFront(t)
	gone, kept := login(t, f), login(t, f)
	anon, _ := f.newSession(nil)
	f.register(anon)
	if err := f.persist.Delete(t.Context(), store.HashSessionToken(gone.Value)); err != nil {
		t.Fatal(err)
	}
	f.dropEnded(t.Context(), time.Second)
	if lookupBy(f, gone) != nil {
		t.Error("the ended session still works")
	}
	if lookupBy(f, kept) == nil || f.sessions[anon.tokenHash] == nil {
		t.Error("another session was ended")
	}
}

func TestLoginStoreDown(t *testing.T) {
	f, _ := loginFront(t)
	f.persist.(*memSessions).fail = errors.New("MongoDB is down")
	rec := post(f, "/login", `{"username":"anna","password":"secret"}`, nil)
	if rec.Code != http.StatusServiceUnavailable || sessionCookie(rec) != nil {
		t.Fatalf("status %d, cookie %v; want 503 and no cookie", rec.Code, sessionCookie(rec))
	}
}

// TestForwardedCrossOrigin: Mum refuses cross-origin changes before they reach a Child.
func TestForwardedCrossOrigin(t *testing.T) {
	f, _ := loginFront(t)
	rec := post(f, "/api/password", `{}`, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
	if len(f.sessions) != 0 {
		t.Error("a refused request created a session")
	}
}

// Over plain HTTP, browsers ignore a Secure cookie, so a Secure deletion would
// leave the session cookie in place.
func TestClearSessionCookieSecure(t *testing.T) {
	for url, secure := range map[string]bool{"http://yawms.test/": false, "https://yawms.test/": true} {
		rec := httptest.NewRecorder()
		clearSessionCookie(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if c := sessionCookie(rec); c == nil || c.MaxAge >= 0 || !c.HttpOnly || c.Secure != secure {
			t.Errorf("%s: cookie = %+v; want it deleted, HttpOnly, Secure %v", url, c, secure)
		}
	}
}
