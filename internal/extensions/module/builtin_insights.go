package extmodule

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// /insights (Claude Code 2.1.337): placeholder until the report
// pipeline lands (internal/insights).
func (m *Module) insightsPrompt(ctx context.Context, sess *session.Session, arguments string) (BuiltinPrompt, error) {
	return BuiltinPrompt{}, notFound("built-in prompt command %q", "insights")
}
