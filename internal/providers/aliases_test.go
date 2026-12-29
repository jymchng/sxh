package providers

import (
	"context"
	"strings"
	"testing"
)

// Claude Code 2.1.351's aliases resolve on an anthropic provider (owner
// decision 2026-12-18): a family the provider names itself is its own
// model, the others Claude Code's table; other providers keep their
// names.
func TestCatalogClaudeAliases(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "SXH_ANTHROPIC_DEFAULT_OPUS_MODEL", "SXH_ANTHROPIC_DEFAULT_SONNET_MODEL"} {
		t.Setenv(k, "")
	}
	c := NewCatalog("claude",
		ProviderSpec{Name: "claude", Type: "anthropic", DefaultModel: "claude-opus-5-6", ClaudeDefault: true},
		ProviderSpec{Name: "own", Type: "anthropic", DefaultModel: "big",
			Models: []ModelInfo{{ID: "big", Aliases: []string{"opus"}}, {ID: "mid", Aliases: []string{"sonnet"}}}},
		ProviderSpec{Name: "gw", Type: "openai", DefaultModel: "gpt-6-luna"},
	)
	ctx := context.Background()
	for _, tc := range []struct {
		prov, name, want string
		known            bool
	}{
		{"claude", "sonnet", "claude-sonnet-5-6", true},
		{"claude", "Best", "claude-opus-5-6", true},
		{"claude", "sonnet[1m]", "claude-sonnet-5-6", true},
		{"claude", "opusplan", "claude-sonnet-5-6", true},
		{"claude", "default", "claude-opus-5-6", true},
		{"claude", "", "claude-opus-5-6", true},
		{"own", "best", "big", true},
		{"own", "opusplan", "mid", true},
		{"own", "haiku", "claude-haiku-5-5", true},     // a family it does not name: Claude Code's
		{"own", "haiku[1m]", "claude-haiku-5-5", true}, // 1M already
		{"gw", "sonnet", "sonnet", false},
	} {
		info, known, _ := c.Resolve(ctx, tc.prov, tc.name)
		if info.ID != tc.want || known != tc.known {
			t.Errorf("Resolve(%s, %q) = %q %v, want %q %v", tc.prov, tc.name, info.ID, known, tc.want, tc.known)
		}
	}
	for _, tc := range []struct {
		prov, name string
		plan       bool
		want       string
	}{
		{"claude", "opusplan", true, "claude-opus-5-6"},
		{"claude", "haiku", true, "claude-sonnet-5-6"},
		{"own", "opusplan", true, "big"},
	} {
		if got, _ := c.ResolveAlias(ctx, tc.prov, tc.name, tc.plan); got != tc.want {
			t.Errorf("ResolveAlias(%s, %q, %v) = %q, want %q", tc.prov, tc.name, tc.plan, got, tc.want)
		}
	}
	if _, ok := c.ResolveAlias(ctx, "gw", "opusplan", true); ok {
		t.Error("an openai provider has no opusplan")
	}
	if !c.ClaudeFamilies(ctx, "claude") || c.ClaudeFamilies(ctx, "own") || c.ClaudeFamilies(ctx, "gw") {
		t.Error("ClaudeFamilies")
	}
	// An alias known on the default provider moves a reference there.
	if p, m := c.ResolveRef(ctx, "gw", "sonnet"); p != "claude" || m != "sonnet" {
		t.Errorf("ResolveRef = %s %s", p, m)
	}
	if err := c.Validate(ctx, "claude", "opus[1m]"); err != nil {
		t.Error(err)
	}

	// The pins move the aliases and the ClaudeDefault provider's
	// default (opus[1m]: x-opus with the 1M tag).
	t.Setenv("ANTHROPIC_DEFAULT_OPUS_MODEL", "x-opus")
	t.Setenv("ANTHROPIC_DEFAULT_SONNET_MODEL", "x-sonnet")
	if p, m := c.Default(); p != "claude" || m != "x-opus[1m]" {
		t.Errorf("Default = %s %s", p, m)
	}
	if info, _, _ := c.Resolve(ctx, "claude", "best"); info.ID != "x-opus" {
		t.Errorf("best = %s", info.ID)
	}
	if info, _, _ := c.Resolve(ctx, "claude", "sonnet[1m]"); info.ID != "x-sonnet[1m]" {
		t.Errorf("sonnet[1m] = %s", info.ID)
	}
	if info, _, _ := c.Resolve(ctx, "own", "opus"); info.ID != "big" {
		t.Errorf("own opus = %s", info.ID)
	}
	ms, _ := c.Models(ctx, "claude")
	if len(ms) != 1 || !strings.HasPrefix(ms[0].ID, "x-opus") || ms[0].Source != SourceDefault {
		t.Errorf("models %+v", ms)
	}
}

// OWN-122: an Opus 4 or Opus 4.1 id runs as the latest Opus on an
// anthropic provider (Claude Code 2.1.358, live, parity run
// oddcli2/model-remap: the request names claude-opus-5-6), unless the
// provider's list names the id or the switch keeps it. Another kind of
// provider keeps every name.
func TestCatalogLegacyRemap(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_DEFAULT_OPUS_MODEL", "SXH_ANTHROPIC_DEFAULT_OPUS_MODEL", EnvKeepLegacyModel} {
		t.Setenv(k, "")
	}
	c := NewCatalog("claude",
		ProviderSpec{Name: "claude", Type: "anthropic", DefaultModel: "claude-opus-5-6", ClaudeDefault: true},
		ProviderSpec{Name: "listed", Type: "anthropic", DefaultModel: "claude-opus-5-6", Models: []ModelInfo{{ID: "claude-opus-4-1"}}},
		ProviderSpec{Name: "gw", Type: "openai", DefaultModel: "gpt-6-luna"},
	)
	ctx := context.Background()
	for _, tc := range []struct {
		prov, name, want string
		known            bool
	}{
		{"claude", "claude-opus-4-1", "claude-opus-5-6", true},
		{"claude", "claude-opus-4-1-20250805", "claude-opus-5-6", true},
		{"claude", "claude-opus-4-0", "claude-opus-5-6", true},
		{"claude", "claude-opus-4-20250514", "claude-opus-5-6", true},
		{"claude", "claude-opus-4", "claude-opus-4", false},
		{"claude", "claude-opus-4-5", "claude-opus-4-5", false},
		{"listed", "claude-opus-4-1", "claude-opus-4-1", true},
		{"gw", "claude-opus-4-1", "claude-opus-4-1", false},
		// A Claude id in another case (oddcli/model-odd9).
		{"claude", "CLAUDE-OPUS-5-6", "claude-opus-5-6", true},
		{"claude", "Claude-Haiku-4-5", "claude-haiku-4-5", false},
		{"claude", "My-Proxy", "My-Proxy", false},
		{"gw", "CLAUDE-OPUS-5-6", "CLAUDE-OPUS-5-6", false},
	} {
		info, known, _ := c.Resolve(ctx, tc.prov, tc.name)
		if info.ID != tc.want || known != tc.known {
			t.Errorf("Resolve(%s, %q) = %q %v, want %q %v", tc.prov, tc.name, info.ID, known, tc.want, tc.known)
		}
	}
	t.Setenv(EnvKeepLegacyModel, "1")
	if info, known, _ := c.Resolve(ctx, "claude", "claude-opus-4-1"); info.ID != "claude-opus-4-1" || known {
		t.Errorf("with the switch: %q %v", info.ID, known)
	}
}

// OWN-122: claude-opus-4 and claude-sonnet-4, bare or dated, are the 4.0
// models: a thinking budget, no adaptive thinking (Claude Code 2.1.358,
// live, parity run oddcli2/model-opus4).
func TestGuessCapabilitiesOfBareAndDatedFour(t *testing.T) {
	for id, want := range map[string]string{
		"claude-opus-4": ThinkingBudget, "claude-opus-4-20250514": ThinkingBudget, "claude-sonnet-4": ThinkingBudget,
		"claude-sonnet-4-20250514": ThinkingBudget, "claude-opus-4-0": ThinkingBudget, "claude-opus-4-1-20250805": ThinkingBudget,
		"claude-opus-4-6": ThinkingAdaptive, "claude-sonnet-4-6": ThinkingAdaptive, "claude-opus-5-6-20261001": ThinkingAdaptive,
		"claude-3-5-haiku-20241022": ThinkingNone,
	} {
		if _, _, mode := GuessCapabilities("anthropic", id); mode != want {
			t.Errorf("%s: %s, want %s", id, mode, want)
		}
	}
}
