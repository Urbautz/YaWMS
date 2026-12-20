// Package child implements the Child process (docs/PROCESS_MODEL.md §5): it
// serves HTTP on a Unix domain socket for exactly one principal, which its
// parent binds it to over the control channel (stdin/stdout, §8.1).
//
// A session Child serves the web front end (module web). The bind message
// says whether its session is logged in: if not, "/" is the login page (Mum
// handles the login itself, then binds a new Child for the user); if so, "/"
// is the app, for now a page that shows who is logged in.
// Still to come: GraphQL, loading the user from MongoDB, job Children.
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
	"github.com/Urbautz/YaWMS/web"
)

// Run serves until the parent sends shutdown, the control channel in reaches
// EOF (the parent is gone), or ctx ends. id names the Child in logs and in
// its socket's file name.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, id string, in io.Reader, out io.Writer) error {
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

	h := &handler{id: id, log: log}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn)}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	enc := json.NewEncoder(out)
	if err := enc.Encode(proc.Message{Type: proc.MsgReady, Socket: socket}); err != nil {
		_ = srv.Close()
		return fmt.Errorf("control channel: %w", err)
	}
	log.Debug("Child ready", "socket", socket)

	msgs := readMessages(in, log)
	for {
		select {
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
				if err := h.bind(m); err != nil {
					log.Error("bind refused", "err", err)
					continue
				}
				log.Info("Child bound", "kind", m.Kind, "principal", m.PrincipalID, "user", m.Username)
				if err := enc.Encode(proc.Message{Type: proc.MsgBound, PrincipalID: m.PrincipalID}); err != nil {
					_ = srv.Close()
					return fmt.Errorf("control channel: %w", err)
				}
			case proc.MsgShutdown:
				return shutdown(srv, time.Duration(m.GraceMs)*time.Millisecond, log)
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
	log *slog.Logger

	mu        sync.RWMutex
	kind      string
	principal string
	token     string
	user      sessionUser // zero if the session is not logged in

	requests atomic.Int64
}

// sessionUser is the logged-in user of a session Child, from the bind message.
type sessionUser struct {
	ID          string
	Username    string
	DisplayName string
}

func (h *handler) bind(m proc.Message) error {
	if m.PrincipalID == "" || m.Token == "" {
		return errors.New("bind without principal or token")
	}
	if m.Kind != proc.KindSession {
		return fmt.Errorf("kind %q is not supported yet", m.Kind)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.principal != "" {
		return fmt.Errorf("already bound to %s", h.principal)
	}
	if (m.UserID == "") != (m.Username == "") {
		return errors.New("bind with an incomplete user")
	}
	h.kind, h.principal, h.token = m.Kind, m.PrincipalID, m.Token
	h.user = sessionUser{ID: m.UserID, Username: m.Username, DisplayName: m.DisplayName}
	return nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	principal, token, user := h.principal, h.token, h.user
	h.mu.RUnlock()

	if principal == "" {
		http.Error(w, "not bound", http.StatusServiceUnavailable)
		return
	}
	// A bound Child serves only its principal (§5): both headers must match.
	gotToken := r.Header.Get(proc.HeaderToken)
	if r.Header.Get(proc.HeaderPrincipal) != principal ||
		subtle.ConstantTimeCompare([]byte(gotToken), []byte(token)) != 1 {
		h.log.Warn("request for another principal rejected", "principal", r.Header.Get(proc.HeaderPrincipal))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	isAsset := strings.HasPrefix(r.URL.Path, assetPrefix)
	if !isAsset && r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	n := h.requests.Add(1)
	h.log.Debug("request", "method", r.Method, "path", r.URL.Path, "n", n)
	setSecurityHeaders(w)

	if isAsset {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r) // no directory listings
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		assets.ServeHTTP(w, r)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if user.Username == "" {
		w.Header().Set("Content-Length", strconv.Itoa(len(loginPage)))
		_, _ = w.Write(loginPage)
		return
	}
	if err := homePage.Execute(w, user); err != nil {
		h.log.Error("home page", "err", err)
	}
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
// it falls back to differ between machines.
func init() {
	for ext, typ := range map[string]string{".woff2": "font/woff2", ".ttf": "font/ttf", ".txt": "text/plain; charset=utf-8"} {
		if err := mime.AddExtensionType(ext, typ); err != nil {
			panic(err)
		}
	}
}

var (
	loginPage = mustRead(web.Public, "login.html")
	// homePage is the page of a logged-in session, for now only "logged in as".
	// It is an html/template filled with the sessionUser.
	homePage = template.Must(template.ParseFS(web.Public, "home.html"))
	assets   = http.StripPrefix(strings.TrimSuffix(assetPrefix, "/"), http.FileServerFS(mustSub(web.Public, "assets")))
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
