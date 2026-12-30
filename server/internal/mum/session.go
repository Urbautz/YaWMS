package mum

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// SessionCookie is the name of the cookie that carries the session token.
const SessionCookie = "yawms_session"

const (
	// touchInterval: a logged-in session's activity is written to
	// sys.session at most this often.
	touchInterval = time.Minute
	dbTimeout     = 5 * time.Second
)

// user is the logged-in user of a session.
type user struct {
	id          bson.ObjectID
	username    string
	displayName string
}

// session is one browser session. Every client without a valid session
// cookie gets a new, anonymous session (user nil), whose Child serves the
// login page; anonymous sessions live only in Mum's memory. A login
// replaces it with a new session for the user, with a new token, which is
// also stored in sys.session (login.go), so it survives a Mum restart.
type session struct {
	id        string // public id: in logs and in the Child binding; not secret
	tokenHash string // store.HashSessionToken of the cookie value
	user      *user  // nil until logged in; never changes
	lastSeen  atomic.Int64
	persisted atomic.Int64 // when lastSeen was last written to sys.session (UnixNano)

	mu      sync.Mutex // serializes starting the session's Child
	child   *child
	expired bool // removed from the table: it must not get a new Child
}

func (s *session) touch() { s.lastSeen.Store(time.Now().UnixNano()) }

// sessionStore keeps logged-in sessions (sys.session; dbSessions in production).
type sessionStore interface {
	Create(ctx context.Context, s store.Session) error
	Find(ctx context.Context, tokenHash string) (store.Session, error) // store.ErrNotFound if missing or expired
	Touch(ctx context.Context, tokenHash string, lastSeen, expires time.Time) error
	// Delete ends the session and releases its device.
	Delete(ctx context.Context, tokenHash string) error
	// Ended returns those of the sessions that are not stored any more.
	Ended(ctx context.Context, tokenHashes []string) ([]string, error)
}

// front is Mum's HTTP front door: it handles login and logout, and maps each
// other request's session to the session's Child and forwards the request to it.
type front struct {
	exe         string
	host        string
	maxChildren int
	idle        time.Duration // YAWMS_SESSION_IDLE_TIMEOUT
	log         *slog.Logger
	stopping    atomic.Bool
	logs        *translog.Writer // sys.logs; nil: not kept

	// findUser reads a user for login (store.FindLoginUser in production).
	findUser func(ctx context.Context, username string) (store.LoginUser, error)
	persist  sessionStore
	attempts *limiter      // failed logins per username and per client
	hashing  chan struct{} // slots for concurrent password checks

	mu       sync.Mutex
	sessions map[string]*session // by token hash
	children map[*child]struct{} // all running Children, bound or not
	starting int                 // Children being started, counted against maxChildren
}

func newFront(exe string, maxChildren int, log *slog.Logger) *front {
	return &front{
		exe:         exe,
		host:        "localhost",
		maxChildren: maxChildren,
		idle:        8 * time.Hour,
		log:         log,
		findUser: func(context.Context, string) (store.LoginUser, error) {
			return store.LoginUser{}, errors.New("no user store")
		},
		persist:  noSessionStore{},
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
	if strings.HasPrefix(r.URL.Path, "/assets/") {
		f.serve(w, r, new(bool)) // static files are not worth an entry in the log
		return
	}

	id := proc.NewID(8)
	rec := translog.New(store.LogRequest, r.Method+" "+r.URL.Path, id, 0)
	rec.Set(func(e *store.LogEntry) { e.RemoteAddr = clientAddr(r) })
	lw, lr := translog.Capture(rec, w, r)
	mine := true
	defer func() {
		v := recover()
		started := lw.Started()
		switch {
		case v == nil:
		case v == http.ErrAbortHandler: // from the proxy: the Child's answer broke off
			if r.Context().Err() == nil {
				rec.Fail("the Child's answer broke off", nil)
			}
		default:
			stack := debug.Stack()
			rec.Panic(v, stack)
			f.log.Error("request panicked", "requestId", id, "panic", v, "stack", string(stack))
			if !started {
				http.Error(lw, "Something went wrong. Please try again.", http.StatusInternalServerError)
			}
		}
		if mine || rec.Failed() {
			f.logs.Write(rec.Finish())
		}
		if v != nil && (started || v == http.ErrAbortHandler) {
			panic(http.ErrAbortHandler)
		}
	}()
	f.serve(lw, lr, &mine)
}

// serve answers r, itself or by the session's Child. It sets *mine to false
// when it leaves the entry in the transaction log to the Child.
func (f *front) serve(w http.ResponseWriter, r *http.Request, mine *bool) {
	rec := translog.From(r.Context())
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
	// Changes (POST …) must come from our own pages. Mum checks this for the
	// Children, because only Mum sees the Host the browser used.
	if err := crossOrigin.Check(r); err != nil {
		writeJSONError(w, http.StatusForbidden, "cross-origin request refused")
		return
	}

	s := f.lookup(r)
	if s == nil {
		var token string
		s, token = f.newSession(nil)
		f.register(s)
		setSessionCookie(w, r, token)
		f.log.InfoContext(r.Context(), "new session", "session", s.id, "remote", r.RemoteAddr)
	}
	s.touch()
	f.persistTouch(s)
	rec.Set(func(e *store.LogEntry) { e.SessionID, e.User = s.id, s.username() })

	asked := time.Now()
	c, err := f.childOf(r.Context(), s)
	rec.Waited(time.Since(asked))
	if err != nil {
		if errors.Is(err, errSessionExpired) {
			// It ended while this request was on its way; the next request starts a new session.
			clearSessionCookie(w, r)
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Your session has ended. Please reload the page.", http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, errChildLimit) {
			f.log.WarnContext(r.Context(), "no Child for session: limit reached", "session", s.id, "maxChildren", f.maxChildren)
			w.Header().Set("Retry-After", "30")
			http.Error(w, "The server has reached its maximum number of sessions. Please try again later.", http.StatusServiceUnavailable)
			return
		}
		if r.Context().Err() == nil {
			f.log.ErrorContext(r.Context(), "cannot start a Child for session", "session", s.id, "err", err)
			w.Header().Set("Retry-After", "1")
			http.Error(w, "The service is temporarily unavailable. Please try again.", http.StatusServiceUnavailable)
		}
		return
	}
	rec.Set(func(e *store.LogEntry) { e.Child = c.ID })
	*mine = s.user == nil // the Child of a logged-in session has the database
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

// clearSessionCookie deletes the session cookie. Secure must follow the request,
// as in setSessionCookie: over plain HTTP, browsers ignore a Secure cookie, and
// the old one would stay.
func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
}

// lookup returns the request's session, or nil if it has no valid session
// cookie. A logged-in session that is not in memory (Mum was restarted) is
// restored from sys.session, if its user is still active.
func (f *front) lookup(r *http.Request) *session {
	ck, err := r.Cookie(SessionCookie)
	if err != nil || ck.Value == "" {
		return nil
	}
	hash := store.HashSessionToken(ck.Value)
	f.mu.Lock()
	s := f.sessions[hash]
	f.mu.Unlock()
	if s != nil {
		return s
	}

	ctx, cancel := context.WithTimeout(r.Context(), dbTimeout)
	defer cancel()
	doc, err := f.persist.Find(ctx, hash)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && r.Context().Err() == nil {
			f.log.WarnContext(r.Context(), "cannot read session", "err", err)
		}
		return nil
	}
	u, err := f.findUser(ctx, doc.Username)
	if err != nil || !u.Active || u.ID != doc.UserID {
		f.log.InfoContext(r.Context(), "stored session dropped: user missing or inactive", "session", doc.SessionID, "user", doc.Username)
		if err := f.persist.Delete(ctx, hash); err != nil {
			f.log.WarnContext(r.Context(), "cannot delete session", "session", doc.SessionID, "err", err)
		}
		return nil
	}
	s = &session{id: doc.SessionID, tokenHash: hash,
		user: &user{id: u.ID, username: u.Username, displayName: u.DisplayName}}
	s.lastSeen.Store(doc.LastSeenAt.UnixNano())
	s.persisted.Store(doc.LastSeenAt.UnixNano())

	f.mu.Lock()
	if other := f.sessions[hash]; other != nil { // restored by a parallel request
		s = other
	} else {
		f.sessions[hash] = s
	}
	f.mu.Unlock()
	f.log.InfoContext(r.Context(), "session restored", "session", s.id, "user", s.user.username)
	return s
}

// newSession creates a session for u, or an anonymous one if u is nil, and
// returns it with its token (the cookie value). It is not registered yet.
func (f *front) newSession(u *user) (*session, string) {
	token := proc.NewID(32)
	s := &session{id: proc.NewID(6), tokenHash: store.HashSessionToken(token), user: u}
	s.touch()
	s.persisted.Store(s.lastSeen.Load())
	return s, token
}

func (f *front) register(s *session) {
	f.mu.Lock()
	f.sessions[s.tokenHash] = s
	f.mu.Unlock()
}

// persistTouch writes a logged-in session's activity to sys.session, at
// most every touchInterval. The stored expiry is one interval later than
// Mum's own, so MongoDB never deletes a session that Mum still serves.
func (f *front) persistTouch(s *session) {
	if s.user == nil {
		return
	}
	now := time.Now()
	last := s.persisted.Load()
	if now.UnixNano()-last < int64(touchInterval) || !s.persisted.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
		defer cancel()
		if err := f.persist.Touch(ctx, s.tokenHash, now, f.expiry(now)); err != nil {
			f.log.Warn("cannot record session activity", "session", s.id, "err", err)
		}
	}()
}

func (f *front) expiry(lastSeen time.Time) time.Time { return lastSeen.Add(f.idle + touchInterval) }

// endSession ends s: it deletes the stored session first, so that no
// request can restore it, then removes it from memory and stops its Child
// in the background. Requests that already hold s get errSessionExpired
// instead of a new Child.
func (f *front) endSession(ctx context.Context, s *session, grace time.Duration) {
	if s.user != nil {
		// Also if the client is gone; ctx is for the log: its device is released.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
		if err := f.persist.Delete(ctx, s.tokenHash); err != nil {
			f.log.Warn("cannot delete session; MongoDB removes it when it expires", "session", s.id, "err", err)
		}
		cancel()
	}
	f.mu.Lock()
	if f.sessions[s.tokenHash] == s {
		delete(f.sessions, s.tokenHash)
	}
	f.mu.Unlock()
	go func() {
		s.mu.Lock()
		c := s.child
		s.child, s.expired = nil, true
		s.mu.Unlock()
		if c != nil {
			c.Shutdown(grace)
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
	if s.child != nil && s.child.Alive() {
		return s.child, nil
	}
	if s.child != nil {
		f.log.InfoContext(ctx, "session's Child is gone; starting a new one", "session", s.id)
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
		bind.UserID, bind.Username, bind.DisplayName = s.user.id.Hex(), s.user.username, s.user.displayName
	}
	c, err := startChild(ctx, f.exe, bind, f.log, f.removeChild)

	f.mu.Lock()
	f.starting--
	if err == nil {
		f.children[c] = struct{}{}
		if !c.Alive() { // exited before it was registered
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
		f.endSession(context.Background(), s, grace)
	}
}

// dropEnded ends the logged-in sessions that are no longer in sys.session: a
// session that took over their device ended them (store/devices.go).
func (f *front) dropEnded(ctx context.Context, grace time.Duration) {
	// First the sessions, then the database: a session is stored before it
	// is in memory, so a new one is never taken for ended.
	byHash := map[string]*session{}
	var hashes []string
	f.mu.Lock()
	for h, s := range f.sessions {
		if s.user != nil {
			byHash[h] = s
			hashes = append(hashes, h)
		}
	}
	f.mu.Unlock()
	if len(hashes) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	ended, err := f.persist.Ended(ctx, hashes)
	if err != nil {
		if ctx.Err() == nil {
			f.log.Warn("cannot check for ended sessions", "err", err)
		}
		return
	}
	for _, h := range ended {
		s := byHash[h]
		f.log.Info("session ended elsewhere", "session", s.id, "user", s.username())
		f.endSession(context.Background(), s, grace)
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
		wg.Go(func() { c.Shutdown(grace) })
	}
	wg.Wait()
}

// noSessionStore is the default until Run sets the real one: nothing is stored.
type noSessionStore struct{}

var errNoSessionStore = errors.New("no session store")

func (noSessionStore) Create(context.Context, store.Session) error { return errNoSessionStore }
func (noSessionStore) Find(context.Context, string) (store.Session, error) {
	return store.Session{}, store.ErrNotFound
}
func (noSessionStore) Touch(context.Context, string, time.Time, time.Time) error { return nil }
func (noSessionStore) Delete(context.Context, string) error                      { return nil }
func (noSessionStore) Ended(context.Context, []string) ([]string, error)         { return nil, nil }
