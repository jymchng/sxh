package usage_test

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/usage"
	"github.com/sxh-io/sxh/pkg/client"
)

// fastResult calls session.fast_mode.
func (e *env) fast(t *testing.T, mode string) usage.FastModeResult {
	t.Helper()
	var res usage.FastModeResult
	if err := e.c.Do(context.Background(), "session.fast_mode", map[string]any{"session_id": e.sid, "mode": mode}, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// PROMPT-27: /fast as Claude Code 2.1.337: on a provider that gives
// fast output on the session's model, the requests ask for it; the
// message is Claude Code's; off and toggling follow.
func TestFastModeSameModel(t *testing.T) {
	e := start(t, fakeModels)
	f := e.d.Fake()
	if res := e.fast(t, "on"); !res.Enabled || !res.Changed || res.ModelSwitched || res.Text != "↯ Fast mode ON · faster output" {
		t.Fatalf("on: %+v", res)
	}
	e.runTurn(t, "quick", client.SubmitOptions{})
	reqs := f.Requests()
	if got := reqs[len(reqs)-1]; got.Speed != providers.SpeedFast || got.Model != "sxh-fake-1" {
		t.Fatalf("request speed=%q model=%q", got.Speed, got.Model)
	}
	if res := e.fast(t, ""); res.Enabled || res.Text != "Fast mode OFF" {
		t.Fatalf("toggle: %+v", res)
	}
	e.runTurn(t, "slow", client.SubmitOptions{})
	reqs = f.Requests()
	if got := reqs[len(reqs)-1]; got.Speed != "" {
		t.Fatalf("off: speed=%q", got.Speed)
	}
	if res := e.fast(t, "maybe"); res.Changed || res.Text != `Unknown argument "maybe". Use: /fast [on|off]` {
		t.Fatalf("bad arg: %+v", res)
	}
	t.Setenv("CLAUDE_CODE_DISABLE_FAST_MODE", "1")
	if res := e.fast(t, "on"); res.Changed || res.Text != "Fast mode is not available" {
		t.Fatalf("disabled: %+v", res)
	}
}

// PROMPT-27: on an anthropic provider a model without fast output is
// switched to Claude Code's Opus, as /fast does.
func TestFastModeSwitchesAnthropicModel(t *testing.T) {
	e := start(t, func(c *config.Config) {
		c.Providers.Registry["claude"] = config.ProviderConfig{Type: "anthropic", Model: "claude-sonnet-5-5", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY",
			Models: []config.ModelConfig{{ID: "claude-sonnet-5-5", Display: "Sonnet 5.5"}, {ID: "claude-opus-5-5", Display: "Opus 5.5"}}}
	})
	ctx := context.Background()
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("claude/claude-sonnet-5-5")}); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Session struct {
			FastModel   string `json:"fast_model"`
			FastPreview bool   `json:"fast_preview"`
			FastPrice   string `json:"fast_price"`
		} `json:"session"`
	}
	if err := e.c.Do(ctx, "model.list", map[string]any{"session_id": e.sid}, &list); err != nil {
		t.Fatal(err)
	}
	// The price is Claude Code's text with an API key ("$8/$40 per
	// Mtok", 2.1.354), not "2x <model> standard price".
	if list.Session.FastModel != "Opus 5.5" || list.Session.FastPreview || list.Session.FastPrice != "$8/$40 per Mtok" {
		t.Fatalf("model.list fast model %+v", list.Session)
	}
	res := e.fast(t, "on")
	want := "↯ Fast mode ON · model set to Opus 5.5 · $8/$40 per Mtok"
	if !res.ModelSwitched || res.Provider != "claude" || res.Model != "claude-opus-5-5" || res.Text != want {
		t.Fatalf("on: %+v", res)
	}
	// Already on a fast model: no switch.
	if res := e.fast(t, "on"); res.ModelSwitched || res.Text != "↯ Fast mode ON · $8/$40 per Mtok" {
		t.Fatalf("again: %+v", res)
	}
}
