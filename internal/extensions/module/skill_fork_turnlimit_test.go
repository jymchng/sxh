package extmodule

import (
	"testing"

	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// D346-19: a forked skill whose agent stopped at its maxTurns reports
// Claude Code's turn-limit note: the Agent result it wraps starts with
// the note (application foregroundResult) and carries turn_limit, and
// the skill's result keeps both (live 2.1.346,
// captures/cc-2.1.346/skill-fork/max-turns.stream.json).
func TestForkedSkillKeepsTheTurnLimitNote(t *testing.T) {
	note := agent.TurnLimitNote(1, false)
	in := tools.Result{
		Output: handback.Result{Notes: []string{note + "\n"}, Tools: []string{"Bash"}, Trailer: handback.Trailer("ses_x", "", "", handback.Usage{}, true)}.Text(),
		Data:   map[string]any{"turn_limit": map[string]any{"turns": uint64(1), "note": note}},
	}
	got := forkedSkillResult("fm", "", in)
	if want := "<tools-used-before-summary>Bash</tools-used-before-summary>\nSkill \"fm\" completed (forked execution).\n\nResult:\n" + note; got.Output != want {
		t.Fatalf("output = %q, want %q", got.Output, want)
	}
	if want := "NOTE: this agent stopped at its 1-turn limit before finishing. It was still calling tools and had produced no report. Send the agent a message (SendMessage) to let it continue from where it stopped."; note != want {
		t.Fatalf("note = %q", note)
	}
	if _, ok := got.Data["turn_limit"]; !ok {
		t.Fatalf("turn_limit lost: %v", got.Data)
	}
}
