package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Hook progress in the activity line (EXT-01): hook.progress shows
// "<status>… n/m" inside the spinner parentheses while hooks run and
// disappears when the group is done.
func TestHookProgressInActivityLine(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.turnStarted("turn-1", "read the file")
	if s := f.screen(); strings.Contains(s, "hooks") {
		t.Fatalf("no hook is running yet:\n%s", s)
	}
	progress := func(state string, index int, status string) {
		f.emit(f.eph("hook.progress", map[string]any{
			"event": "PreToolUse", "state": state, "index": index, "total": 2, "status": status,
			"turn_id": "turn-1", "tool": "read_file",
		}))
	}
	progress("running", 1, "Checking policy")
	f.mustContain("Checking policy… 1/2)")
	progress("running", 2, "running PreToolUse hooks")
	f.mustContain("running PreToolUse hooks… 2/2)")
	if s := f.screen(); strings.Contains(s, "Checking policy") {
		t.Fatalf("the previous hook's status is still shown:\n%s", s)
	}
	progress("done", 2, "")
	if s := f.screen(); strings.Contains(s, "hooks…") || strings.Contains(s, "2/2") {
		t.Fatalf("the hook status must go when the hooks are done:\n%s", s)
	}

	// Progress of another turn's hooks is not shown on this turn.
	f.emit(f.eph("hook.progress", map[string]any{
		"event": "Stop", "state": "running", "index": 1, "total": 1, "status": "running Stop hooks", "turn_id": "turn-0",
	}))
	if s := f.screen(); strings.Contains(s, "running Stop hooks") {
		t.Fatalf("a hook of another turn is shown:\n%s", s)
	}
}
