package mum

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// child is a running Child process, bound to one principal, with the proxy
// that forwards requests to it.
type child struct {
	*proc.Child
	principal string
	transport *http.Transport
	proxy     *httputil.ReverseProxy
}

// startChild starts a Child and binds it with bind (proc.StartChild). onExit
// runs once the process has exited, also if startChild fails.
func startChild(ctx context.Context, exe string, bind proc.Message, log *slog.Logger, onExit func(*child)) (*child, error) {
	c := &child{principal: bind.PrincipalID}
	c.transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", c.Socket)
		},
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
	}
	p, err := proc.StartChild(ctx, exe, bind, log, func() {
		c.transport.CloseIdleConnections()
		onExit(c)
	})
	if err != nil {
		return nil, err
	}
	c.Child = p
	c.proxy = newProxy(c)
	return c, nil
}

// newProxy forwards requests to the Child's socket (docs/PROCESS_MODEL.md §8.2).
func newProxy(c *child) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			rewrite(pr, c.principal, c.Token)
		},
		Transport: c.transport,
		ErrorLog:  slog.NewLogLogger(c.Log.Handler(), slog.LevelWarn),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return // the client went away
			}
			c.Log.WarnContext(r.Context(), "forwarding to Child failed", "err", err, "childAlive", c.Alive())
			translog.From(r.Context()).Fail("the Child did not answer", err)
			w.Header().Set("Retry-After", "1")
			http.Error(w, "The service is temporarily unavailable. Please try again.", http.StatusServiceUnavailable)
		},
	}
}

// rewrite prepares a request for the Child: it replaces any client-supplied
// X-YaWMS-* header with the binding's principal and token, adds what the Child
// logs with the request (its id and how long it waited), and removes the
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
	translog.From(pr.In.Context()).Set(func(e *store.LogEntry) {
		pr.Out.Header.Set(proc.HeaderRequestID, e.RequestID)
		pr.Out.Header.Set(proc.HeaderWait, strconv.FormatInt(e.WaitMs, 10))
	})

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
