package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestAddress(t *testing.T) {
	for _, addr := range []string{"http://example.com", "https://example.org/key", "https://user@example.org", "https://test.org?token=x", "example.org", "http://localhost.example.org"} {
		if _, err := New(addr, "x"); err == nil {
			t.Error("accepted", addr)
		}
	}
	for _, addr := range []string{"http://[::1]:8080/", "http://localhost", "https://example.org"} {
		if _, err := New(addr, "x"); err != nil {
			t.Error(addr, err)
		}
	}
}

func TestRejectRedirect(t *testing.T) {
	var followed atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/other", 307)
	}))
	defer h.Close()
	c, _ := New(h.URL, "key")
	if _, err := c.List(t.Context()); err == nil || followed.Load() {
		t.Fatal("followed API redirect")
	}
	if _, err := c.Connect(t.Context(), Box{ID: "box", Running: true}); err == nil || followed.Load() {
		t.Fatal("followed WS redirect")
	}
}

func TestRestartReconcilesWithoutRetry(t *testing.T) {
	for _, after := range []string{"original", "replacement"} {
		var count atomic.Int32
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "POST" {
				count.Add(1)
				w.WriteHeader(504)
				return
			}
			fmt.Fprintf(w, `{"instances":[{"id":"alpha","running":true,"started_at":%q}]}`, after)
		}))
		c, _ := New(h.URL, "key")
		err := c.Change(t.Context(), Box{ID: "alpha", Running: true, Started: "original"}, "restart")
		h.Close()
		if count.Load() != 1 || (err == nil) != (after == "replacement") {
			t.Error(after, count.Load(), err)
		}
	}
}
