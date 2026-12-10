package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// A session (or main-thread agent) whose model is a Claude Code alias
// ("sonnet") calls the provider with the model id, whatever request the
// daemon builds (compaction, /btw, summaries go through modelSettings);
// the session's configuration keeps the alias, as Claude Code's settings.
func TestCanonicalModelResolvesAliases(t *testing.T) {
	t.Setenv("SXH_ANTHROPIC_DEFAULT_SONNET_MODEL", "")
	t.Setenv("ANTHROPIC_DEFAULT_SONNET_MODEL", "")
	cfg := config.Default()
	cfg.Providers.Default = "claude"
	cfg.Providers.Registry = map[string]config.ProviderConfig{
		"claude": {Type: "anthropic", Model: "claude-opus-5-5", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY"},
		"gw": {Type: "openai", Model: "gpt-6-luna", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY",
			Models: []config.ModelConfig{{ID: "gpt-6-luna"}, {ID: "gpt-6-terra", Aliases: []string{"opus"}}}},
	}
	reg, err := buildProviders(&cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Services{cfg: &cfg, provReg: reg}
	ctx := context.Background()
	for _, c := range []struct{ prov, model, want string }{
		{"claude", "sonnet", "claude-sonnet-5-5"},
		{"claude", "Opus", "claude-opus-5-5"},
		{"claude", "claude-sonnet-4-6", "claude-sonnet-4-6"}, // an id stays
		{"gw", "opus", "gpt-6-terra"},
		{"gw", "sonnet", "sonnet"}, // no alias there: the name as it is
		{"claude", "", ""},
	} {
		if got := s.canonicalModel(ctx, c.prov, c.model); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.prov, c.model, got, c.want)
		}
	}
	t.Setenv("ANTHROPIC_DEFAULT_SONNET_MODEL", "my-sonnet")
	if got := s.canonicalModel(ctx, "claude", "sonnet"); got != "my-sonnet" {
		t.Errorf("ANTHROPIC_DEFAULT_SONNET_MODEL: %q", got)
	}
}
