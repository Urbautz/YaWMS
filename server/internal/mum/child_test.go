package mum

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"testing"

	"github.com/Urbautz/YaWMS/server/internal/proc"
)

func TestRewrite(t *testing.T) {
	in := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	in.Header.Set("X-YaWMS-Principal", "forged")
	in.Header.Set("x-yawms-token", "forged")
	in.Header.Set("X-Yawms-Other", "forged")
	in.AddCookie(&http.Cookie{Name: SessionCookie, Value: "secret"})
	in.AddCookie(&http.Cookie{Name: "pref", Value: "dark"})

	pr := &httputil.ProxyRequest{In: in, Out: in.Clone(in.Context())}
	rewrite(pr, "sess1", "tok1")

	h := pr.Out.Header
	if got := h.Get(proc.HeaderPrincipal); got != "sess1" {
		t.Errorf("principal = %q, want sess1", got)
	}
	if got := h.Values(proc.HeaderToken); len(got) != 1 || got[0] != "tok1" {
		t.Errorf("token = %q, want [tok1]", got)
	}
	if h.Get("X-Yawms-Other") != "" {
		t.Error("client-supplied X-YaWMS-* header was forwarded")
	}
	if _, err := pr.Out.Cookie(SessionCookie); err == nil {
		t.Error("session cookie was forwarded to the Child")
	}
	if ck, err := pr.Out.Cookie("pref"); err != nil || ck.Value != "dark" {
		t.Error("other cookies must be kept")
	}
	if pr.Out.URL.Scheme != "http" || pr.Out.URL.Host != "child" {
		t.Errorf("URL = %s", pr.Out.URL)
	}
}
