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
	get := func(principal, token string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, "http://child/", nil)
		req.Header.Set(proc.HeaderPrincipal, principal)
		req.Header.Set(proc.HeaderToken, token)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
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

	if code, body := get("s1", "tok"); code != http.StatusOK || !strings.Contains(body, "Hello, world!") {
		t.Errorf("bound principal: status %d, body %q", code, body)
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
