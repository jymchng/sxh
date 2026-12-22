package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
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
		"claude": {Type: "anthropic", Model: "claude-opus-5-6", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY"},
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
		{"claude", "sonnet", "claude-sonnet-5-6"},
		{"claude", "Opus", "claude-opus-5-6"},
		{"claude", "claude-sonnet-4-6", "claude-sonnet-4-6"}, // an id stays
		{"gw", "opus", "gpt-6-terra"},
		{"gw", "sonnet", "sonnet"}, // no alias there: the name as it is
		{"claude", "best", "claude-opus-5-6"},
		{"claude", "sonnet[1m]", "claude-sonnet-5-6"},            // 1M already: no tag
		{"claude", "claude-opus-4-6[1m]", "claude-opus-4-6[1m]"}, // sent with the context-1m beta
		{"claude", "opusplan", "claude-sonnet-5-6"},              // outside plan mode
		{"gw", "best", "gpt-6-terra"},                            // its own opus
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

// The provider sxh sets up from the environment defaults as Claude Code
// 2.1.351 does: its "default" alias, opus[1m], which
// ANTHROPIC_DEFAULT_OPUS_MODEL moves ("x-opus[1m]": sent as x-opus with
// the context-1m beta). A configured provider keeps its own model.
func TestDetectedProviderDefaultsAsClaudeCode(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_MODEL", "SXH_ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_MODEL", "SXH_ANTHROPIC_DEFAULT_MODEL", "SXH_ANTHROPIC_DEFAULT_OPUS_MODEL"} {
		t.Setenv(k, "")
	}
	t.Setenv("ANTHROPIC_DEFAULT_OPUS_MODEL", "")
	cfg := config.Default()
	cfg.Providers.Default = "anthropic"
	cfg.Providers.Detected = true
	cfg.Providers.Registry = map[string]config.ProviderConfig{
		"anthropic": {Type: "anthropic", Model: config.DefaultAnthropicModel, BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY"},
	}
	reg, err := buildProviders(&cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Services{cfg: &cfg, provReg: reg}
	sess := &session.Session{ID: "s", Config: map[string]string{}}
	if p, m := s.ModelSelection(sess); p != "anthropic" || m != "claude-opus-5-6" {
		t.Fatalf("default: %s %s", p, m)
	}
	t.Setenv("ANTHROPIC_DEFAULT_OPUS_MODEL", "x-opus")
	if _, m := s.ModelSelection(sess); m != "x-opus[1m]" {
		t.Fatalf("pinned default: %s", m)
	}
	cfg.Providers.Detected = false
	if _, m := s.ModelSelection(sess); m != "claude-opus-5-6" {
		t.Fatalf("configured provider: %s", m)
	}
}
