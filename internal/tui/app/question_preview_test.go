package app

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

func previewQuestionRequested(f *fixture, id string) {
	payload := map[string]any{"questions": []map[string]any{{
		"question": "Which layout should the dashboard use?", "header": "Layout",
		"options": []map[string]any{
			{"label": "Grid", "description": "Cards in rows", "preview": "+--------+--------+\n| Sales  | Users  |\n+--------+--------+\n| Errors | Uptime |\n+--------+--------+"},
			{"label": "List", "description": "One card per row", "preview": "- Sales\n- Users\n- Errors\n- Uptime"},
		},
	}}}
	f.emit(f.ev("interaction.requested", map[string]any{"interaction_id": id, "session_id": "ses-1", "turn_id": "turn-1",
		"call_id": "cq", "kind": "question", "state": "PENDING", "payload": payload, "required_role": "controller"}))
}

func previewFixture(t *testing.T) *fixture {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	return f
}

// TOOL-62: the question pane with option previews, side by side on wide
// terminals and stacked on narrow ones.
func TestGoldenQuestionPreview(t *testing.T) {
	goldens(t, "question-preview", previewFixture, func(f *fixture) {
		runningTurn(f)
		previewQuestionRequested(f, "int-p")
	})
}

// TOOL-61, TOOL-62: notes typed after "n" and the chosen preview go to
// interaction.answer as Claude Code's annotations.
func TestQuestionPreviewAnswer(t *testing.T) {
	f := previewFixture(t)
	runningTurn(f)
	previewQuestionRequested(f, "int-p")
	f.mustContain("❯ 1. Grid", "| Sales  | Users  |", "press n to add notes")
	f.key("down")
	f.mustContain("- Sales")
	f.key("n")
	f.typeText("mobile first")
	f.key("enter") // leaves the notes field
	f.key("enter") // chooses List
	p := rpcParams(t, f, "interaction.answer", 0)
	b, _ := json.Marshal(p["answer"])
	want := `{"annotations":{"Which layout should the dashboard use?":{"notes":"mobile first","preview":"- Sales\n- Users\n- Errors\n- Uptime"}},"answers":{"Which layout should the dashboard use?":"List"}}`
	if string(b) != want {
		t.Fatalf("answer = %s\nwant     %s", b, want)
	}
}
