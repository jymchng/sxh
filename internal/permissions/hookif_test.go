package permissions

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-122: a hook's "if" rule covers a command of several parts when
// one part matches (Claude Code 2.1.358, live, parity run
// oddhooks/if-rule).
func TestHookIfMatchesOnePartOfACommand(t *testing.T) {
	def := tools.Definition{Name: "Bash", ResourceKey: "command", Effects: []tools.Effect{tools.EffectShell}}
	for cmd, want := range map[string]bool{
		"echo two":                true,
		"echo two; exit 3":        true,
		"true && echo two things": true,
		"echo one":                false,
		"echo one; exit 3":        false,
	} {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		if got := HookIfMatches("Bash(echo two*)", def, "Bash", in, t.TempDir()); got != want {
			t.Errorf("if Bash(echo two*) on %q: %v, want %v", cmd, got, want)
		}
	}
	in, _ := json.Marshal(map[string]string{"command": "echo two"})
	if HookIfMatches("Read", def, "Bash", in, t.TempDir()) {
		t.Error("a rule of another tool matched")
	}
}

// OWN-122: a PreToolUse hook's "ask" that nobody can answer (print
// mode) refuses with the hook's reason alone, as Claude Code 2.1.358
// (live, parity run oddhooks/pre-ask: content "sure?").
func TestPrintModeHookAskRefusalIsTheHooksReason(t *testing.T) {
	svc, newReq := settingsService(t, SettingsView{DenyInsteadOfPrompting: true, Rules: mustParse(t, "Bash", Allow)})
	req := newReq(map[string]string{configEntrypoint: entrypointPrint})
	req.Resource = "echo one"
	ctx := tools.WithHookDecision(context.Background(), &tools.HookDecision{Decision: "ask", Reason: "sure?", Hook: "PreToolUse:Bash", Source: "settings"})
	ok, reason, err := svc.Check(ctx, req)
	if err != nil || ok || reason != tools.Bare("sure?") {
		t.Fatalf("refusal: %v %q %v", ok, reason, err)
	}
}
