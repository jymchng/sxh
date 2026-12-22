package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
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
	reg, err := buildProviders(&cfg, nil)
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

// AGENT-34: agents.subagent_no_small_models (Claude Code's
// CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS) replaces a sonnet or haiku model
// with the provider's opus, else the parent's model; with neither the
// subagent is not started.
func TestSubagentNoSmallModels(t *testing.T) {
	cfg := config.Default()
	cfg.Providers.Default = "gw"
	cfg.Providers.Registry = map[string]config.ProviderConfig{
		"gw": {Type: "openai", Model: "gpt-6-luna", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY",
			Models: []config.ModelConfig{{ID: "gpt-6-luna"}, {ID: "gpt-6-terra", Aliases: []string{"opus"}},
				{ID: "mini-1", Display: "Haiku-class mini"}}},
		"plain": {Type: "openai", Model: "gpt-6-luna", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY"},
	}
	reg, err := buildProviders(&cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Services{cfg: &cfg, provReg: reg}
	ctx := context.Background()
	parent := &session.Session{ID: "p", Config: map[string]string{ConfigProvider: "gw", ConfigModel: "gpt-6-luna"}}
	child := func(prov, model string) map[string]string {
		return map[string]string{ConfigProvider: prov, ConfigModel: model}
	}
	if id, ok := s.largeEnoughModel(ctx, parent, child("gw", "some-sonnet")); id != "" || !ok {
		t.Fatalf("off: %q %v", id, ok)
	}
	cfg.Agents.SubagentNoSmallModels = true
	for _, c := range []struct {
		prov, model, parentModel, want string
		ok                             bool
	}{
		{"gw", "gpt-6-luna", "gpt-6-luna", "", true},                   // not small
		{"gw", "claude-sonnet-5-5", "gpt-6-luna", "gpt-6-terra", true}, // the provider's opus
		{"gw", "mini-1", "gpt-6-luna", "gpt-6-terra", true},            // small by its display name
		{"plain", "x-haiku", "gpt-6-luna", "gpt-6-luna", true},         // no opus: the parent's
		{"plain", "x-haiku", "y-sonnet", "", false},                    // nothing larger
	} {
		parent.Config[ConfigModel] = c.parentModel
		parent.Config[ConfigProvider] = c.prov
		id, ok := s.largeEnoughModel(ctx, parent, child(c.prov, c.model))
		if id != c.want || ok != c.ok {
			t.Errorf("%s/%s (parent %s): %q %v, want %q %v", c.prov, c.model, c.parentModel, id, ok, c.want, c.ok)
		}
	}
}

// OWN-106: Explore runs on Opus when it would inherit a Fable or Mythos
// model (Claude Code 2.1.353 and 2.1.354), and statusline-setup on the
// newest Sonnet; the other built-ins inherit.
func TestBuiltinAgentModels354(t *testing.T) {
	s := modelsSvc(t)
	m := &AgentsModule{s: s}
	for _, c := range []struct{ agent, model, parent, want string }{
		{agents.Explore, "", "claude-fable-5-2", "opus"},
		{agents.Explore, "", "claude-fable-5-1", "opus"},
		{agents.Explore, "", "claude-mythos-5-2", "opus"},
		{agents.Explore, "", "claude-opus-5-6", ""},
		{agents.Explore, "", "claude-sonnet-5-6", ""},
		{agents.Explore, "claude-fable-5-1", "claude-fable-5-2", "claude-fable-5-1"},
		{agents.Plan, "", "claude-fable-5-2", ""},
		{agents.Statusline, "sonnet", "claude-fable-5-2", "claude-sonnet-5-6"},
	} {
		sess := modelsSession(t, s, "", "", "", c.parent)
		def := m.builtinAgent(context.Background(), sess, sess.Config, agents.Definition{Name: c.agent, Model: c.model})
		if def.Model != c.want {
			t.Errorf("%s (%q) under %s: model %q, want %q", c.agent, c.model, c.parent, def.Model, c.want)
		}
	}
}
