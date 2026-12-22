package usage

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/permissions"
)

// Claude Code's mode-dependent model aliases (HEAD-13; Claude Code
// 2.1.351, probes of 2026-12-18): opusplan and opusplan[1m] call the
// plan model (opus[1m]) while the session is in plan mode and the
// execution model (sonnet, sonnet[1m]) otherwise; haiku calls sonnet in
// plan mode. The calls of every request the daemon builds name the
// alias's model outside plan mode (providers.Catalog.Resolve); a call
// of the session's own model in plan mode is moved here.
//
// On an anthropic provider without its own family aliases the models
// are Claude Code's (ANTHROPIC_DEFAULT_<FAMILY>_MODEL); a provider
// whose models declare the aliases "opus" and "sonnet"
// (models[].aliases) serves opusplan with them, and a provider without
// that pair refuses the name.

// planModel is the model a call to model of the session uses: in plan
// mode, the plan model of a mode-dependent alias the session selects;
// model otherwise.
func (m *Module) planModel(ctx context.Context, sessionID, provider, model string) string {
	if m.app == nil || sessionID == "" {
		return model
	}
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil || sess == nil {
		return model
	}
	_, raw := m.app.ModelSelection(sess)
	if !claudemodel.ModeDependent(raw) {
		return model
	}
	// Only the session's own model moves, not a fallback's or a side
	// request's. The turn's model is the plan model when the turn
	// started in plan mode (application's modelSettings), the working
	// model otherwise.
	working, ok := m.catalog.ResolveAlias(ctx, provider, raw, false)
	if !ok {
		return model
	}
	plan, planOK := m.catalog.ResolveAlias(ctx, provider, raw, true)
	if planOK {
		// The settings may not allow the plan model: an older one of its
		// family, else the working model, plans.
		plan = m.app.AllowedPlanModel(sess, provider, raw, plan)
		planOK = plan != ""
	}
	if working != model && raw != model && (!planOK || plan != model) {
		return model
	}
	if mode, _, err := m.app.PermissionMode(ctx, sessionID); err != nil || mode != permissions.ModePlan {
		return working
	}
	if planOK {
		return plan
	}
	return model
}

// validateOpusPlan accepts opusplan for a provider that names both
// models of the pair.
func (m *Module) validateOpusPlan(ctx context.Context, provider, name string) error {
	for _, plan := range []bool{true, false} {
		if _, ok := m.catalog.ResolveAlias(ctx, provider, name, plan); !ok {
			alias := "sonnet"
			if plan {
				alias = "opus"
			}
			return fmt.Errorf("model %q needs a model with the alias %q in provider %q (models[].aliases)", name, alias, provider)
		}
	}
	return nil
}
