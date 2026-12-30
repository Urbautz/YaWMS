package mum

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/password"
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// Login (docs/PROCESS_MODEL.md §4): POST /login with a JSON body
// {"username": "...", "password": "..."}.
//
//	200  logged in; body {"username", "displayName", "mustChangePassword"}
//	400  malformed request
//	401  wrong username or password, or the user is inactive (one answer for all)
//	403  cross-origin request
//	415  not JSON
//	429  too many failed attempts; Retry-After says when to try again
//	503  the user store is unavailable
//
// A login always starts a new session with a new token, stored in
// sys.session, and ends the session the request came with (and its Child),
// so a token known before login is worthless afterwards. The next request
// gets a new Child, bound to the user.
//
// POST /logout (JSON, may be empty: {}) ends the session: 204.
//
// Both reject requests from other origins, and both require JSON, which a
// plain HTML form on another site cannot send.

const (
	maxLoginBody        = 4 << 10
	maxConcurrentHashes = 4 // argon2id needs 64 MiB per check
	loginTimeout        = 10 * time.Second

	// Failed logins: at most maxUserFailures per username and maxClientFailures
	// per client address within failureWindow.
	failureWindow     = 15 * time.Minute
	maxUserFailures   = 5
	maxClientFailures = 20
)

var (
	errBadCredentials = errors.New("wrong username or password")
	crossOrigin       = http.NewCrossOriginProtection()
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	Username           string `json:"username"`
	DisplayName        string `json:"displayName,omitempty"`
	MustChangePassword bool   `json:"mustChangePassword"`
}

func (f *front) login(w http.ResponseWriter, r *http.Request) {
	if !checkPostJSON(w, r) {
		return
	}
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "malformed request")
		return
	}
	username, valid := store.NormalizeUsername(req.Username)
	client := clientAddr(r)
	if !valid {
		username = "" // not a username: don't let it into the limiter or the logs
	}

	translog.From(r.Context()).Set(func(e *store.LogEntry) { e.User = username })
	if wait := f.attempts.retryAfter(client, username); wait > 0 {
		f.log.WarnContext(r.Context(), "login refused: too many failed attempts", "user", username, "remote", client, "retryAfter", wait)
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeJSONError(w, http.StatusTooManyRequests, "too many failed attempts")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), loginTimeout)
	defer cancel()
	u, mustChange, err := f.authenticate(ctx, username, req.Password)
	if errors.Is(err, errBadCredentials) {
		f.attempts.fail(client, username)
		f.log.WarnContext(r.Context(), "login failed", "user", username, "remote", client)
		writeJSONError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			f.log.ErrorContext(r.Context(), "login: cannot check the user", "user", username, "err", err)
			w.Header().Set("Retry-After", "5")
			writeJSONError(w, http.StatusServiceUnavailable, "service unavailable")
		}
		return
	}
	f.attempts.succeeded(username)

	s, token := f.newSession(u)
	now := time.Now()
	err = f.persist.Create(ctx, store.Session{
		TokenHash: s.tokenHash, SessionID: s.id,
		UserID: u.id, Username: u.username, DisplayName: u.displayName,
		MustChangePassword: mustChange,
		Host:               f.host, RemoteAddr: client, UserAgent: r.UserAgent(),
		CreatedAt: now, LastSeenAt: now, ExpiresAt: f.expiry(now),
	})
	if err != nil {
		f.log.ErrorContext(r.Context(), "login: cannot store the session", "user", u.username, "err", err)
		w.Header().Set("Retry-After", "5")
		writeJSONError(w, http.StatusServiceUnavailable, "service unavailable")
		return
	}
	translog.From(r.Context()).Set(func(e *store.LogEntry) { e.SessionID = s.id })
	old := f.lookup(r)
	f.register(s)
	setSessionCookie(w, r, token)
	if old != nil {
		f.endSession(r.Context(), old, childGrace)
	}
	f.log.InfoContext(r.Context(), "login", "user", u.username, "session", s.id, "remote", client)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(loginResponse{
		Username: u.username, DisplayName: u.displayName, MustChangePassword: mustChange,
	})
}

func (f *front) logout(w http.ResponseWriter, r *http.Request) {
	if !checkPostJSON(w, r) {
		return
	}
	clearSessionCookie(w, r)
	if s := f.lookup(r); s != nil {
		translog.From(r.Context()).Set(func(e *store.LogEntry) { e.SessionID, e.User = s.id, s.username() })
		f.endSession(r.Context(), s, childGrace)
		f.log.InfoContext(r.Context(), "logout", "user", s.username(), "session", s.id)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// authenticate checks username and pw. Any reason to refuse (unknown user,
// wrong password, inactive user, invalid username) is errBadCredentials,
// and each takes about as long as a wrong password, so neither the answer
// nor its timing tells which usernames exist. username is "" if the input
// was not a valid username.
func (f *front) authenticate(ctx context.Context, username, pw string) (*user, bool, error) {
	var u store.LoginUser
	found := false
	if username != "" && pw != "" && len(pw) <= password.MaxLength {
		var err error
		u, err = f.findUser(ctx, username)
		switch {
		case err == nil:
			found = true
		case !errors.Is(err, store.ErrNotFound):
			return nil, false, err
		}
	}
	hash := u.PasswordHash
	if !found {
		hash = dummyHash()
	}

	select {
	case f.hashing <- struct{}{}:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	ok, err := password.Verify(pw, hash)
	<-f.hashing
	if err != nil {
		return nil, false, fmt.Errorf("password hash of user %s: %w", username, err)
	}
	if !found || !ok || !u.Active {
		return nil, false, errBadCredentials
	}
	return &user{id: u.ID, username: u.Username, displayName: u.DisplayName}, u.MustChangePassword, nil
}

// dummyHash is checked when the user does not exist, so that answer takes as long as a wrong password.
var dummyHash = sync.OnceValue(func() string {
	h, err := password.Hash(proc.NewID(16))
	if err != nil {
		panic(err)
	}
	return h
})

// checkPostJSON answers the request and returns false unless it is a
// same-origin POST with a JSON body.
func checkPostJSON(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	if err := crossOrigin.Check(r); err != nil {
		writeJSONError(w, http.StatusForbidden, "cross-origin request refused")
		return false
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return false
	}
	return true
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// clientAddr is the client's IP address. Behind a reverse proxy this is the
// proxy's address; X-Forwarded-For is not trusted (yet).
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiter counts failed logins per username and per client address in a
// fixed window per key. It lives in Mum's memory, like the sessions.
type limiter struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[string]*failures // "user <name>" or "client <addr>"
}

type failures struct {
	n     int
	since time.Time // start of the window
}

func newLimiter() *limiter {
	return &limiter{now: time.Now, entries: map[string]*failures{}}
}

// retryAfter returns how long logins for username from client stay
// refused, or 0 if they are allowed. username may be "".
func (l *limiter) retryAfter(client, username string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	var wait time.Duration
	check := func(key string, max int) {
		if e := l.entries[key]; e != nil && e.n >= max {
			if d := e.since.Add(failureWindow).Sub(now); d > wait {
				wait = d
			}
		}
	}
	check("client "+client, maxClientFailures)
	if username != "" {
		check("user "+username, maxUserFailures)
	}
	return wait
}

func (l *limiter) fail(client, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	add := func(key string) {
		e := l.entries[key]
		if e == nil || now.Sub(e.since) >= failureWindow {
			e = &failures{since: now}
			l.entries[key] = e
		}
		e.n++
	}
	add("client " + client)
	if username != "" {
		add("user " + username)
	}
}

// succeeded clears the username's failures. The client's stay: one correct
// password must not reset the count of an address that tries many users.
func (l *limiter) succeeded(username string) {
	l.mu.Lock()
	delete(l.entries, "user "+username)
	l.mu.Unlock()
}

// prune forgets windows that have ended.
func (l *limiter) prune() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, e := range l.entries {
		if now.Sub(e.since) >= failureWindow {
			delete(l.entries, k)
		}
	}
}
