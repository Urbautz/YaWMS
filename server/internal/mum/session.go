package mum

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// SessionCookie is the name of the cookie that carries the session token.
const SessionCookie = "yawms_session"

// user is the logged-in user of a session.
type user struct {
	id          string
	username    string
	displayName string
}

// session is one browser session. Every client without a valid session
// cookie gets a new, anonymous session (user nil), whose Child serves the
// login page. A login replaces it with a new session for the user, with a
// new token (login.go).
//
// Sessions live in Mum's memory for now, so a Mum restart logs everybody out.
// They move to MongoDB later (docs/PROCESS_MODEL.md §4).
type session struct {
	id       string // public id: in logs and in the Child binding; not secret
	token    string // the cookie value; secret, never log it
	user     *user  // nil until logged in; never changes
	lastSeen atomic.Int64

	mu      sync.Mutex // serializes starting the session's Child
	child   *child
	expired bool // removed from the table: it must not get a new Child
}

func (s *session) touch() { s.lastSeen.Store(time.Now().UnixNano()) }

// front is Mum's HTTP front door: it handles login and logout, and maps each
// other request's session to the session's Child and forwards the request to it.
type front struct {
	exe         string
	maxChildren int
	log         *slog.Logger
	stopping    atomic.Bool

	// findUser reads a user for login (store.FindLoginUser in production).
	findUser func(ctx context.Context, username string) (store.LoginUser, error)
	attempts *limiter      // failed logins per username and per client
	hashing  chan struct{} // slots for concurrent password checks

	mu       sync.Mutex
	sessions map[string]*session // by token (the cookie value, secret)
	children map[*child]struct{} // all running Children, bound or not
	starting int                 // Children being started, counted against maxChildren
}

func newFront(exe string, maxChildren int, log *slog.Logger) *front {
	return &front{
		exe:         exe,
		maxChildren: maxChildren,
		log:         log,
		findUser: func(context.Context, string) (store.LoginUser, error) {
			return store.LoginUser{}, errors.New("no user store")
		},
		attempts: newLimiter(),
		hashing:  make(chan struct{}, maxConcurrentHashes),
		sessions: map[string]*session{},
		children: map[*child]struct{}{},
	}
}

func (f *front) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
		return
	case "/favicon.ico":
		http.NotFound(w, r) // no Child just for a browser's icon request
		return
	}
	if f.stopping.Load() {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "The service is shutting down.", http.StatusServiceUnavailable)
		return
	}
	switch r.URL.Path {
	case "/login":
		f.login(w, r)
		return
	case "/logout":
		f.logout(w, r)
		return
	}

	s := f.lookup(r)
	if s == nil {
		s = f.newSession(nil)
		setSessionCookie(w, r, s.token)
		f.log.Info("new session", "session", s.id, "remote", r.RemoteAddr)
	}
	s.touch()

	c, err := f.childOf(r.Context(), s)
	if err != nil {
		if errors.Is(err, errSessionExpired) {
			// It ended while this request was on its way; the next request starts a new session.
			clearSessionCookie(w)
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Your session has ended. Please reload the page.", http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, errChildLimit) {
			f.log.Warn("no Child for session: limit reached", "session", s.id, "maxChildren", f.maxChildren)
			w.Header().Set("Retry-After", "30")
			http.Error(w, "The server has reached its maximum number of sessions. Please try again later.", http.StatusServiceUnavailable)
			return
		}
		if r.Context().Err() == nil {
			f.log.Error("cannot start a Child for session", "session", s.id, "err", err)
			w.Header().Set("Retry-After", "1")
			http.Error(w, "The service is temporarily unavailable. Please try again.", http.StatusServiceUnavailable)
		}
		return
	}
	c.proxy.ServeHTTP(w, r)
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Path: "/", MaxAge: -1})
}

// lookup returns the request's session, or nil if it has no valid session cookie.
func (f *front) lookup(r *http.Request) *session {
	ck, err := r.Cookie(SessionCookie)
	if err != nil || ck.Value == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions[ck.Value]
}

// newSession creates a session for u, or an anonymous one if u is nil.
func (f *front) newSession(u *user) *session {
	s := &session{id: proc.NewID(6), token: proc.NewID(32), user: u}
	s.touch()
	f.mu.Lock()
	f.sessions[s.token] = s
	f.mu.Unlock()
	return s
}

// endSession removes s and stops its Child in the background. Requests
// that already hold s get errSessionExpired instead of a new Child.
func (f *front) endSession(s *session, grace time.Duration) {
	f.mu.Lock()
	if f.sessions[s.token] == s {
		delete(f.sessions, s.token)
	}
	f.mu.Unlock()
	go func() {
		s.mu.Lock()
		c := s.child
		s.child, s.expired = nil, true
		s.mu.Unlock()
		if c != nil {
			c.shutdown(grace)
		}
	}()
}

// childOf returns the session's Child, starting one if it has none or if
// its Child has died.
func (f *front) childOf(ctx context.Context, s *session) (*child, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.expired {
		return nil, errSessionExpired
	}
	if s.child != nil && s.child.alive() {
		return s.child, nil
	}
	if s.child != nil {
		f.log.Info("session's Child is gone; starting a new one", "session", s.id)
		s.child = nil
	}

	f.mu.Lock()
	if len(f.children)+f.starting >= f.maxChildren {
		f.mu.Unlock()
		return nil, errChildLimit
	}
	f.starting++
	f.mu.Unlock()

	bind := proc.Message{Kind: proc.KindSession, PrincipalID: s.id}
	if s.user != nil {
		bind.UserID, bind.Username, bind.DisplayName = s.user.id, s.user.username, s.user.displayName
	}
	c, err := startChild(ctx, f.exe, bind, f.log, f.removeChild)

	f.mu.Lock()
	f.starting--
	if err == nil {
		f.children[c] = struct{}{}
		if !c.alive() { // exited before it was registered
			delete(f.children, c)
		}
	}
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.child = c
	return c, nil
}

func (f *front) removeChild(c *child) {
	f.mu.Lock()
	delete(f.children, c)
	f.mu.Unlock()
}

// expireIdle ends sessions without a request for longer than idle, and stops
// their Children. It also forgets old failed login attempts.
func (f *front) expireIdle(idle time.Duration, grace time.Duration) {
	f.attempts.prune()

	cutoff := time.Now().Add(-idle).UnixNano()
	var expired []*session
	f.mu.Lock()
	for _, s := range f.sessions {
		if s.lastSeen.Load() < cutoff {
			expired = append(expired, s)
		}
	}
	f.mu.Unlock()

	for _, s := range expired {
		f.log.Info("session expired", "session", s.id, "user", s.username(), "idleTimeout", idle)
		f.endSession(s, grace)
	}
}

// username returns the session's username, or "" if it is not logged in (for logs).
func (s *session) username() string {
	if s.user == nil {
		return ""
	}
	return s.user.username
}

// stopChildren shuts all Children down in parallel and waits until they have exited.
func (f *front) stopChildren(grace time.Duration) {
	f.mu.Lock()
	all := make([]*child, 0, len(f.children))
	for c := range f.children {
		all = append(all, c)
	}
	f.mu.Unlock()
	if len(all) == 0 {
		return
	}
	f.log.Info("stopping Children", "count", len(all), "grace", grace)
	var wg sync.WaitGroup
	for _, c := range all {
		wg.Go(func() { c.shutdown(grace) })
	}
	wg.Wait()
}
