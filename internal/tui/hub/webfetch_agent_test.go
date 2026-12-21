package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// D353-103 (Claude Code 2.1.353): the web-fetch agent has no agent
// panel row, its report is no `Message from @web-fetch` row, and the
// detailed view's label is `Fetch`.
func TestWebFetchAgentHasNoPanelRowOrMessage(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.ev("subagent.started", map[string]any{"child_session_id": "w1", "description": "Read probe page", "subagent_type": "web-fetch", "background": true}, nil, nil)
	f.ev("subagent.started", map[string]any{"child_session_id": "c1", "description": "Look around", "subagent_type": "Explore", "background": true}, nil, nil)
	rows := PanelRows(f.s, "")
	if len(rows) != 1 || rows[0].ChildID != "c1" {
		t.Fatalf("panel rows %+v", rows)
	}
	if out := plain(PanelView(env(term.Unicode), f.s, 80, 6, "", "main", -1)); strings.Contains(out, "web-fetch") {
		t.Fatalf("panel:\n%s", out)
	}
	f.item("m", "t1", state.ItemInbound, map[string]any{"message_id": "m1", "from_label": "web-fetch", "relation": "child", "text": "The page says 42."})
	f.item("m2", "t1", state.ItemInbound, map[string]any{"message_id": "m2", "from_label": "Explore", "relation": "child", "text": "done"})
	out := f.render(80, false)
	if strings.Contains(out, "@web-fetch") || !strings.Contains(out, "Message from @Explore (subagent)") {
		t.Fatalf("rows:\n%s", out)
	}
	if agentLabel("web-fetch") != "Fetch" {
		t.Fatalf("label %q", agentLabel("web-fetch"))
	}
}
