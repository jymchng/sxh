package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// KEY-02, PERM-08 (L2): in the real program, shift+tab asks sxh-daemon and the
// footer indicator changes in the frame after session.config_changed.
func TestL2ShiftTabModeFooter(t *testing.T) {
	x := startL2(t, 100, 30, func(l *daemonlink.FakeLink) {
		l.Caps = daemonlink.CapabilitiesFrom("0.1.0", nil, []string{"session_configure", "permission_modes"})
	})
	x.key(tea.KeyTab, tea.ModShift)
	calls := x.waitCall("session.configure", 1)
	if calls[0].Args[1].(map[string]any)["permission_mode"] != ModeAcceptEdits {
		t.Fatalf("configure %+v", calls[0].Args)
	}
	if strings.Contains(x.stable(), "accept edits on") {
		t.Fatal("footer changed before the daemon confirmed")
	}
	x.link.Emit(x.link.Event("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": ModeAcceptEdits}}))
	x.waitFor("⏵⏵ accept edits on (shift+tab to cycle)")
	x.key(tea.KeyTab, tea.ModShift)
	calls = x.waitCall("session.configure", 2)
	if calls[1].Args[1].(map[string]any)["permission_mode"] != ModePlan {
		t.Fatalf("second configure %+v", calls[1].Args)
	}
	x.link.Emit(x.link.Event("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": ModePlan}}))
	x.waitFor("⏸ plan mode on (shift+tab to cycle)")
}

// PLAN-06 (L2): a question pane opens from interaction.requested and the
// digit answers it.
func TestL2QuestionAnswer(t *testing.T) {
	x := startL2(t, 100, 30, func(l *daemonlink.FakeLink) {
		l.Caps = daemonlink.CapabilitiesFrom("0.1.0", nil, []string{"questions"})
		l.CallFn = func(method string, params, result any) error { return nil }
	})
	payload := map[string]any{"questions": []map[string]any{{"question": "Which database?", "header": "Database",
		"options": []map[string]any{{"label": "SQLite", "description": "Embedded"}, {"label": "Postgres", "description": "Server"}}}}}
	x.link.Emit(x.link.Event("interaction.requested", map[string]any{"interaction_id": "int-1", "session_id": "ses-1",
		"kind": "question", "state": "PENDING", "payload": payload, "required_role": "controller"}))
	x.waitFor("Ask · Database")
	x.key('2', 0)
	calls := x.waitCall("interaction.answer", 1)
	p := calls[0].Args[0].(map[string]any)
	ans := p["answer"].(map[string]any)["answers"].(map[string]any)
	if p["interaction_id"] != "int-1" || ans["Which database?"] != "Postgres" {
		t.Fatalf("answer %+v", p)
	}
	x.link.Emit(x.link.Event("interaction.answered", map[string]any{"interaction_id": "int-1", "kind": "question", "state": "ANSWERED", "answered_by": x.link.ClientID()}))
	x.waitGone("Ask · Database")
}
