package usage_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/usage"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestUsageObservedOverSocket: one daemon, two turns. usage.recorded and
// session.usage carry the prompt-cache state (SESS-20), runtime.usage
// {attribution: true} the 24-hour and 7-day breakdown (SESS-25), and
// /metrics the token, cost and request series (HEAD-22).
func TestUsageObservedOverSocket(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Match: "one", Steps: []fake.ScriptStep{{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 1000, Output: 200, CacheWrite: 30000}}}},
		{Match: "two", Steps: []fake.ScriptStep{{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 500, Output: 100, CacheRead: 30000}}}},
	}})
	e.runTurn(t, "one", client.SubmitOptions{})
	e.runTurn(t, "two", client.SubmitOptions{})

	evs := e.events(t, "usage.recorded")
	if len(evs) != 2 {
		t.Fatalf("usage.recorded = %d", len(evs))
	}
	var ev struct {
		PromptCache *dto.PromptCacheState `json:"prompt_cache"`
	}
	if err := json.Unmarshal(evs[1], &ev); err != nil {
		t.Fatal(err)
	}
	pc := ev.PromptCache
	if pc == nil || pc.Requests != 2 || pc.Hits != 1 || pc.ColdStarts != 1 || pc.Misses != 0 || !pc.Warm || !pc.CachingObserved ||
		pc.ExpiresAt == nil || pc.LastActivityAt == nil || pc.HitRatio == nil {
		t.Fatalf("usage.recorded prompt_cache: %+v", pc)
	}
	var su struct {
		PromptCache *dto.PromptCacheState `json:"prompt_cache"`
	}
	if err := e.c.Do(ctx, "session.usage", map[string]any{"session_id": e.sid}, &su); err != nil {
		t.Fatal(err)
	}
	if su.PromptCache == nil || su.PromptCache.Requests != 2 || su.PromptCache.TTL == "" {
		t.Fatalf("session.usage prompt_cache: %+v", su.PromptCache)
	}

	var ru struct {
		Attribution *dto.UsageAttribution `json:"attribution"`
	}
	if err := e.c.Do(ctx, "runtime.usage", map[string]any{"attribution": true, "session_id": e.sid}, &ru); err != nil {
		t.Fatal(err)
	}
	a := ru.Attribution
	if a == nil || a.Day.Requests != 2 || a.Week.Requests != 2 || a.Day.Sessions != 1 || a.Day.TotalWeight <= 0 {
		t.Fatalf("attribution: %+v", a)
	}
	if err := e.c.Do(ctx, "runtime.usage", map[string]any{}, &ru); err != nil {
		t.Fatal(err)
	}

	labels := `{model="sxh-fake-1",provider="fake",session_kind="main"`
	// The series are counted by an event listener, after the commit.
	snap := e.d.App.Metrics().Snapshot()
	for deadline := time.Now().Add(5 * time.Second); snap[usage.MetricRequests+labels+"}"] < 2 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
		snap = e.d.App.Metrics().Snapshot()
	}
	for series, want := range map[string]float64{
		usage.MetricTokens + labels + `,type="input"}`:       1500,
		usage.MetricTokens + labels + `,type="output"}`:      300,
		usage.MetricTokens + labels + `,type="cache_read"}`:  30000,
		usage.MetricTokens + labels + `,type="cache_write"}`: 30000,
		usage.MetricRequests + labels + "}":                  2,
	} {
		if got := snap[series]; got != want {
			t.Errorf("%s = %v, want %v (have %v)", series, got, want, snap)
		}
	}
	if got := snap[usage.MetricCostUSD+labels+"}"]; got <= 0 {
		t.Errorf("cost series = %v", got)
	}
}
