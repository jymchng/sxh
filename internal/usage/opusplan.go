package usage

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/permissions"
)

// Claude Code's `opusplan` model: the plan model while the session is
// in plan mode, the execution model otherwise (HEAD-13). sxh keeps it
// provider-neutral: the pair is the provider's models with the aliases
// "opus" and "sonnet" (models[].aliases), so any provider can offer it.
const (
	modelOpusPlan    = "opusplan"
	opusPlanPlanning = "opus"
	opusPlanWorking  = "sonnet"
)

// opusPlanModel is the alias opusplan stands for in a session now.
func (m *Module) opusPlanModel(ctx context.Context, sessionID string) string {
	if mode, _, err := m.app.PermissionMode(ctx, sessionID); err == nil && mode == permissions.ModePlan {
		return opusPlanPlanning
	}
	return opusPlanWorking
}

// validateOpusPlan accepts opusplan for a provider that names both
// models of the pair.
func (m *Module) validateOpusPlan(ctx context.Context, provider string) error {
	for _, alias := range []string{opusPlanPlanning, opusPlanWorking} {
		if _, known, _ := m.catalog.Resolve(ctx, provider, alias); !known {
			return fmt.Errorf("model %q needs a model with the alias %q in provider %q (models[].aliases)", modelOpusPlan, alias, provider)
		}
	}
	return nil
}
