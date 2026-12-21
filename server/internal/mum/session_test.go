package mum

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSessionLookupAndExpiry(t *testing.T) {
	f := newFront("unused", 10, slog.New(slog.DiscardHandler))
	s, token := f.newSession(nil)
	f.register(s)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if f.lookup(req) != nil {
		t.Fatal("request without cookie found a session")
	}
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: token})
	if f.lookup(req) != s {
		t.Fatal("cookie did not find its session")
	}

	s.lastSeen.Store(time.Now().Add(-time.Hour).UnixNano())
	f.expireIdle(time.Minute, time.Second)
	if f.lookup(req) != nil {
		t.Fatal("idle session was not removed")
	}
	// A request that looked the session up just before it expired must not
	// start a Child for it (expireIdle marks it in a goroutine).
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, err := f.childOf(context.Background(), s)
		if errors.Is(err, errSessionExpired) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("childOf on an expired session: err = %v, want errSessionExpired", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChildLimit(t *testing.T) {
	f := newFront("unused", 1, slog.New(slog.DiscardHandler))
	f.starting = 1 // one Child is being started
	s, _ := f.newSession(nil)
	if _, err := f.childOf(context.Background(), s); !errors.Is(err, errChildLimit) {
		t.Fatalf("err = %v, want errChildLimit", err)
	}
}
