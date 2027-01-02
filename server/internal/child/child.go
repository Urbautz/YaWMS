// Package child implements the Child process (docs/PROCESS_MODEL.md §5): it
// serves HTTP on a Unix domain socket for exactly one principal, which its
// parent binds it to over the control channel (stdin/stdout, §8.1).
//
// A session Child serves the web front end (module web). The bind message
// says whether its session is logged in:
//   - not logged in: "/" is the login page. Mum handles the login itself,
//     then binds a new Child for the user. This Child needs no database.
//   - logged in: the Child connects to MongoDB and loads its session from
//     sys.session. It walks the user through changing the password (if
//     required) and choosing warehouse, role and device, then serves the app
//     (session.go).
//
// A job Child (started by Dad) does the system jobs of a cyclic workflow
// trigger when Dad sends run (package jobs).
//
// Every request of a logged-in session and every job gets an entry in the
// transaction log (translog.go).
//
// Still to come: GraphQL.
package child

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/translog"
	"github.com/Urbautz/YaWMS/web"
)

// bindTimeout bounds connecting to MongoDB and loading the session at bind.
const bindTimeout = 8 * time.Second

// Run serves until the parent sends shutdown, the control channel in reaches
// EOF (the parent is gone), or ctx ends. id names the Child in logs and in
// its socket's file name; version is the build's, which the app pages show.
// A bind that fails ends the Child with an error, so the parent sees the
// failure at once.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, id, version string, in io.Reader, out io.Writer) error {
	if err := os.MkdirAll(cfg.RuntimeDir, 0o700); err != nil {
		return fmt.Errorf("runtime directory: %w", err)
	}
	socket := filepath.Join(cfg.RuntimeDir, "child-"+id+".sock")
	_ = os.Remove(socket) // left over from a crashed Child with the same id
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", socket, err)
	}
	defer os.Remove(socket)

	h := &handler{id: id, cfg: cfg, log: log, version: version}
	defer h.close()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn)}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	enc := json.NewEncoder(out)
	if err := enc.Encode(proc.Message{Type: proc.MsgReady, Socket: socket}); err != nil {
		_ = srv.Close()
		return fmt.Errorf("control channel: %w", err)
	}
	log.Debug("Child ready", "socket", socket)

	// The job, if one runs (job Child). It ends with the Child.
	jobCtx, stopJob := context.WithCancel(ctx)
	defer stopJob()
	var jobDone chan proc.Message

	msgs := readMessages(in, log)
	for {
		select {
		case m := <-jobDone:
			jobDone = nil
			if err := enc.Encode(m); err != nil {
				_ = srv.Close()
				return fmt.Errorf("control channel: %w", err)
			}

		case <-ctx.Done():
			return shutdown(srv, 5*time.Second, log)

		case err := <-serveErr:
			return fmt.Errorf("serve: %w", err)

		case m, ok := <-msgs:
			if !ok {
				log.Info("parent gone (control channel closed); stopping")
				_ = srv.Close()
				return nil
			}
			switch m.Type {
			case proc.MsgBind:
				if err := h.bind(ctx, m); err != nil {
					_ = srv.Close()
					return fmt.Errorf("bind: %w", err)
				}
				log.Info("Child bound", "kind", m.Kind, "principal", m.PrincipalID, "user", m.Username)
				if err := enc.Encode(proc.Message{Type: proc.MsgBound, PrincipalID: m.PrincipalID}); err != nil {
					_ = srv.Close()
					return fmt.Errorf("control channel: %w", err)
				}
			case proc.MsgRun:
				if h.boundTo() != proc.KindJob || jobDone != nil {
					log.Warn("run ignored: not a job Child, or it is busy", "trigger", m.Trigger)
					continue
				}
				jobDone = make(chan proc.Message, 1)
				go func(done chan<- proc.Message) { done <- h.runJob(jobCtx, m) }(jobDone)
			case proc.MsgShutdown:
				grace := time.Duration(m.GraceMs) * time.Millisecond
				if jobDone != nil {
					stopJob()
					select {
					case m := <-jobDone: // it has written its log entry
						_ = enc.Encode(m)
					case <-time.After(grace):
						log.Warn("the job did not stop in time")
					}
				}
				return shutdown(srv, grace, log)
			default:
				log.Warn("unknown control message ignored", "type", m.Type)
			}
		}
	}
}

// readMessages decodes control messages from in until EOF, then closes the channel.
func readMessages(in io.Reader, log *slog.Logger) <-chan proc.Message {
	ch := make(chan proc.Message)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			var m proc.Message
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				log.Warn("invalid control message ignored", "err", err)
				continue
			}
			ch <- m
		}
	}()
	return ch
}

func shutdown(srv *http.Server, grace time.Duration, log *slog.Logger) error {
	log.Info("Child stopping", "grace", grace)
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
		if !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		log.Warn("requests still open after the grace period were cut off")
	}
	return nil
}

// handler serves the requests of the bound principal and rejects all others.
type handler struct {
	id  string
	cfg *config.Config
	log *slog.Logger
	// version is the build's version (main.version).
	version string

	mu        sync.RWMutex
	kind      string
	principal string
	token     string
	db        backend          // nil unless logged in or for jobs
	state     *sessionState    // nil unless logged in
	logs      *translog.Writer // nil unless db is set

	requests atomic.Int64
}

// boundTo returns the kind the Child is bound as; "": not bound yet.
func (h *handler) boundTo() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.kind
}

// bind binds the Child to its principal. For a logged-in session it
// connects to MongoDB and loads the session; for a job it only connects.
func (h *handler) bind(ctx context.Context, m proc.Message) error {
	if m.PrincipalID == "" || m.Token == "" {
		return errors.New("bind without principal or token")
	}
	if m.Kind != proc.KindSession && m.Kind != proc.KindJob {
		return fmt.Errorf("kind %q is not supported yet", m.Kind)
	}
	if (m.UserID == "") != (m.Username == "") || m.Kind == proc.KindJob && m.UserID != "" {
		return errors.New("bind with an incomplete user")
	}
	h.mu.RLock()
	bound := h.principal
	h.mu.RUnlock()
	if bound != "" {
		return fmt.Errorf("already bound to %s", bound)
	}

	var (
		db    backend
		state *sessionState
		logs  *translog.Writer
	)
	if m.UserID != "" || m.Kind == proc.KindJob {
		ctx, cancel := context.WithTimeout(ctx, bindTimeout)
		defer cancel()
		var err error
		if db, err = openBackend(ctx, h.cfg); err != nil {
			return err
		}
		if m.Kind == proc.KindSession {
			if state, err = loadSessionState(ctx, db, m); err != nil {
				db.Close()
				return err
			}
		}
		logs = translog.NewWriter(db.InsertLogs, h.log)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.kind, h.principal, h.token = m.Kind, m.PrincipalID, m.Token
	h.db, h.state, h.logs = db, state, logs
	return nil
}

func (h *handler) close() {
	h.mu.Lock()
	db, logs := h.db, h.logs
	h.db = nil
	h.mu.Unlock()
	logs.Close(logFlushTimeout)
	if db != nil {
		db.Close()
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	principal, token, loggedIn := h.principal, h.token, h.state != nil
	h.mu.RUnlock()

	if principal == "" {
		http.Error(w, "not bound", http.StatusServiceUnavailable)
		return
	}
	// A bound Child serves only its principal (§5): both headers must match.
	gotToken := r.Header.Get(proc.HeaderToken)
	if r.Header.Get(proc.HeaderPrincipal) != principal ||
		subtle.ConstantTimeCompare([]byte(gotToken), []byte(token)) != 1 {
		h.log.WarnContext(r.Context(), "request for another principal rejected", "principal", r.Header.Get(proc.HeaderPrincipal))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if loggedIn && !strings.HasPrefix(r.URL.Path, assetPrefix) {
		h.serveLogged(w, r)
		return
	}
	h.serve(w, r, loggedIn)
}

// serve serves a request of the bound principal.
func (h *handler) serve(w http.ResponseWriter, r *http.Request, loggedIn bool) {
	n := h.requests.Add(1)
	h.log.DebugContext(r.Context(), "request", "method", r.Method, "path", r.URL.Path, "n", n)
	setSecurityHeaders(w)

	switch {
	case strings.HasPrefix(r.URL.Path, assetPrefix):
		if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
			return
		}
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r) // no directory listings
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		assets.ServeHTTP(w, r)

	case loggedIn:
		h.serveSession(w, r)

	case r.URL.Path == "/":
		if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", strconv.Itoa(len(loginPage)))
		_, _ = w.Write(loginPage)

	case strings.HasPrefix(r.URL.Path, "/api/"):
		writeJSONError(w, http.StatusUnauthorized, "notLoggedIn")

	default:
		http.NotFound(w, r)
	}
}

// allowMethods answers 405 and returns false unless r uses one of methods.
func allowMethods(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, m := range methods {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

// setSecurityHeaders sets the headers every response of the web front end
// carries. The front end loads nothing from other origins and has no inline
// scripts or styles, so the Content-Security-Policy can be strict.
func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; "+
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
}

// assetPrefix is the URL path under which the front end's files in
// web/dist/assets are served.
const assetPrefix = "/assets/"

// Font types are missing from Go's built-in MIME table, and the OS tables
// it also reads differ between machines (on Windows they can override even
// the built-in ones): the types of the assets are set here.
func init() {
	for ext, typ := range map[string]string{".woff2": "font/woff2", ".ttf": "font/ttf", ".txt": "text/plain; charset=utf-8", ".json": "application/json"} {
		if err := mime.AddExtensionType(ext, typ); err != nil {
			panic(err)
		}
	}
}

var (
	loginPage = mustRead(web.Public, "login.html")
	// pages of a logged-in session: html/templates filled with pageData (session.go)
	pages  = template.Must(template.ParseFS(web.Public, "partials.html", "password.html", "select.html", "home.html"))
	assets = http.StripPrefix(strings.TrimSuffix(assetPrefix, "/"), http.FileServerFS(mustSub(web.Public, "assets")))
)

func mustRead(fsys fs.FS, name string) []byte {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		panic(err)
	}
	return b
}

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

// writeJSON answers with v as JSON.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeJSONError answers {"error": code} plus optional extra fields.
func writeJSONError(w http.ResponseWriter, status int, code string, extra ...any) {
	body := map[string]any{"error": code}
	for i := 0; i+1 < len(extra); i += 2 {
		body[extra[i].(string)] = extra[i+1]
	}
	writeJSON(w, status, body)
}
