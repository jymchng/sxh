package app

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/btw"
)

// btwLongAnswer is a 31-line answer: taller than the box at 80x24 and at
// 120x40.
func btwLongAnswer() string {
	var b strings.Builder
	b.WriteString("Add is defined in calc.go. Here is what each part does:\n\n")
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "- step %d of the explanation\n", i)
	}
	return b.String()
}

// btwScriptFixture answers each question with answers[question], or the
// long answer.
func btwScriptFixture(answers map[string]string) func(t *testing.T) *fixture {
	return func(t *testing.T) *fixture {
		return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
			l.Handle("session.side_query", func(p any) (any, error) {
				var q struct {
					QueryID  string `json:"query_id"`
					Question string `json:"question"`
				}
				_ = daemonlink.Params(daemonlink.FakeCall{Args: []any{p}}, &q)
				a, ok := answers[q.Question]
				if !ok {
					a = btwLongAnswer()
				}
				return map[string]any{"query_id": q.QueryID, "answer": a, "model": "sxh-fake-1"}, nil
			})
			l.Respond("session.side_query.cancel", map[string]any{"cancelled": true})
		}, "side_query", "session_fork", "agent_fork_directive")
	}
}

func btwPanel(t *testing.T, f *fixture) *btw.Panel {
	t.Helper()
	p, _ := f.m.dlg.Get(btw.ID).(*btw.Panel)
	if p == nil {
		t.Fatal("no /btw panel")
	}
	return p
}

func TestGoldenBtwLongAnswer(t *testing.T) {
	goldens(t, "btw-long", btwScriptFixture(nil), func(f *fixture) { f.command("/btw explain Add") })
}

func TestGoldenBtwLongAnswerScrolled(t *testing.T) {
	goldens(t, "btw-long-scrolled", btwScriptFixture(nil), func(f *fixture) {
		f.command("/btw explain Add")
		f.key("down")
		f.key("down")
	})
}

func TestGoldenBtwHistory(t *testing.T) {
	goldens(t, "btw-history", btwScriptFixture(map[string]string{"first?": "First answer.", "second?": "Second answer."}), func(f *fixture) {
		f.command("/btw first?")
		f.key("esc")
		f.command("/btw second?")
		f.key("esc")
		f.command("/btw explain Add")
		f.key("[")
	})
}

func TestBtwLongAnswerScrolls(t *testing.T) {
	f := btwScriptFixture(nil)(t)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	f.command("/btw explain Add")
	f.mustContain("Add is defined in calc.go", "↑/↓ to scroll · c to copy · f to fork · esc to close")
	if s := f.screen(); strings.Contains(s, "step 30") || strings.Contains(s, " lines") {
		t.Fatalf("first page:\n%s", s)
	}
	f.key("end")
	f.mustContain("step 30")
	if strings.Contains(f.screen(), "Add is defined") {
		t.Fatalf("End did not scroll:\n%s", f.screen())
	}
	f.key("home")
	f.mustContain("Add is defined")
	f.key("pgdown")
	p := btwPanel(t, f)
	if p.Scroll() == 0 {
		t.Fatal("PgDn did not scroll")
	}
	f.key("pgup")
	f.key("ctrl+n")
	if p.Scroll() != 3 {
		t.Fatalf("ctrl+n: %d", p.Scroll())
	}
	f.key("ctrl+p")
	if p.Scroll() != 0 {
		t.Fatalf("ctrl+p: %d", p.Scroll())
	}
	// The wheel over the pane scrolls the answer, not the transcript.
	f.screen()
	l := f.m.ti.lay
	f.send(tea.MouseWheelMsg{X: 5, Y: l.paneTop + 3, Button: tea.MouseWheelDown})
	if p.Scroll() != 3 {
		t.Fatalf("wheel over the panel: %d (layout %+v)", p.Scroll(), l)
	}
	f.send(tea.MouseWheelMsg{X: 5, Y: l.paneTop + 3, Button: tea.MouseWheelUp})
	if p.Scroll() != 0 {
		t.Fatalf("wheel up: %d", p.Scroll())
	}
	// Space, Enter and Ctrl+C close the panel too.
	f.key("space")
	if f.m.dlg.Get(btw.ID) != nil {
		t.Fatal("space did not close")
	}
	f.command("/btw explain Add")
	f.key("enter")
	if f.m.dlg.Get(btw.ID) != nil || f.m.s.ActiveTurn() != nil {
		t.Fatal("enter did not just close")
	}
	f.command("/btw explain Add")
	f.key("ctrl+c")
	if f.m.dlg.Get(btw.ID) != nil || strings.Contains(f.toastText(), "exit") {
		t.Fatalf("ctrl+c did not close the panel (toast %q)", f.toastText())
	}
}

func TestBtwHistoryBrowseClearAndReopen(t *testing.T) {
	got := fakeNativeCopy(t, nil)
	f := btwScriptFixture(map[string]string{"first?": "First answer.", "second?": "Second answer.", "third?": "Third answer."})(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	f.command("/btw first?")
	f.key("esc")
	f.command("/btw second?")
	f.key("esc")
	f.command("/btw third?")
	f.mustContain("/btw first?", "/btw second?", "/btw third?", "Third answer.",
		"tab to browse · c to copy · f to fork · x to clear history · esc to close")
	f.key("[")
	f.mustContain("Second answer.")
	if strings.Contains(f.screen(), "f to fork") {
		t.Fatal("fork offered while browsing")
	}
	f.key("c")
	if len(*got) != 1 || (*got)[0] != "Second answer." {
		t.Fatalf("copied %q", *got)
	}
	f.mustContain("Copied to clipboard")
	f.key("shift+left")
	f.mustContain("First answer.")
	f.key("tab") // wraps to the current one
	f.mustContain("Third answer.", "f to fork")
	f.key("shift+tab")
	f.mustContain("First answer.")
	f.key("shift+right")
	f.key("]")
	f.mustContain("Third answer.")
	f.key("x")
	if s := f.screen(); strings.Contains(s, "/btw first?") || strings.Contains(s, "x to clear") {
		t.Fatalf("x did not clear:\n%s", s)
	}
	if h := f.m.btwHistory(); len(h) != 1 || h[0].Question != "third?" {
		t.Fatalf("history %+v", h)
	}
	f.key("esc")
	// /btw alone reopens the last exchange.
	f.command("/btw")
	f.mustContain("/btw third?", "Third answer.")
	if n := len(f.link.CallsTo("session.side_query")); n != 3 {
		t.Fatalf("side queries %d", n)
	}
}

func TestBtwForkShowsForking(t *testing.T) {
	f := btwScriptFixture(map[string]string{"q?": "A."})(t)
	conversation(f, 1)
	f.command("/btw q?")
	p := btwPanel(t, f)
	// Take the fork intent by hand so agent.fork has not run yet.
	_, cmd := p.HandleAction(f.m.env(), btw.ActFork, "f")
	if !p.Forking() {
		t.Fatal("not forking")
	}
	f.mustContain("Forking…")
	f.link.Respond("agent.fork", map[string]any{"child_session_id": "ses-2", "name": "q?"})
	f.run(cmd, 0)
	if f.m.dlg.Get(btw.ID) != nil || len(f.link.CallsTo("agent.fork")) != 1 {
		t.Fatalf("panel %v, forks %d", f.m.dlg.Get(btw.ID), len(f.link.CallsTo("agent.fork")))
	}
}

// CMD-130 (Claude Code 2.1.353, live: captures
// cc-2.1.353/btw/cc-120-long-top.ansi, cc-120-model-pane-rule.ansi): when
// the conversation is longer than the screen, a pane's `▔` rule sits
// right under its last row, with no blank row between them.
func TestPaneRuleFollowsLastRow(t *testing.T) {
	f := btwScriptFixture(nil)(t)
	conversation(f, 12)
	f.command("/btw explain Add")
	rows := strings.Split(f.screen(), "\n")
	rule := -1
	for i, r := range rows {
		if strings.HasPrefix(r, "▔▔▔▔") {
			rule = i
			break
		}
	}
	if rule < 2 || strings.TrimSpace(rows[rule-1]) == "" || strings.Contains(f.screen(), "answer 1 first") {
		t.Fatalf("rule at row %d, the row above it %q (the conversation must be longer than the screen):\n%s", rule, rows[max(rule-1, 0)], f.screen())
	}
}
