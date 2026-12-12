package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// OWN-014 P9 (TUI half): the daemon's hook.rewake_held shows Claude
// Code's wake-limit notification in the warning colour, for 8 seconds.
func TestHookRewakeHeldNotification(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.emit(f.ev("hook.rewake_held", map[string]any{
		"hook_event": "Stop", "command": "check.sh", "limit": 8,
		"message": "A background hook woke Claude 8 consecutive times—holding its output for the next turn.",
	}))
	want := "A background hook woke sxh 8 consecutive times—holding its output for the next turn. " +
		"For Stop/SubagentStop hooks, check stop_hook_active in the input and return success while it's true. " +
		"Set CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."
	if got := f.toastText(); got != want {
		t.Fatalf("notification = %q", got)
	}
	flat := strings.Join(strings.Fields(f.screen()), " ")
	if !strings.Contains(flat, "A background hook woke sxh 8 consecutive times") {
		t.Fatalf("the notification is not on screen:\n%s", f.screen())
	}
	lines, _ := f.m.Render(f.m.w, f.m.h)
	warn := f.m.th.Render(theme.Warning, "A background")
	if !strings.Contains(strings.Join(lines, "\n"), warn[:strings.Index(warn, "A background")+len("A background")]) {
		t.Fatalf("the notification is not in the warning colour:\n%q", lines)
	}
	f.advance(9 * time.Second)
	if got := f.toastText(); got != "" {
		t.Fatalf("the notification stays: %q", got)
	}
}
