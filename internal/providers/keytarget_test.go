package providers

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Security re-review 2026-12-11 (finding D): a keyed request never
// follows a redirect to another origin (x-api-key is not stripped by
// Go's client), and its KeyFunc learns the URL the key is for.
func TestKeyedRequestsStayOnOrigin(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same" {
			http.Redirect(w, r, "/done", http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/done" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer first.Close()
	var target string
	key := func(ctx context.Context, refresh bool) (string, error) {
		target = KeyTarget(ctx)
		return "sk-test-redirect", nil
	}
	build := func(path string) func(string) (*http.Request, error) {
		return func(k string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, first.URL+path, bytes.NewReader([]byte("{}")))
			if err == nil && k != "" {
				req.Header.Set("x-api-key", k)
			}
			return req, err
		}
	}
	_, err := SendWithKey(context.Background(), HTTPOptions{Client: first.Client()}, key, "", build("/v1/messages"))
	if !errors.Is(err, ErrCrossOriginRedirect) || hits.Load() != 0 {
		t.Fatalf("cross-origin redirect: err %v, other hit %d times", err, hits.Load())
	}
	if target != first.URL+"/v1/messages" {
		t.Fatalf("key target %q", target)
	}
	// A static key too.
	if _, err := SendWithKey(context.Background(), HTTPOptions{Client: first.Client()}, nil, "sk-test-static", build("/x")); !errors.Is(err, ErrCrossOriginRedirect) || hits.Load() != 0 {
		t.Fatalf("static key: %v", err)
	}
	// Same origin redirects are followed.
	resp, err := SendWithKey(context.Background(), HTTPOptions{Client: first.Client()}, key, "", build("/same"))
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("same-origin redirect: %v %v", resp, err)
	}
	resp.Body.Close()
}
