package extmodule_test

import (
	"context"
	"math"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/usage"
)

// TestHookInputsCarryUsage (EXT-24): a Stop hook receives the turn's
// usage (with its cost when the model is priced), and SessionStart on
// resume receives Claude Code's seconds_since_last_response,
// context_tokens, prompt_cache_likely_expired and
// estimated_cache_write_usd.
func TestHookInputsCarryUsage(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	f64 := func(f float64) *float64 { return &f }
	e := newEnv(t, envOpts{
		modules: func() []application.Module { return []application.Module{&usage.Module{}} },
		configure: func(c *config.Config) {
			p := c.Providers.Registry["fake"]
			p.Models = []config.ModelConfig{{ID: "sxh-fake-1", Pricing: &config.ModelPricing{
				InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: f64(0.3), CacheWritePerMTok: f64(3.75),
			}}}
			c.Providers.Registry["fake"] = p
			c.Hooks.SessionStart = hookList(log.spec("SessionStart", "", ""))
			c.Hooks.Stop = hookList(log.spec("Stop", "", ""))
		},
	})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}, Usage: providers.Usage{
		InputTokens: 100, OutputTokens: 20, CacheReadTokens: 50, CacheWriteTokens: 10,
	}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	stop := log.wait("Stop", 1)[0]
	u, ok := stop["usage"].(map[string]any)
	if !ok {
		t.Fatalf("Stop input has no usage: %v", stop)
	}
	for k, want := range map[string]float64{"input_tokens": 100, "output_tokens": 20, "cache_read_input_tokens": 50, "cache_creation_input_tokens": 10, "requests": 1} {
		if u[k] != want {
			t.Fatalf("Stop usage %s = %v, want %v (%v)", k, u[k], want, u)
		}
	}
	// 100*3 + 20*15 + 50*0.3 + 10*3.75 per million tokens (whole micro-USD).
	if c, _ := u["cost_usd"].(float64); math.Abs(c-0.0006525) > 1e-6 {
		t.Fatalf("Stop usage cost_usd = %v", u["cost_usd"])
	}
	first := log.wait("SessionStart", 1)[0]
	if _, has := first["context_tokens"]; has || first["source"] != "startup" {
		t.Fatalf("a fresh SessionStart carries resume fields: %v", first)
	}

	// After a restart the next turn's SessionStart is a resume.
	e.d.Restart(t)
	e.c = e.d.Client(t)
	if _, err := e.c.SessionAttach(context.Background(), sid, "controller"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"back"}})
	if tr := e.run(e.c, sid, "again"); tr.Status != "COMPLETED" {
		t.Fatalf("turn after restart = %+v", tr)
	}
	resume := log.wait("SessionStart", 2)[1]
	if resume["source"] != "resume" || resume["context_tokens"] != float64(180) || resume["model"] != "sxh-fake-1" {
		t.Fatalf("resume SessionStart = %v", resume)
	}
	if s, ok := resume["seconds_since_last_response"].(float64); !ok || s < 0 || s > 120 {
		t.Fatalf("seconds_since_last_response = %v", resume["seconds_since_last_response"])
	}
	if resume["prompt_cache_likely_expired"] != false {
		t.Fatalf("prompt_cache_likely_expired = %v", resume["prompt_cache_likely_expired"])
	}
	if c, _ := resume["estimated_cache_write_usd"].(float64); math.Abs(c-0.000675) > 1e-9 {
		t.Fatalf("estimated_cache_write_usd = %v", resume["estimated_cache_write_usd"])
	}
	// The second turn reported no usage: its Stop input has none.
	if stop2 := log.wait("Stop", 2)[1]; stop2["usage"] != nil {
		t.Fatalf("Stop without reported usage carries %v", stop2["usage"])
	}
}
