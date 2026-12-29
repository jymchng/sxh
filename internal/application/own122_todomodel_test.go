package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
)

// OWN-122: a model id an anthropic provider runs as the latest Opus is
// not one of the older models the task list tools are offered to by
// default (Claude Code 2.1.358, live, parity run oddcli2/model-remap:
// `--model claude-opus-4-1` lists no TaskCreate), unless
// CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP keeps the model.
func TestTaskToolsNotForARemappedModel(t *testing.T) {
	cfg := &config.Config{}
	cfg.Providers.Registry = map[string]config.ProviderConfig{"anthropic": {Type: "anthropic"}, "gw": {Type: "openai"}}
	s := &Services{cfg: cfg}
	ctx := context.Background()
	t.Setenv(providers.EnvKeepLegacyModel, "")
	for _, c := range []struct {
		provider, model string
		want            bool
	}{
		{"anthropic", "claude-opus-4-1", true},
		{"anthropic", "claude-opus-4-0", true},
		{"anthropic", "claude-opus-4-7", false},
		{"anthropic", "claude-3-5-haiku-20241022", false},
		{"gw", "claude-opus-4-1", false},
	} {
		if got := s.runsAsLatestOpus(ctx, c.provider, c.model); got != c.want {
			t.Errorf("%s %s: %v", c.provider, c.model, got)
		}
	}
	t.Setenv(providers.EnvKeepLegacyModel, "1")
	if s.runsAsLatestOpus(ctx, "anthropic", "claude-opus-4-1") {
		t.Error("the switch keeps the model, and with it the task list tools")
	}
}
