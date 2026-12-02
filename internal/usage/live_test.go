package usage_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestLiveDaemonTurnUsageAndModels runs a real daemon against a live
// OpenAI-compatible endpoint (opt-in: SXH_LIVE_OPENAI=1; endpoint from
// SXH_LIVE_BASE_URL, SXH_LIVE_MODEL, SXH_LIVE_API_KEY, defaulting to the
// local gateway): model discovery, a tool-using turn at high effort, and
// usage/cost accounting from the provider's real usage reports.
func TestLiveDaemonTurnUsageAndModels(t *testing.T) {
	if os.Getenv("SXH_LIVE_OPENAI") != "1" {
		t.Skip("set SXH_LIVE_OPENAI=1 to run live provider tests")
	}
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	base, model := get("SXH_LIVE_BASE_URL", "http://localhost:4000/v1"), get("SXH_LIVE_MODEL", "gpt-6-luna")
	t.Setenv("SXH_LIVE_KEY_FOR_TEST", get("SXH_LIVE_API_KEY", "dummy"))

	e := start(t, func(c *config.Config) {
		c.Providers.Registry["live"] = config.ProviderConfig{
			Type: "openai", Model: model, BaseURL: base, APIKeyEnv: "SXH_LIVE_KEY_FOR_TEST",
			Timeout: config.Duration(3 * time.Minute), DiscoverModels: true,
			Models: []config.ModelConfig{{ID: model, Aliases: []string{"live-default"}, Pricing: pricing(1.25, 10)}},
		}
		c.Providers.Default = "live"
	})
	e.wait = 3 * time.Minute
	ctx := context.Background()

	l, err := e.c.ModelList(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := l.Find("live", "live-default")
	if !ok || m.ContextWindow <= 0 || m.MaxOutput <= 0 || !m.SupportsEffort || !m.Priced {
		t.Fatalf("live model = %+v", m)
	}
	t.Logf("model.list: %s context_window=%d max_output=%d session=%+v", m.Model, m.ContextWindow, m.MaxOutput, *l.Session)

	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("live-default"), Effort: client.String("high")}); err != nil {
		t.Fatal(err)
	}
	tr := e.runTurn(t, "Use the list_directory tool on \".\" and then tell me how many entries it returned.", client.SubmitOptions{})
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	evs := e.events(t, "usage.recorded")
	if len(evs) < 2 {
		t.Fatalf("expected a tool call and an answer, got %d usage events", len(evs))
	}
	var last client.UsageRecordedEvent
	for _, raw := range evs {
		var u client.UsageRecordedEvent
		if err := json.Unmarshal(raw, &u); err != nil {
			t.Fatal(err)
		}
		if u.Provider != "live" || u.Model != model || u.InputTokens <= 0 || u.OutputTokens <= 0 || !u.Priced ||
			u.CostMicroUSD == nil || *u.CostMicroUSD <= 0 || u.DurationMS <= 0 {
			t.Fatalf("usage.recorded = %+v", u)
		}
		last = u
	}
	su, err := e.c.SessionUsage(ctx, e.sid, false)
	if err != nil || su.Totals.Requests != int64(len(evs)) || *su.Totals.CostMicroUSD != *last.SessionTotals.CostMicroUSD {
		t.Fatalf("session.usage = %+v (%v)", su, err)
	}
	t.Logf("turn result %q; %d calls, totals %+v cost $%.6f wall %dms api %dms",
		tr.Result, len(evs), su.Totals, float64(*su.Totals.CostMicroUSD)/1e6, su.WallMS, su.APIMS)
}
