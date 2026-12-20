package mum

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/proc"
)

// childStartTimeout bounds how long a Child may take to start and get bound.
const childStartTimeout = 10 * time.Second

// child is a running Child process, bound to one principal, as seen by Mum.
type child struct {
	id        string
	principal string
	token     string // secret: shared only with the Child (bind) and sent on each forwarded request
	socket    string
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	enc       *json.Encoder
	transport *http.Transport
	proxy     *httputil.ReverseProxy
	done      chan struct{} // closed when the process has exited
	log       *slog.Logger
}

// startChild starts a Child, waits until it serves, and binds it with bind
// (Kind, PrincipalID and, for a logged-in session, the user; startChild sets
// Type and Token). onExit runs once the process has exited, also if
// startChild fails.
func startChild(ctx context.Context, exe string, bind proc.Message, log *slog.Logger, onExit func(*child)) (*child, error) {
	c := &child{
		id:        proc.NewID(6),
		principal: bind.PrincipalID,
		token:     proc.NewID(32),
		done:      make(chan struct{}),
	}
	bind.Type, bind.Token = proc.MsgBind, c.token
	c.log = log.With("child", c.id)
	c.cmd = exec.Command(exe, "child", "-id", c.id)
	c.cmd.Stderr = os.Stderr // the Child's log, tagged with role=child and its id
	stdin, err := c.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := c.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c.stdin, c.enc = stdin, json.NewEncoder(stdin)
	c.transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", c.socket) // c.socket is set before the first request
		},
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
	}
	c.proxy = newProxy(c)

	if err := c.cmd.Start(); err != nil {
		return nil, fmt.Errorf("start Child: %w", err)
	}

	msgs := make(chan proc.Message, 4)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			var m proc.Message
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				c.log.Warn("invalid control message from Child", "err", err)
				continue
			}
			select {
			case msgs <- m:
			default:
				c.log.Debug("control message from Child", "type", m.Type)
			}
		}
		// All reads are done, so Wait may run now (os/exec rule).
		err := c.cmd.Wait()
		c.transport.CloseIdleConnections()
		close(c.done)
		if err != nil {
			c.log.Warn("Child exited", "childPid", c.cmd.Process.Pid, "err", err)
		} else {
			c.log.Info("Child exited", "childPid", c.cmd.Process.Pid)
		}
		onExit(c)
	}()

	ctx, cancel := context.WithTimeout(ctx, childStartTimeout)
	defer cancel()
	ready, err := c.await(ctx, msgs, proc.MsgReady)
	if err != nil {
		c.kill()
		return nil, err
	}
	c.socket = ready.Socket
	if err := c.send(bind); err != nil {
		c.kill()
		return nil, err
	}
	if _, err := c.await(ctx, msgs, proc.MsgBound); err != nil {
		c.kill()
		return nil, err
	}
	c.log.Info("Child started", "childPid", c.cmd.Process.Pid, "kind", bind.Kind,
		"principal", bind.PrincipalID, "user", bind.Username)
	return c, nil
}

func (c *child) await(ctx context.Context, msgs <-chan proc.Message, typ string) (proc.Message, error) {
	for {
		select {
		case m := <-msgs:
			if m.Type == typ {
				return m, nil
			}
			c.log.Warn("unexpected control message from Child", "type", m.Type, "waitingFor", typ)
		case <-c.done:
			return proc.Message{}, fmt.Errorf("child exited while waiting for %q", typ)
		case <-ctx.Done():
			return proc.Message{}, fmt.Errorf("waiting for %q from Child: %w", typ, ctx.Err())
		}
	}
}

func (c *child) send(m proc.Message) error {
	if err := c.enc.Encode(m); err != nil {
		return fmt.Errorf("control channel to Child: %w", err)
	}
	return nil
}

func (c *child) alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *child) kill() {
	_ = c.cmd.Process.Kill()
}

// shutdown asks the Child to finish its open requests within grace, and
// kills it if it has not exited shortly after. It returns once it has exited.
func (c *child) shutdown(grace time.Duration) {
	if !c.alive() {
		return
	}
	if err := c.send(proc.Message{Type: proc.MsgShutdown, GraceMs: grace.Milliseconds()}); err != nil {
		c.log.Debug("shutdown message not delivered", "err", err)
	}
	_ = c.stdin.Close() // EOF: the Child stops even if it missed the message
	select {
	case <-c.done:
	case <-time.After(grace + 2*time.Second):
		c.log.Warn("Child did not stop in time; killing it")
		c.kill()
		<-c.done
	}
}

// newProxy forwards requests to the Child's socket (docs/PROCESS_MODEL.md §8.2).
func newProxy(c *child) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			rewrite(pr, c.principal, c.token)
		},
		Transport: c.transport,
		ErrorLog:  slog.NewLogLogger(c.log.Handler(), slog.LevelWarn),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return // the client went away
			}
			c.log.Warn("forwarding to Child failed", "err", err, "childAlive", c.alive())
			w.Header().Set("Retry-After", "1")
			http.Error(w, "The service is temporarily unavailable. Please try again.", http.StatusServiceUnavailable)
		},
	}
}

// rewrite prepares a request for the Child: it replaces any client-supplied
// X-YaWMS-* header with the binding's principal and token, and removes the
// session cookie, which the Child does not need.
func rewrite(pr *httputil.ProxyRequest, principal, token string) {
	pr.Out.URL.Scheme = "http"
	pr.Out.URL.Host = "child"
	pr.SetXForwarded()
	for k := range pr.Out.Header {
		if strings.HasPrefix(http.CanonicalHeaderKey(k), proc.HeaderPrefix) {
			delete(pr.Out.Header, k)
		}
	}
	pr.Out.Header.Set(proc.HeaderPrincipal, principal)
	pr.Out.Header.Set(proc.HeaderToken, token)

	if cookies := pr.Out.Cookies(); len(cookies) > 0 {
		pr.Out.Header.Del("Cookie")
		for _, ck := range cookies {
			if ck.Name != SessionCookie {
				pr.Out.AddCookie(ck)
			}
		}
	}
}

var (
	errChildLimit     = errors.New("child limit reached")
	errSessionExpired = errors.New("session expired")
)
