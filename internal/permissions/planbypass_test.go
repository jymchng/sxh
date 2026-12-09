package permissions

import "testing"

// Plan mode runs without prompts when bypassPermissions is available in
// the session and the model did not enter plan mode itself (Claude Code
// 2.1.337 `oR` and `qDt`).
func TestPlanWithoutPrompts(t *testing.T) {
	cfg := map[string]string{}
	changed := map[string]any{}
	ModeSideEffects(cfg, ModePlan, "user", changed)
	if PlanWithoutPrompts(cfg) || len(changed) != 0 {
		t.Fatalf("plan in a session without bypass: %v %v", cfg, changed)
	}
	// Entering bypass makes it available from then on.
	ModeSideEffects(cfg, ModeBypass, "user", changed)
	if cfg[ConfigBypassStarted] != "true" || changed[ConfigBypassStarted] != "true" {
		t.Fatalf("bypass not recorded: %v %v", cfg, changed)
	}
	ModeSideEffects(cfg, ModePlan, "user", map[string]any{})
	if !PlanWithoutPrompts(cfg) {
		t.Fatalf("plan entered by the user after bypass asks: %v", cfg)
	}
	// The model entering plan mode keeps the prompts.
	changed = map[string]any{}
	ModeSideEffects(cfg, ModePlan, "model", changed)
	if PlanWithoutPrompts(cfg) || changed[ConfigPlanEnteredBy] != "model" {
		t.Fatalf("plan entered by the model runs without prompts: %v %v", cfg, changed)
	}
	// Any other change of the mode forgets who entered plan mode.
	changed = map[string]any{}
	ModeSideEffects(cfg, ModeDefault, "user", changed)
	if _, ok := cfg[ConfigPlanEnteredBy]; ok || changed[ConfigPlanEnteredBy] != "" {
		t.Fatalf("plan_entered_by kept: %v %v", cfg, changed)
	}
	ModeSideEffects(cfg, ModePlan, "user", map[string]any{})
	if !PlanWithoutPrompts(cfg) {
		t.Fatalf("plan entered by the user asks: %v", cfg)
	}
}
