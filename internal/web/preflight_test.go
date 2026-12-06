package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestDomainPreflight runs the domain safety check against a local
// stand-in for the domain service (TOOL-63, TOOL-64): allowed hosts are
// fetched and remembered, blocked hosts and failed checks refuse the
// fetch with Claude Code's texts, and no check runs when it is skipped.
func TestDomainPreflight(t *testing.T) {
	var checks atomic.Int32
	var verdicts = map[string]func(w http.ResponseWriter){
		"127.0.0.1":    func(w http.ResponseWriter) { fmt.Fprint(w, `{"domain":"127.0.0.1","can_fetch":true}`) },
		"blocked.test": func(w http.ResponseWriter) { fmt.Fprint(w, `{"can_fetch":false}`) },
		"limited.test": func(w http.ResponseWriter) { w.WriteHeader(http.StatusTooManyRequests) },
		"broken.test":  func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
		"array.test":   func(w http.ResponseWriter) { fmt.Fprint(w, `[true]`) },
		"slow.test":    func(w http.ResponseWriter) { time.Sleep(300 * time.Millisecond) },
	}
	var gotUA atomic.Value
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checks.Add(1)
		gotUA.Store(r.Header.Get("User-Agent"))
		if r.URL.Path != "/api/web/domain_info" {
			t.Errorf("path = %q", r.URL.Path)
		}
		v, ok := verdicts[r.URL.Query().Get("domain")]
		if !ok {
			t.Errorf("unexpected domain %q", r.URL.Query().Get("domain"))
			return
		}
		v(w)
	}))
	defer svc.Close()
	var pages atomic.Int32
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages.Add(1)
		fmt.Fprint(w, "hello")
	}))
	defer site.Close()

	f := testFetcher(site)
	f.UserAgent = "sxh-test"
	f.Preflight = &DomainCheck{URL: svc.URL + "/api/web/domain_info?domain=", RequestTimeout: 100 * time.Millisecond}
	// The service is plain HTTP while the site is TLS: both go through
	// the site's client, which can do either.
	ctx := context.Background()

	out, err := f.Fetch(ctx, "a", site.URL+"/")
	if err != nil || out.Page == nil || out.Page.Content != "hello" {
		t.Fatalf("allowed host: %v %+v", err, out)
	}
	if checks.Load() != 1 || gotUA.Load() != "sxh-test" {
		t.Fatalf("checks = %d, UA = %v", checks.Load(), gotUA.Load())
	}
	// Another URL on the same host: the allowed verdict is remembered.
	if _, err := f.Fetch(ctx, "b", site.URL+"/other"); err != nil || checks.Load() != 1 || pages.Load() != 2 {
		t.Fatalf("remembered: %v checks=%d pages=%d", err, checks.Load(), pages.Load())
	}

	cases := []struct{ host, code, text string }{
		{"blocked.test", CodeDomainBlocked, "sxh is unable to fetch from blocked.test"},
		{"array.test", CodePreflightFailed, "Unable to verify if domain array.test is safe to fetch. This may be due to network restrictions or enterprise security policies blocking claude.ai."},
		{"broken.test", CodePreflightFailed, "Unable to verify if domain broken.test is safe to fetch. This may be due to network restrictions or enterprise security policies blocking claude.ai."},
		{"slow.test", CodePreflightDeadline, "Unable to verify if domain slow.test is safe to fetch. This may be due to network restrictions or enterprise security policies blocking claude.ai."},
		{"limited.test", CodePreflightLimited, "The safety check for domain limited.test is rate-limited (too many domain checks from this network; the limit is shared and can stay exhausted for minutes). Do not retry web_fetch in a loop or sleep to wait it out; continue without this page and report that its safety check was rate-limited. A single later attempt is fine; if that is rate-limited too, stop."},
	}
	for _, c := range cases {
		_, err := f.Fetch(ctx, c.host, "http://"+c.host+"/page")
		var fe *Error
		if !errors.As(err, &fe) || fe.Code != c.code || fe.Msg != c.text {
			t.Errorf("%s: err = %v (%+v)", c.host, err, fe)
		}
	}
	// A refused host is asked again next time (only allowed ones are kept).
	before := checks.Load()
	_, _ = f.Fetch(ctx, "again", "https://blocked.test/")
	if checks.Load() != before+1 {
		t.Errorf("blocked verdict was cached")
	}
	if pages.Load() != 2 {
		t.Errorf("a refused host was fetched: pages = %d", pages.Load())
	}

	// Skipped (Preflight nil): no check at all.
	f.Preflight = nil
	before = checks.Load()
	if _, err := f.Fetch(ctx, "c", site.URL+"/skip"); err != nil || checks.Load() != before {
		t.Fatalf("skip: %v checks=%d", err, checks.Load())
	}

	// The web_fetch tool returns the refusal as an error result.
	f.Preflight = &DomainCheck{URL: svc.URL + "/api/web/domain_info?domain="}
	tool := &FetchTool{Fetcher: f, Summarize: func(context.Context, string) (string, error) { return "x", nil }}
	res, err := tool.Execute(ctx, []byte(`{"url":"https://blocked.test/a","prompt":"p"}`))
	if err != nil || !res.IsError || res.Output != "sxh is unable to fetch from blocked.test" {
		t.Fatalf("tool: %v %+v", err, res)
	}
}

func TestDomainCheckCacheBounds(t *testing.T) {
	now := time.Unix(0, 0)
	d := &DomainCheck{now: func() time.Time { return now }}
	for i := range PreflightCacheMax + 10 {
		d.remember(fmt.Sprintf("h%d.test", i))
		now = now.Add(time.Millisecond)
	}
	if len(d.allowed) != PreflightCacheMax {
		t.Fatalf("size = %d", len(d.allowed))
	}
	if d.cached("h0.test") || !d.cached(fmt.Sprintf("h%d.test", PreflightCacheMax+9)) {
		t.Fatal("oldest host should be gone, newest kept")
	}
	now = now.Add(PreflightCacheTTL)
	if d.cached(fmt.Sprintf("h%d.test", PreflightCacheMax+9)) {
		t.Fatal("entry outlived its TTL")
	}
	if !strings.HasPrefix(DefaultPreflightURL, "https://api.anthropic.com/api/web/domain_info?domain=") {
		t.Fatal("endpoint")
	}
}
