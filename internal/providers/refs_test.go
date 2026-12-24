package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func refCatalog(d *Discoverer) *Catalog {
	return NewCatalog("one",
		ProviderSpec{Name: "one", Type: "openai", DefaultModel: "m1", Models: []ModelInfo{{ID: "m1", Aliases: []string{"fast"}}, {ID: "shared"}}},
		ProviderSpec{Name: "two", Type: "openai", DefaultModel: "t1", Models: []ModelInfo{{ID: "t1", Aliases: []string{"deep"}}, {ID: "shared"}}},
		ProviderSpec{Name: "disc", Type: "openai", Discoverer: d,
			Allowed: func(id string) bool { return strings.HasPrefix(id, "gpt-") }},
	)
}

// TestResolveRef (CONF-22): provider/model, provider/, ids and aliases
// across providers.
func TestResolveRef(t *testing.T) {
	var hits atomic.Int64
	srv := modelsServer(t, &hits, gatewayModels, 200)
	c := refCatalog(&Discoverer{URL: srv.URL + "/v1/models", Header: http.Header{"Authorization": {"Bearer k"}}})
	ctx := context.Background()
	for _, tc := range []struct{ current, ref, provider, model string }{
		{"", "two/t1", "two", "t1"},
		{"", "two/", "two", ""},
		{"", "fast", "one", "fast"},
		{"", "deep", "two", "deep"},
		{"two", "shared", "two", "shared"}, // the current provider first
		{"", "shared", "one", "shared"},
		{"two", "m1", "one", "m1"},
		{"", "gpt-6-luna", "disc", "gpt-6-luna"}, // discovered
		{"", "unknown/x", "one", "unknown/x"},    // not a provider: a model id with a slash
		{"two", "nobody-lists-it", "two", "nobody-lists-it"},
		{"two", "", "two", ""},
	} {
		p, m := c.ResolveRef(ctx, tc.current, tc.ref)
		if p != tc.provider || m != tc.model {
			t.Errorf("ResolveRef(%q, %q) = %s, %s; want %s, %s", tc.current, tc.ref, p, m, tc.provider, tc.model)
		}
	}
	// The allow list hides what the endpoint lists beyond it, and makes
	// the list authoritative.
	ms, auth := c.Models(ctx, "disc")
	if len(ms) != 1 || ms[0].ID != "gpt-6-luna" || !auth {
		t.Fatalf("disc models = %+v (authoritative %v)", ms, auth)
	}
	if err := c.Validate(ctx, "disc", "small"); err == nil {
		t.Fatal("a model outside the allow list was accepted")
	}
	// A provider without a default model uses the first it lists.
	if got := c.EffectiveDefault(ctx, "disc"); got != "gpt-6-luna" {
		t.Fatalf("EffectiveDefault = %q", got)
	}
	if info, known, _ := c.Resolve(ctx, "disc", ""); !known || info.ID != "gpt-6-luna" {
		t.Fatalf("Resolve default = %+v %v", info, known)
	}
}

// TestDiscoveryDiskCacheAndRefresh (CONF-23): a listing survives a
// restart and a dead endpoint; Refresh fetches whatever the age.
func TestDiscoveryDiskCacheAndRefresh(t *testing.T) {
	var hits atomic.Int64
	srv := modelsServer(t, &hits, gatewayModels, 200)
	path := filepath.Join(t.TempDir(), "cache", "models", "gw.json")
	hdr := http.Header{"Authorization": {"Bearer k"}}
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	d := &Discoverer{URL: srv.URL + "/v1/models", Header: hdr, CachePath: path, TTL: time.Hour, now: clock}
	ctx := context.Background()
	if ms, ok, err := d.Models(ctx); !ok || err != nil || len(ms) != 3 {
		t.Fatalf("first listing: %v %v %v", ms, ok, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "gpt-6-luna") || strings.Contains(string(raw), "Bearer") {
		t.Fatalf("cache file: %v %s", err, raw)
	}
	if st := d.Status(ctx); !st.OK || st.Stale || st.Err != "" {
		t.Fatalf("status = %+v", st)
	}
	// A new daemon: the listing comes from disk, nothing is fetched.
	d2 := &Discoverer{URL: srv.URL + "/v1/models", Header: hdr, CachePath: path, TTL: time.Hour, now: clock}
	if ms, ok, _ := d2.Models(ctx); !ok || len(ms) != 3 || hits.Load() != 1 {
		t.Fatalf("from disk: %v %v, %d fetches", ms, ok, hits.Load())
	}
	// Refresh fetches at once.
	if err := d2.Refresh(ctx); err != nil || hits.Load() != 2 {
		t.Fatalf("refresh: %v, %d fetches", err, hits.Load())
	}
	// Another endpoint: the file of the old one is not used.
	other := modelsServer(t, &hits, `{"data":[{"id":"x"}]}`, 500)
	d3 := &Discoverer{URL: other.URL + "/v1/models", Header: hdr, CachePath: path, now: clock}
	if _, ok, err := d3.Models(ctx); ok || err == nil {
		t.Fatalf("listing of another endpoint served: %v %v", ok, err)
	}
	if st := d3.Status(ctx); st.OK || !strings.Contains(st.Err, "500") {
		t.Fatalf("status = %+v", st)
	}
}

// TestSendWithKeyRetriesOnceAfter401 (CONF-25).
func TestSendWithKeyRetriesOnceAfter401(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer new" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	ctx := context.Background()
	build := func(key string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader("{}"))
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		return req, err
	}
	keys := []string{"old", "new"}
	calls := 0
	key := func(_ context.Context, refresh bool) (string, error) {
		calls++
		if refresh {
			return keys[1], nil
		}
		return keys[0], nil
	}
	resp, err := SendWithKey(ctx, HTTPOptions{}, key, "", build)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || strings.Join(seen, ",") != "Bearer old,Bearer new" || calls != 2 {
		t.Fatalf("status %d, requests %v, %d key calls", resp.StatusCode, seen, calls)
	}
	// The same key again: the 401 is the answer.
	seen = nil
	same := func(context.Context, bool) (string, error) { return "old", nil }
	if resp, err = SendWithKey(ctx, HTTPOptions{}, same, "", build); err != nil || resp.StatusCode != 401 || len(seen) != 1 {
		t.Fatalf("same key: %v %v %v", resp, err, seen)
	}
	resp.Body.Close()
	// Without a KeyFunc the static key is sent and nothing is retried.
	seen = nil
	if resp, err = SendWithKey(ctx, HTTPOptions{}, nil, "new", build); err != nil || resp.StatusCode != 200 || len(seen) != 1 {
		t.Fatalf("static key: %v %v %v", resp, err, seen)
	}
	resp.Body.Close()
	// A key from the environment wins over the helper, as Claude Code
	// prefers ANTHROPIC_API_KEY to apiKeyHelper.
	seen, calls = nil, 0
	if resp, err = SendWithKey(ctx, HTTPOptions{}, key, "new", build); err != nil || resp.StatusCode != 200 || calls != 0 {
		t.Fatalf("environment key with a helper: %v %v, %d helper calls", resp, err, calls)
	}
	resp.Body.Close()
	// A failing helper is an error in Claude Code's words.
	bad := func(context.Context, bool) (string, error) { return "", errors.New("exited 1: no vault") }
	if _, err = SendWithKey(ctx, HTTPOptions{}, bad, "", build); err == nil || !strings.Contains(err.Error(), "apiKeyHelper failed: exited 1: no vault") {
		t.Fatalf("failing helper: %v", err)
	}
}

// A bare name several providers list: the default provider, then the
// settings file's order (WithOrder), which is the order the top-level
// "model" is settled with at daemon start. Without WithOrder: by name.
func TestResolveRefFollowsFileOrder(t *testing.T) {
	specs := []ProviderSpec{
		{Name: "main", Type: "openai", DefaultModel: "m", Models: []ModelInfo{{ID: "m"}}},
		{Name: "alpha", Type: "openai", DefaultModel: "a", Models: []ModelInfo{{ID: "a"}, {ID: "shared"}}},
		{Name: "zeta", Type: "openai", DefaultModel: "z", Models: []ModelInfo{{ID: "z"}, {ID: "shared"}, {ID: "both"}}},
		{Name: "extra", Type: "openai", DefaultModel: "e", Models: []ModelInfo{{ID: "e"}, {ID: "both"}, {ID: "late"}}},
	}
	ctx := context.Background()
	if p, _ := NewCatalog("main", specs...).ResolveRef(ctx, "", "shared"); p != "alpha" {
		t.Errorf("no order: %s, want alpha (name order)", p)
	}
	c := NewCatalog("main", specs...).WithOrder([]string{"main", "zeta", "alpha", "gone"})
	for _, tc := range []struct{ current, ref, provider string }{
		{"", "shared", "zeta"},       // file order, not name order
		{"alpha", "shared", "alpha"}, // the current provider first
		{"main", "both", "zeta"},     // a provider outside the file order comes last
		{"main", "late", "extra"},
	} {
		if p, _ := c.ResolveRef(ctx, tc.current, tc.ref); p != tc.provider {
			t.Errorf("ResolveRef(%q, %q) = %s, want %s", tc.current, tc.ref, p, tc.provider)
		}
	}
	if got := strings.Join(c.Providers(), ","); got != "alpha,extra,main,zeta" {
		t.Errorf("listing order changed: %s", got)
	}
}
