package usage

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Claude Code 2.1.351 (probed 2026-12-17 with the parity stub):
// modelUsage maxOutputTokens is the default output limit of its table
// (claude-opus-4-6 64000, claude-sonnet-4-6 32000) and 32000 for a
// model it does not know, whatever CLAUDE_CODE_MAX_OUTPUT_TOKENS says.
func TestFillDefaultMaxTokens(t *testing.T) {
	m := &Module{}
	rows := []dto.ModelUsage{{Provider: "anthropic", Model: "claude-opus-4-6"}, {Provider: "anthropic", Model: "claude-sonnet-4-6"},
		{Provider: "anthropic", Model: "claude-opus-5-5"}, {Provider: "x", Model: "foo-model"}}
	m.fillDefaultMaxTokens(context.Background(), rows)
	for i, want := range []int{64000, 32000, 128000, 32000} {
		if rows[i].DefaultMaxTokens != want {
			t.Errorf("%s: %d, want %d", rows[i].Model, rows[i].DefaultMaxTokens, want)
		}
	}
}
