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
)

// SessionCookie is the name of the cookie that carries the session token.
const SessionCookie = "yawms_session"

// session is one browser session. There is no login yet: every client
// without a valid session cookie gets a new session.
//
// Sessions live in Mum's memory for now, so a Mum restart starts new ones.
// They move to MongoDB together with login (docs/PROCESS_MODEL.md §4).
type session struct {
	id       string // public id: in logs and in the Child binding; not secret
	lastSeen atomic.Int64

	mu      sync.Mutex // serializes starting the session's Child
	child   *child
	expired bool // removed from the table: it must not get a new Child
}

func (s *session) touch() { s.lastSeen.Store(time.Now().UnixNano()) }

// front is Mum's HTTP front door: it maps each request's session to the
// session's Child and forwards the request to it.
type front struct {
	exe         string
	maxChildren int
	log         *slog.Logger
	stopping    atomic.Bool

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
		sessions:    map[string]*session{},
		children:    map[*child]struct{}{},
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

	s := f.lookup(r)
	if s == nil {
		var token string
		s, token = f.newSession()
		http.SetCookie(w, &http.Cookie{
			Name:     SessionCookie,
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			Secure:   r.TLS != nil,
			SameSite: http.SameSiteLaxMode,
		})
		f.log.Info("new session", "session", s.id, "remote", r.RemoteAddr)
	}
	s.touch()

	c, err := f.childOf(r.Context(), s)
	if err != nil {
		if errors.Is(err, errSessionExpired) {
			// It expired while this request was on its way; the next request starts a new session.
			http.SetCookie(w, &http.Cookie{Name: SessionCookie, Path: "/", MaxAge: -1})
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Your session has expired. Please reload the page.", http.StatusServiceUnavailable)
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

func (f *front) newSession() (*session, string) {
	token := proc.NewID(32)
	s := &session{id: proc.NewID(6)}
	s.touch()
	f.mu.Lock()
	f.sessions[token] = s
	f.mu.Unlock()
	return s, token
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

	c, err := startChild(ctx, f.exe, proc.KindSession, s.id, f.log, f.removeChild)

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

// expireIdle ends sessions without a request for longer than idle, and stops their Children.
func (f *front) expireIdle(idle time.Duration, grace time.Duration) {
	cutoff := time.Now().Add(-idle).UnixNano()
	var expired []*session
	f.mu.Lock()
	for token, s := range f.sessions {
		if s.lastSeen.Load() < cutoff {
			delete(f.sessions, token)
			expired = append(expired, s)
		}
	}
	f.mu.Unlock()

	for _, s := range expired {
		f.log.Info("session expired", "session", s.id, "idleTimeout", idle)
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
