package child

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/proc"
)

// TestControlProtocol runs a Child in-process over pipes: ready, bind, bound,
// requests with right and wrong credentials, shutdown.
func TestControlProtocol(t *testing.T) {
	dir, err := os.MkdirTemp("", "yw") // short: socket paths are limited to ~100 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), &config.Config{RuntimeDir: dir}, slog.New(slog.DiscardHandler), "t1", inR, outW)
		outW.Close()
	}()
	out := bufio.NewScanner(outR)
	enc := json.NewEncoder(inW)

	ready := read(t, out)
	if ready.Type != proc.MsgReady || ready.Socket == "" {
		t.Fatalf("first message = %+v, want ready with socket", ready)
	}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", ready.Socket)
		},
	}}
	getPath := func(path, principal, token string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodGet, "http://child"+path, nil)
		req.Header.Set(proc.HeaderPrincipal, principal)
		req.Header.Set(proc.HeaderToken, token)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}
	get := func(principal, token string) (int, string) {
		res, body := getPath("/", principal, token)
		return res.StatusCode, body
	}

	if code, _ := get("s1", "tok"); code != http.StatusServiceUnavailable {
		t.Errorf("before bind: status %d, want 503", code)
	}

	if err := enc.Encode(proc.Message{Type: proc.MsgBind, Kind: proc.KindSession, PrincipalID: "s1", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	if m := read(t, out); m.Type != proc.MsgBound || m.PrincipalID != "s1" {
		t.Fatalf("after bind: %+v, want bound s1", m)
	}

	// Not logged in: "/" is the login page, with its files under /assets/.
	res, body := getPath("/", "s1", "tok")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `id="login-form"`) {
		t.Errorf("bound principal: status %d, body %q", res.StatusCode, body)
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("login page CSP = %q", csp)
	}
	for _, a := range []struct{ path, ctype string }{
		{"/assets/login.js", "javascript"},
		{"/assets/login.css", "text/css"},
		{"/assets/favicon.svg", "image/svg+xml"},
		{"/assets/fonts/material-icons.woff2", "font/woff2"},
		{"/assets/fonts/ChocolateClassicalSans-Regular.ttf", "font/ttf"},
		// Third-party licenses ship with the fonts they cover.
		{"/assets/fonts/LICENSE-material-icons.txt", "text/plain"},
		{"/assets/fonts/OFL-ChocolateClassicalSans.txt", "text/plain"},
	} {
		res, _ := getPath(a.path, "s1", "tok")
		if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Type"), a.ctype) {
			t.Errorf("%s: status %d, Content-Type %q", a.path, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
	for _, p := range []string{"/assets/", "/assets/missing.js", "/assets/../login.html", "/login.html", "/other"} {
		if res, _ := getPath(p, "s1", "tok"); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, res.StatusCode)
		}
	}
	if res, _ := getPath("/assets/login.js", "s2", "tok"); res.StatusCode != http.StatusForbidden {
		t.Errorf("asset for other principal: status %d, want 403", res.StatusCode)
	}
	if code, _ := get("s2", "tok"); code != http.StatusForbidden {
		t.Errorf("other principal: status %d, want 403", code)
	}
	if code, _ := get("s1", "wrong"); code != http.StatusForbidden {
		t.Errorf("wrong token: status %d, want 403", code)
	}

	if err := enc.Encode(proc.Message{Type: proc.MsgShutdown, GraceMs: 1000}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Child did not stop after shutdown")
	}
	if _, err := os.Stat(ready.Socket); !os.IsNotExist(err) {
		t.Errorf("socket file left behind: %v", err)
	}
}

// TestLoggedInSession: a Child bound with a user serves the "logged in as"
// page instead of the login page.
func TestLoggedInSession(t *testing.T) {
	dir, err := os.MkdirTemp("", "yw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		_ = Run(context.Background(), &config.Config{RuntimeDir: dir}, slog.New(slog.DiscardHandler), "t3", inR, outW)
		outW.Close()
	}()
	t.Cleanup(func() { inW.Close() }) // EOF stops the Child
	out := bufio.NewScanner(outR)
	enc := json.NewEncoder(inW)
	ready := read(t, out)

	// A user without an id is refused, and the Child stays unbound.
	if err := enc.Encode(proc.Message{Type: proc.MsgBind, Kind: proc.KindSession, PrincipalID: "s1", Token: "tok", Username: "anna"}); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(proc.Message{Type: proc.MsgBind, Kind: proc.KindSession, PrincipalID: "s1", Token: "tok",
		UserID: "u1", Username: "anna", DisplayName: "Anna <Admin>"}); err != nil {
		t.Fatal(err)
	}
	if m := read(t, out); m.Type != proc.MsgBound {
		t.Fatalf("after bind: %+v, want bound", m)
	}

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", ready.Socket)
		},
	}}
	req, _ := http.NewRequest(http.MethodGet, "http://child/", nil)
	req.Header.Set(proc.HeaderPrincipal, "s1")
	req.Header.Set(proc.HeaderToken, "tok")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	body := string(b)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Logged in as") {
		t.Fatalf("status %d, body %q", res.StatusCode, body)
	}
	if !strings.Contains(body, "Anna &lt;Admin&gt;") || !strings.Contains(body, ">anna<") {
		t.Errorf("user not shown (escaped): %q", body)
	}
	if strings.Contains(body, `id="login-form"`) {
		t.Error("logged-in session got the login page")
	}
}

// TestParentGone: EOF on the control channel stops the Child at once.
func TestParentGone(t *testing.T) {
	dir, err := os.MkdirTemp("", "yw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), &config.Config{RuntimeDir: dir}, slog.New(slog.DiscardHandler), "t2", inR, outW)
	}()
	read(t, bufio.NewScanner(outR)) // ready
	inW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Child did not stop when its stdin closed")
	}
}

func read(t *testing.T, sc *bufio.Scanner) proc.Message {
	t.Helper()
	if !sc.Scan() {
		t.Fatalf("control channel closed: %v", sc.Err())
	}
	var m proc.Message
	if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}
