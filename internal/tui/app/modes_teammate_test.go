package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// AGENT-16 (Claude Code 2.1.337, bundle function via): Shift+Tab in a
// teammate's view skips the steps that would not hold under its lead's
// mode. The lead's mode is the teammate session's teammate_lead_mode.
func TestModeCycleInTeammateViewSkipsStepsThatDoNotHold(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.m.o.BypassInCycle = true
	set := func(kv map[string]any) {
		f.emit(f.ev("session.config_changed", map[string]any{"changed": kv, "by": "team-lead"}))
	}
	// Outside a teammate's view the key is not read.
	set(map[string]any{"teammate_lead_mode": "acceptEdits", "permission_mode": "plan"})
	f.key("shift+tab")
	if got := configured(f); strings.Join(got, ",") != "bypassPermissions" {
		t.Fatalf("a session that is no teammate: %v", got)
	}
	// A teammate under a lead in acceptEdits: bypass would not hold, so
	// plan steps to default; default steps to the lead's mode.
	set(map[string]any{"teammate": "session-12345678/mate", "permission_mode": "bypassPermissions"})
	set(map[string]any{"permission_mode": "plan"})
	f.key("shift+tab")
	if got := configured(f); strings.Join(got, ",") != "bypassPermissions,default" {
		t.Fatalf("plan under a lead in acceptEdits: %v", got)
	}
	set(map[string]any{"permission_mode": "default"})
	f.key("shift+tab")
	set(map[string]any{"permission_mode": "acceptEdits"})
	f.key("shift+tab")
	if got := configured(f); strings.Join(got, ",") != "bypassPermissions,default,acceptEdits,plan" {
		t.Fatalf("the cycle under a lead in acceptEdits: %v", got)
	}
	// A lead that is not followed: the plain cycle.
	set(map[string]any{"teammate_lead_mode": "default", "permission_mode": "plan"})
	f.key("shift+tab")
	if got := configured(f); got[len(got)-1] != "bypassPermissions" {
		t.Fatalf("plan under a lead in default: %v", got)
	}
}
