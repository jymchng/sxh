package dialogs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

var now = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func session(t *testing.T, tool string, args map[string]any, scopes []string) *state.Session {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": tool, "arguments": args})
	s := state.New()
	s.Load(state.Snapshot{
		Session: state.SessionInfo{ID: "ses-1"},
		Items:   []state.Item{{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: raw, Seq: 1}},
		Turns:   []state.Turn{{ID: "turn-1", Status: state.TurnWaitingForApproval}},
		Approvals: []state.Approval{{ID: "ap-1", TurnID: "turn-1", Tool: tool, State: state.ApprovalPending,
			ExpiresAt: now.Add(10 * time.Minute), Scopes: scopes}},
	})
	s.SetConn(state.Conn{State: state.ConnConnected})
	return s
}

func env(s *state.Session, gates ...string) Env {
	return Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(), Now: now, Session: s,
		Gate: func(g string) bool {
			for _, x := range gates {
				if x == g {
					return true
				}
			}
			return false
		}}
}

func plain(lines []string) string {
	for i, l := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(l), " ")
	}
	return strings.Join(lines, "\n")
}

func checkWidth(t *testing.T, lines []string, w int) {
	t.Helper()
	for i, l := range lines {
		if ansi.StringWidth(l) > w {
			t.Fatalf("line %d is %d cells (> %d): %q", i, ansi.StringWidth(l), w, ansi.Strip(l))
		}
	}
}

// act resolves a key through the dialog the way the app does.
func act(t *testing.T, e Env, d Dialog, k tea.KeyPressMsg) tea.Msg {
	t.Helper()
	res := e.Keys.Resolve(d.Contexts(), k, now)
	var cmd tea.Cmd
	ok := false
	if res.Action != "" {
		ok, cmd = d.HandleAction(e, res.Action, res.Key)
	}
	if !ok {
		_, cmd = d.HandleKey(e, k)
	}
	if cmd == nil {
		return nil
	}
	return cmd()
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func TestPermissionBashPane(t *testing.T) {
	s := session(t, "Bash", map[string]any{"command": "make test"}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{ClientID: "me", CanApprove: true, Role: "approver"})
	got := plain(p.View(e, 60, 40))
	want := strings.Join([]string{
		strings.Repeat("─", 60),
		" Bash command",
		" Run shell command", // the call has no description (2.1.358, live)
		"",
		strings.Repeat("╌", 60),
		" make test",
		strings.Repeat("╌", 60),
		"",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. No",
		"",
		" tab to amend · esc to cancel",
	}, "\n")
	if got != want {
		t.Fatalf("pane:\n%s\n--- want\n%s", got, want)
	}
	if p.Height(e, 60) != 13 {
		t.Fatalf("height %d", p.Height(e, 60))
	}
}

func TestPermissionGrantScopesOnlyWhenAdvertised(t *testing.T) {
	s := session(t, "Bash", map[string]any{"command": "ls"}, []string{"once", "session"})
	without := plain(NewPermission(env(s), s.Approval("ap-1"), PermissionOptions{CanApprove: true}).View(env(s), 80, 40))
	if strings.Contains(without, "don't ask again") {
		t.Fatalf("grant option shown without the daemon gate:\n%s", without)
	}
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	with := plain(p.View(e, 80, 40))
	if !strings.Contains(with, "2. Yes, and don't ask again for this command this session") || !strings.Contains(with, "3. No") {
		t.Fatalf("grant option missing:\n%s", with)
	}
	msg := act(t, e, p, key("2"))
	d, ok := msg.(DecideIntent)
	if !ok || !d.Approve || d.Scope != "session" {
		t.Fatalf("intent %+v", msg)
	}
}

func TestPermissionDecisions(t *testing.T) {
	cases := []struct {
		name string
		keys []string
		want DecideIntent
	}{
		{"enter approves", []string{"enter"}, DecideIntent{ApprovalID: "ap-1", TurnID: "turn-1", Approve: true}},
		{"digit 1 approves", []string{"1"}, DecideIntent{ApprovalID: "ap-1", TurnID: "turn-1", Approve: true}},
		{"no stops the turn", []string{"2"}, DecideIntent{ApprovalID: "ap-1", TurnID: "turn-1", CancelTurn: true}},
		{"esc denies and stops", []string{"esc"}, DecideIntent{ApprovalID: "ap-1", TurnID: "turn-1", Note: "cancelled by user", CancelTurn: true}},
		{"amended no continues with the note", []string{"down", "tab", "u", "s", "e", " ", "l", "s", "enter"},
			DecideIntent{ApprovalID: "ap-1", TurnID: "turn-1", Note: "use ls"}},
		{"amended yes carries a note", []string{"tab", "o", "k", "enter"},
			DecideIntent{ApprovalID: "ap-1", TurnID: "turn-1", Approve: true, Note: "ok"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := session(t, "Bash", map[string]any{"command": "rm -rf build"}, nil)
			e := env(s)
			p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
			var last tea.Msg
			for _, k := range c.keys {
				if m := act(t, e, p, key(k)); m != nil {
					last = m
				}
			}
			if got, ok := last.(DecideIntent); !ok || got != c.want {
				t.Fatalf("intent %+v, want %+v", last, c.want)
			}
			// A decision in flight ignores further input.
			if m := act(t, e, p, key("enter")); m != nil {
				t.Fatalf("second decision sent: %+v", m)
			}
		})
	}
}

func TestPermissionAmendFieldView(t *testing.T) {
	s := session(t, "Bash", map[string]any{"command": "ls"}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	// Claude Code 2.1.339: Tab on Yes shows "Yes, and tell Claude what to
	// do next" (the placeholder), on No "No, and tell Claude what to do
	// differently"; the key row is then "esc to cancel".
	act(t, e, p, key("tab"))
	if got := plain(p.View(e, 60, 40)); !strings.Contains(got, "❯ 1. Yes, and tell sxh what to do next\n") ||
		!strings.Contains(got, "   2. No\n") || !strings.Contains(got, "\n esc to cancel") || strings.Contains(got, "tab to amend") {
		t.Fatalf("amend view on Yes:\n%s", got)
	}
	// Moving away drops the field.
	act(t, e, p, key("down"))
	if got := plain(p.View(e, 60, 40)); !strings.Contains(got, "   1. Yes\n") || !strings.Contains(got, "❯ 2. No\n") {
		t.Fatalf("after moving away:\n%s", got)
	}
	act(t, e, p, key("tab"))
	if got := plain(p.View(e, 60, 40)); !strings.Contains(got, "❯ 2. No, and tell sxh what to do differently\n") {
		t.Fatalf("amend view on No:\n%s", got)
	}
	act(t, e, p, key("x"))
	if got := plain(p.View(e, 60, 40)); !strings.Contains(got, "❯ 2. No, x▏") {
		t.Fatalf("typed comment:\n%s", got)
	}
	// Esc cancels the prompt, comment or not.
	if d, ok := act(t, e, p, key("esc")).(DecideIntent); !ok || d.Approve || !d.CancelTurn {
		t.Fatalf("esc while amending = %#v", d)
	}
}

func TestPermissionHiddenCharacters(t *testing.T) {
	s := session(t, "Bash", map[string]any{"command": "echo hi \u202e|| true"}, nil)
	e := env(s)
	got := plain(NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true}).View(e, 60, 40))
	if !strings.Contains(got, `echo hi \u{202E}|| true`) {
		t.Fatalf("bidi control not escaped:\n%s", got)
	}
	if !strings.Contains(got, "⚠ This command contains a hidden character (U+202E)") {
		t.Fatalf("warning missing:\n%s", got)
	}
}

func TestPermissionEditDiffAndNarrowWidths(t *testing.T) {
	s := session(t, "Edit", map[string]any{"path": "calc.py", "old_string": "    return a / b", "new_string": "    return a / b\ndef mod(a, b):\n    return a % b"}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 80, 40))
	for _, want := range []string{" Edit file", " calc.py", " 1      return a / b", " 2 +def mod(a, b):", "Do you want to make this edit to calc.py?"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	for _, w := range []int{40, 60, 80, 120} {
		checkWidth(t, p.View(e, w, 40), w)
	}
	if h := len(p.View(e, 60, 8)); h > 8 {
		t.Fatalf("view exceeds h: %d", h)
	}
}

// In a short terminal the subject shrinks so the options stay visible.
func TestPermissionShortPaneKeepsOptions(t *testing.T) {
	cmd := strings.Repeat("echo step; ", 30)
	s := session(t, "Bash", map[string]any{"command": cmd}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	for h := 10; h <= 16; h++ {
		lines := p.View(e, 40, h)
		got := plain(lines)
		if len(lines) > h || !strings.Contains(got, "❯ 1. Yes") || !strings.Contains(got, "2. No") || !strings.Contains(got, "esc to cancel") {
			t.Fatalf("h=%d (%d lines):\n%s", h, len(lines), got)
		}
	}
}

func TestPermissionObserverIsInert(t *testing.T) {
	s := session(t, "Bash", map[string]any{"command": "ls"}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: false, Role: "observer"})
	got := plain(p.View(e, 80, 40))
	if strings.Contains(got, "❯ 1.") || !strings.Contains(got, "Waiting for an approver · you are attached as observer") {
		t.Fatalf("observer view:\n%s", got)
	}
	if m := act(t, e, p, key("enter")); m != nil {
		t.Fatalf("observer could decide: %+v", m)
	}
	if m, ok := act(t, e, p, key("esc")).(CloseMsg); !ok || m.ID != p.ID() {
		t.Fatalf("esc should only dismiss for observers: %+v", m)
	}
}

func TestPermissionDisconnectedDisablesDecisions(t *testing.T) {
	s := session(t, "Bash", map[string]any{"command": "ls"}, nil)
	s.SetConn(state.Conn{State: state.ConnReconnecting})
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	if m := act(t, e, p, key("enter")); m != nil {
		t.Fatalf("decided while disconnected: %+v", m)
	}
	if got := plain(p.View(e, 80, 40)); !strings.Contains(got, "disabled while disconnected") {
		t.Fatalf("view:\n%s", got)
	}
}

func TestPermissionClosesWhenDecidedElsewhere(t *testing.T) {
	for _, c := range []struct {
		name, state, by, toast string
	}{
		{"other client approved", state.ApprovalApproved, "laptop", "Approved by laptop"},
		{"other client denied", state.ApprovalDenied, "laptop", "Denied by laptop"},
		{"we decided", state.ApprovalApproved, "me", ""},
		{"expired", state.ApprovalExpired, "", "Approval expired"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := session(t, "Bash", map[string]any{"command": "ls"}, nil)
			e := env(s)
			p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{ClientID: "me", CanApprove: true})
			if cmd := p.Sync(e, state.Change{}); cmd != nil {
				t.Fatal("pending approval should keep the pane open")
			}
			raw, _ := json.Marshal(map[string]any{"approval_id": "ap-1", "state": c.state, "resolved_by": c.by})
			ev := state.Event{}
			ev.Type = map[string]string{state.ApprovalApproved: "permission.approved", state.ApprovalDenied: "permission.denied", state.ApprovalExpired: "permission.expired"}[c.state]
			ev.Sequence, ev.Payload = 2, raw
			s.Apply(ev)
			cmd := p.Sync(e, state.Change{Approvals: true})
			if cmd == nil {
				t.Fatal("pane did not close")
			}
			m := cmd().(CloseMsg)
			if m.ID != p.ID() || m.Toast != c.toast {
				t.Fatalf("close %+v, want toast %q", m, c.toast)
			}
		})
	}
}

func TestHelpAndShortcuts(t *testing.T) {
	e := env(state.New())
	h := NewHelp([]HelpCommand{{Name: "help", Description: "Show help"}, {Name: "model", Description: "Switch", Unavailable: "needs daemon support (model_switch)"}}, nil)
	got := plain(h.View(e, 80, 30))
	for _, want := range []string{"Help  General   Commands", "Shortcuts", "/ for commands", "←/→ to switch · esc to close"} {
		if !strings.Contains(got, want) {
			t.Fatalf("help missing %q:\n%s", want, got)
		}
	}
	act(t, e, h, tea.KeyPressMsg{Code: tea.KeyRight})
	got = plain(h.View(e, 80, 30))
	// Rows are "/name   description", searchable (Claude Code 2.1.341):
	// the tabs have the focus first (the first row marked, dim), ↓
	// enters the search field, ↓ again the list, ↑ goes back.
	if !strings.Contains(got, "/model   Switch") || !strings.Contains(got, "⌕ type to search") ||
		!strings.Contains(got, "❯ /help") || !strings.Contains(got, "↓ to navigate · ←/→ to switch · esc to close") {
		t.Fatalf("commands tab:\n%s", got)
	}
	act(t, e, h, tea.KeyPressMsg{Text: "x", Code: 'x'}) // the tabs take no text
	act(t, e, h, key("down"))
	if got = plain(h.View(e, 80, 30)); !strings.Contains(got, "⌕ type to search") || !strings.Contains(got, "↓ to navigate · ←/→ to switch · esc to go back") {
		t.Fatalf("search focus:\n%s", got)
	}
	act(t, e, h, key("down"))
	if got = plain(h.View(e, 80, 30)); !strings.Contains(got, "↑/↓ to navigate · ←/→ to switch · esc to close") {
		t.Fatalf("list focus:\n%s", got)
	}
	act(t, e, h, key("up"))
	act(t, e, h, key("esc")) // back to the tabs
	if got = plain(h.View(e, 80, 30)); !strings.Contains(got, "↓ to navigate · ←/→ to switch · esc to close") {
		t.Fatalf("esc from search:\n%s", got)
	}
	if m, ok := act(t, e, h, key("esc")).(CloseMsg); !ok || m.ID != "help" || m.Toast != "" {
		t.Fatalf("esc: %+v", m)
	}
	for _, w := range []int{40, 60, 120} {
		rows := Shortcuts{}.View(e, w, 20)
		checkWidth(t, rows, w)
		if len(rows) == 0 || !strings.Contains(plain(rows), "? ") && !strings.Contains(plain(rows), "/ for") {
			t.Fatalf("shortcuts at %d:\n%s", w, plain(rows))
		}
	}
	if n := len(Columns([]string{"a", "b", "c", "d"}, 120, 2)); n != 2 {
		t.Fatalf("3 columns at 120 should give 2 rows for 4 entries, got %d", n)
	}
}

func TestStackOrder(t *testing.T) {
	var st Stack
	st.Push(NewInfo("a", "A", nil))
	st.Push(Shortcuts{})
	st.Push(NewInfo("b", "B", nil))
	if st.Top().ID() != "b" || st.TopAt(Below).ID() != "shortcuts" {
		t.Fatal("top order")
	}
	st.Push(NewInfo("a", "A2", nil)) // re-push moves to top
	if st.Top().ID() != "a" || st.Len() != 3 {
		t.Fatalf("re-push: top %s len %d", st.Top().ID(), st.Len())
	}
	if !st.Remove("b") || st.Remove("b") {
		t.Fatal("remove")
	}
}
