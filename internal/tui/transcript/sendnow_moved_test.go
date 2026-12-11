package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// COMP-41 (Claude Code 2.1.341, captures cc-2.1.341/sendnow-commands
// a4-custom-shell): a shell moved to the background so that a command or
// prompt sent now reaches the model stays in its group (`Ran 1 shell
// command`), and the turn that took the queued input ends with
// `· 1 shell still running`: the queued turn folded into it is no later
// turn.
func TestSendNowMovedShellGroupsAndStillRuns(t *testing.T) {
	for _, via := range []string{"send_now", ""} {
		t.Run("via="+via, func(t *testing.T) { movedShellGroups(t, via) })
	}
}

func movedShellGroups(t *testing.T, via string) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "SLEEPTOOL please")
	f.assistant("T1", "Running sleep.")
	f.call("T1", "c1", "Bash", map[string]any{"command": "python3 -c 'import time; time.sleep(60)'; echo slept"})
	f.toolStarted("T1", "c1", "Bash")
	f.tick(2 * time.Second)
	f.durable("turn.queued", map[string]any{"turn_id": "Q1", "input": "/hello world", "position": 1})
	f.durable("process.started", map[string]any{"process_id": "p1", "call_id": "c1", "command": "sleep", "promoted": true, "via": via})
	// Drawn before the result arrives, as the live view does.
	_ = screenText(m, f.s, 100, 20, opts())
	f.resultWith("T1", "c1", "Command was moved to the background (ID: p1) so that a message that arrived while it was running can reach you; it was not interrupted.", false,
		map[string]any{"output_file": "/tmp/p1.log"}) // as stored: no data block
	f.toolEnded("T1", "c1", "Bash", false)
	f.finish("Q1", state.TurnCancelled, "")
	f.user("T1", "/hello world")
	f.assistant("T1", "Sleep turn finished.")
	f.tick(time.Second)
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 100, 20, opts())
	if !strings.Contains(scr, "Ran 1 shell command") || strings.Contains(scr, "Moved to the background") {
		t.Fatalf("the moved shell is not in its group:\n%s", scr)
	}
	if !strings.Contains(scr, " · 1 shell still running") {
		t.Fatalf("no still-running suffix on the summary row:\n%s", scr)
	}
}
