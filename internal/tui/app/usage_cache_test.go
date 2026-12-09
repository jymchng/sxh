package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// cacheEvent is a usage.recorded carrying prompt_cache and rate_limits.
func cacheEvent(f *fixture, warmFor time.Duration, resetIn time.Duration) {
	now := f.clock.Now().Unix()
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna",
		"input_tokens": 10, "output_tokens": 5, "cache_read_tokens": 9000,
		"prompt_cache": map[string]any{"warm": true, "caching_observed": true, "ttl": "5m", "requests": 2, "misses": 1,
			"hit_ratio": 0.5, "cache_write_tokens": 100, "miss_recache_tokens": 100, "last_miss_at": now - 10,
			"last_miss_cause": map[string]any{"causes": []string{"model_changed"}},
			"miss_causes":     map[string]any{"model_changed": 1}, "recache_tokens_if_cold": 9010,
			"last_activity_at": now, "expires_at": now + int64(warmFor/time.Second)},
		"rate_limits": []map[string]any{{"provider": "gateway", "name": "tokens", "label": "token limit",
			"used_percentage": 80, "resets_at": now + int64(resetIn/time.Second), "warning": true}},
	}))
}

// TestStatuslinePromptCacheAndRateLimits: the status line JSON carries
// Claude Code's prompt_cache object and the provider's rate_limits, and
// the command runs again when the warm cache expires or a window resets
// (CFG-07, CFG-08, SESS-20, SESS-26).
func TestStatuslinePromptCacheAndRateLimits(t *testing.T) {
	out := filepath.Join(t.TempDir(), "in.json")
	f := slFixture("cat > " + out + "; echo ready")(t)
	f.mustContain("ready")
	var delays []time.Duration
	saved := statuslineDelay
	statuslineDelay = func(d time.Duration, msg tea.Msg) tea.Cmd {
		delays = append(delays, d)
		return nil
	}
	defer func() { statuslineDelay = saved }()
	cacheEvent(f, 3*time.Minute, 10*time.Minute)
	f.send(statuslineTick{gen: f.m.cfg.sl.gen})
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var in statusline.Input
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	pc := in.PromptCache
	if pc == nil || !pc.Warm || !pc.CachingObserved || pc.TTL != "5m" || pc.Misses != 1 || pc.LastMissCause == nil ||
		pc.LastMissCause.Causes[0] != "model_changed" || pc.RecacheTokensIfCold == nil || *pc.RecacheTokensIfCold != 9010 {
		t.Fatalf("prompt_cache: %s", raw)
	}
	rl, ok := in.RateLimits["tokens"]
	if !ok || rl.UsedPercentage != 80 || rl.ResetsAt == nil {
		t.Fatalf("rate_limits: %s", raw)
	}
	if len(delays) == 0 || delays[len(delays)-1] != 3*time.Minute {
		t.Fatalf("no refresh scheduled at the cache expiry: %v", delays)
	}
	if d, ok := f.m.statuslineBoundary(f.clock.Now()); !ok || d != 3*time.Minute {
		t.Fatalf("next refresh %v %v, want the cache expiry", d, ok)
	}
	// Once cold, the next boundary is the window's reset; after it,
	// nothing is left to wait for and the window is dropped.
	f.clock.Advance(4 * time.Minute)
	if d, ok := f.m.statuslineBoundary(f.clock.Now()); !ok || d != 6*time.Minute {
		t.Fatalf("next refresh %v %v, want the reset", d, ok)
	}
	f.clock.Advance(7 * time.Minute)
	if _, ok := f.m.statuslineBoundary(f.clock.Now()); ok {
		t.Fatal("a boundary is left after the reset")
	}
	if in := f.m.statuslineInput(); in.RateLimits != nil || in.PromptCache == nil || in.PromptCache.Warm {
		t.Fatalf("after the reset: %+v %+v", in.RateLimits, in.PromptCache)
	}
}
