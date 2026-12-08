package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// AGENT-31, AGENT-32: the Agent tool's model aliases map onto the
// session's provider: the provider's own aliases first, then on an
// anthropic provider ANTHROPIC_DEFAULT_<ALIAS>_MODEL and Claude Code's
// alias table; elsewhere nothing (the parent's model).
func TestAgentModelAliases(t *testing.T) {
	t.Setenv("SXH_ANTHROPIC_DEFAULT_FABLE_MODEL", "")
	t.Setenv("ANTHROPIC_DEFAULT_FABLE_MODEL", "")
	t.Setenv("SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL", "")
	t.Setenv("ANTHROPIC_DEFAULT_HAIKU_MODEL", "my-haiku")
	cfg := config.Default()
	cfg.Providers.Default = "claude"
	cfg.Providers.Registry = map[string]config.ProviderConfig{
		"claude": {Type: "anthropic", Model: "claude-opus-5-5", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY",
			Models: []config.ModelConfig{{ID: "claude-opus-5-5"}, {ID: "claude-sonnet-4-6", Aliases: []string{"sonnet"}}}},
		"gw": {Type: "openai", Model: "gpt-6-luna", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY",
			Models: []config.ModelConfig{{ID: "gpt-6-luna"}, {ID: "gpt-6-terra", Aliases: []string{"opus"}}}},
	}
	reg, err := buildProviders(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &Services{cfg: &cfg, provReg: reg}
	ctx := context.Background()
	for _, c := range []struct{ prov, alias, want string }{
		{"claude", "opus", "claude-opus-5-5"},
		{"claude", "sonnet", "claude-sonnet-4-6"}, // the provider's alias wins
		{"claude", "haiku", "my-haiku"},           // ANTHROPIC_DEFAULT_HAIKU_MODEL
		{"claude", "fable", "claude-fable-5-2"},
		{"gw", "opus", "gpt-6-terra"},
		{"gw", "sonnet", ""}, // no such alias: inherit
		{"gw", "haiku", ""},
	} {
		if got := s.aliasModel(ctx, c.prov, c.alias); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.prov, c.alias, got, c.want)
		}
	}
	m := &AgentsModule{s: s}
	for _, c := range []struct{ call, def, conf, want string }{
		{"opus", "haiku", "sonnet", "opus"},
		{"", "haiku", "sonnet", "haiku"},
		{"", "", "sonnet", "sonnet"},
		{"", "", "", ""},
		{"", "inherit", "sonnet", ""},
		{"", "", "inherit", ""},
	} {
		cfg.Agents.SubagentModel, cfg.Agents.SubagentModelForce = c.conf, false
		if got := m.subagentModelChoice(c.call, c.def); got != c.want {
			t.Errorf("choice(%q,%q,%q) = %q, want %q", c.call, c.def, c.conf, got, c.want)
		}
	}
	// CLAUDE_CODE_SUBAGENT_MODEL_FORCE: the configured model wins.
	cfg.Agents.SubagentModel, cfg.Agents.SubagentModelForce = "haiku", true
	for _, c := range []struct{ call, def, want string }{
		{"opus", "sonnet", "haiku"}, {"", "sonnet", "haiku"}, {"inherit", "sonnet", ""},
	} {
		if got := m.subagentModelChoice(c.call, c.def); got != c.want {
			t.Errorf("forced choice(%q,%q) = %q, want %q", c.call, c.def, got, c.want)
		}
	}
}
