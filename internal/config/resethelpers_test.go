package config

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// OWN-101 row 5: a settings change clears the apiKeyHelper and
// customHeadersHelper caches (Claude Code clears its credential caches
// in onChangeAppState): the next request runs the commands again, and
// a background run started before the reset does not store its result.
func TestResetHelperCaches(t *testing.T) {
	keyRuns, hdrRuns := 0, 0
	oldKey, oldHdr, oldClock := helperRun, headersRun, helperClock
	now := time.Unix(1000, 0)
	release := make(chan struct{})
	stale := false
	helperRun = func(context.Context, string) (string, error) {
		keyRuns++
		if stale {
			<-release
			return "sk-test-stale", nil
		}
		return "sk-test-run-" + strconv.Itoa(keyRuns), nil
	}
	headersRun = func(context.Context, string) (http.Header, error) {
		hdrRuns++
		h := http.Header{}
		h.Set("X-Run", strconv.Itoa(hdrRuns))
		return h, nil
	}
	helperClock = func() time.Time { return now }
	t.Cleanup(func() { helperRun, headersRun, helperClock = oldKey, oldHdr, oldClock })
	p := ProviderConfig{APIKeyHelper: "reset-test-key", CustomHeadersHelper: "reset-test-headers"}
	ctx := context.Background()
	if k, _ := p.HelperKey(ctx, false); k != "sk-test-run-1" {
		t.Fatalf("first key %q", k)
	}
	if h, _ := p.HelperHeaders(ctx, false); h.Get("X-Run") != "1" {
		t.Fatalf("first headers %v", h)
	}
	ResetHelperCaches()
	if k, _ := p.HelperKey(ctx, false); k != "sk-test-run-2" || keyRuns != 2 {
		t.Fatalf("after the reset: %q, %d runs", k, keyRuns)
	}
	if h, _ := p.HelperHeaders(ctx, false); h.Get("X-Run") != "2" || hdrRuns != 2 {
		t.Fatalf("headers after the reset: %v, %d runs", h, hdrRuns)
	}
	// A background refresh in flight across a reset is dropped.
	now = now.Add(time.Hour)
	stale = true
	if k, _ := p.HelperKey(ctx, false); k != "sk-test-run-2" {
		t.Fatalf("stale key %q", k)
	}
	ResetHelperCaches()
	stale = false
	close(release)
	time.Sleep(50 * time.Millisecond)
	if k, _ := p.HelperKey(ctx, false); k == "sk-test-stale" {
		t.Fatal("a run started before the reset stored its key")
	}
}
