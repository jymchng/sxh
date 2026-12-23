package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/anthropic"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// D354-135: the model of a background session's status summary and name,
// as measured with Claude Code 2.1.354 (captures/cc-2.1.354/job-names).
func TestJobHelperModel(t *testing.T) {
	const own = "claude-opus-5-6"
	gateway, direct := "http://127.0.0.1:1", ""
	for _, c := range []struct {
		name, base, small, extra, want string
		tokens                         int
	}{
		{"a gateway", gateway, "", "", own, 3072},
		{"a gateway and a small model", gateway, "claude-haiku-5-5", `{"inference_geo":"us"}`, "claude-haiku-5-5", 3072},
		{"haiku 4.5", gateway, "claude-haiku-4-5", "", "claude-haiku-4-5", 1024},
		{"haiku 4.5 and a place", gateway, "claude-haiku-4-5", `{"inference_geo":"us","foo":1}`, own, 3072},
		{"sonnet 4.5 and a place", gateway, "claude-sonnet-4-5", `{"inference_geo":"us"}`, own, 3072},
		{"no place", gateway, "claude-haiku-4-5-20251001", `{"inference_geo":null}`, "claude-haiku-4-5-20251001", 1024},
		{"an empty place", gateway, "claude-haiku-4-5-20251001", `{"inference_geo":""}`, "claude-haiku-4-5-20251001", 1024},
		{"the Anthropic API", direct, "", `{"inference_geo":"us"}`, firstPartyHaiku, 3072},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &Services{cfg: &config.Config{}}
			s.cfg.Providers.Registry = map[string]config.ProviderConfig{"p": {Type: "anthropic", BaseURL: c.base, APIKeyEnv: "PARITY_TEST_KEY"}}
			t.Setenv("ANTHROPIC_BASE_URL", "")
			t.Setenv("SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL", c.small)
			t.Setenv("CLAUDE_CODE_EXTRA_BODY", c.extra)
			got := s.jobHelperModel(context.Background(), nil, agent.ModelSettings{Provider: &anthropic.Adapter{}, ProviderName: "p", Model: own})
			if got != c.want || jobHelperTokens(got, 1024) != c.tokens {
				t.Fatalf("%s, %d tokens; want %s, %d", got, jobHelperTokens(got, 1024), c.want, c.tokens)
			}
		})
	}
}

// The title and name requests take the session's model behind a base URL,
// where the small model may not be served, unless one is named (Claude
// Code 2.1.354, live 2026-12-23).
func TestTitleModelBehindABaseURL(t *testing.T) {
	const own = "claude-opus-5-6"
	t.Setenv("ANTHROPIC_BASE_URL", "")
	t.Setenv("SXH_ANTHROPIC_SMALL_FAST_MODEL", "")
	for _, c := range []struct{ base, small, key, want string }{
		{"http://127.0.0.1:1", "", "", own}, {"http://127.0.0.1:1", "claude-haiku-4-5", "", "claude-haiku-4-5"}, {"", "", "", firstPartyHaiku},
		// A key of Anthropic's: what is behind the base URL passes on to
		// Anthropic (live, zhm).
		{"http://127.0.0.1:1", "", "sk-ant-api03-x", firstPartyHaiku}, {"http://127.0.0.1:1", "", "sk-ant-x", own},
	} {
		t.Setenv("PARITY_TEST_KEY", c.key)
		s := &Services{cfg: &config.Config{}}
		s.cfg.Providers.Registry = map[string]config.ProviderConfig{"p": {Type: "anthropic", BaseURL: c.base, APIKeyEnv: "PARITY_TEST_KEY"}}
		t.Setenv("SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL", c.small)
		if got := s.titleModel(context.Background(), nil, agent.ModelSettings{Provider: &anthropic.Adapter{}, ProviderName: "p", Model: own}); got != c.want {
			t.Errorf("base %q small %q: %s, want %s", c.base, c.small, got, c.want)
		}
	}
}
