package usage

import (
	"os"

	"github.com/sxh-io/sxh/internal/providers"
)

// perTurnEffort reports whether a session's model calls state their
// effort per turn (Claude Code's per-turn-control: the anthropic adapter
// puts output_config on the mid-conversation system message): an
// anthropic provider, a model that takes a mid-conversation system
// message, and the experimental betas not turned off. Claude Code
// 2.1.351's system/init says so as per_turn_effort_active (captured).
func (m *Module) perTurnEffort(provider, model string) bool {
	if m.cfg == nil {
		return false
	}
	pc, ok := m.cfg.Providers.Registry[provider]
	if !ok || pc.Type != "anthropic" {
		return false
	}
	if providers.EnvTruthy(os.LookupEnv, "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS") {
		return false
	}
	return providers.AcceptsMidConversationSystem(model, os.LookupEnv) && !providers.NoPerTurnControl(model)
}
