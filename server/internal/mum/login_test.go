package mum

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/password"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// loginFront returns a front whose user store holds anna (active, password
// "secret") and olaf (inactive, same password).
func loginFront(t *testing.T) *front {
	t.Helper()
	hash, err := password.Hash("secret")
	if err != nil {
		t.Fatal(err)
	}
	users := map[string]store.LoginUser{
		"anna": {Username: "anna", DisplayName: "Anna Admin", PasswordHash: hash, Active: true, MustChangePassword: true},
		"olaf": {Username: "olaf", PasswordHash: hash, Active: false},
	}
	f := newFront("unused", 10, slog.New(slog.DiscardHandler))
	f.findUser = func(_ context.Context, name string) (store.LoginUser, error) {
		u, ok := users[name]
		if !ok {
			return u, store.ErrNotFound
		}
		return u, nil
	}
	return f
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
	f := loginFront(t)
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
	f := loginFront(t)
	anon := f.newSession(nil) // the anonymous session that served the login page

	// Usernames are trimmed and lowercased like the stored ones.
	rec := post(f, "/login", `{"username":"  Anna ","password":"secret"}`, withCookie(anon.token))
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
	if ck == nil || ck.Value == "" || ck.Value == anon.token || !ck.HttpOnly {
		t.Fatalf("login cookie = %+v; want a new HttpOnly token", ck)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(ck)
	s := f.lookup(req)
	if s == nil || s.user == nil || s.user.username != "anna" || s.user.displayName != "Anna Admin" {
		t.Fatalf("session after login = %+v", s)
	}
	old := httptest.NewRequest(http.MethodGet, "/", nil)
	old.AddCookie(&http.Cookie{Name: SessionCookie, Value: anon.token})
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
	f := loginFront(t)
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
