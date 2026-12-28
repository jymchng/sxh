package extmodule

import (
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/hooks"
)

// OWN-122: the stderr lines of SessionEnd hooks that failed when a -p
// run ends (Claude Code 2.1.358, live, parity run oddhooks/end-exit2).
func TestSessionEndErrors(t *testing.T) {
	res := hooks.Result{Outcomes: []hooks.Outcome{
		{Hook: hooks.Hook{Command: "echo end says >&2; exit 2"}, ExitCode: 2, Blocked: true, Stderr: "end says\n", Message: "end says"},
		{Hook: hooks.Hook{Command: "true"}},
		{Hook: hooks.Hook{Command: "nosuch"}, ExitCode: -1, Failed: true, Message: "could not start"},
	}}
	want := []string{"SessionEnd hook [echo end says >&2; exit 2] failed: end says\n", "SessionEnd hook [nosuch] failed: could not start"}
	if got := sessionEndErrors(res); !reflect.DeepEqual(got, want) {
		t.Errorf("lines: %q", got)
	}
}
