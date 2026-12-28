package hub

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// press delivers a modified key (ctrl+j, shift+enter, ctrl+enter, ctrl+_)
// the way the app does.
func press(h *Hub, e dialogs.Env, code rune, mod tea.KeyMod) tea.Msg {
	msg := tea.KeyPressMsg{Code: code, Mod: mod}
	var cmd tea.Cmd
	handled := false
	if r := e.Keys.Resolve(h.Contexts(), msg, t0); r.Action != "" {
		handled, cmd = h.HandleAction(e, r.Action, r.Key)
	}
	if !handled {
		_, cmd = h.HandleKey(e, msg)
	}
	if cmd != nil {
		return cmd()
	}
	return nil
}

func typeIn(h *Hub, e dialogs.Env, s string) {
	for _, r := range s {
		k := string(r)
		if r == ' ' {
			k = "space"
		}
		key(h, e, k)
	}
}

// manyEntries is a list longer than any screen.
func manyEntries() []Entry {
	var out []Entry
	for i := 0; i < 40; i++ {
		out = append(out, Entry{SessionID: "s" + itoa(i), Name: "session " + itoa(i), Status: StatusIdle, LastActivityAt: t0.Add(-time.Duration(i+1) * time.Minute)})
	}
	return out
}

func listRows(lines []string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, "session ") {
			n++
		}
	}
	return n
}

// Every newline key of the conversation composer works in the dispatch
// input; the input grows a row per line, the list gives way, and Enter
// sends the whole text.
func TestDispatchInputMultiline(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true})
	h.SetOverview(manyEntries(), "", t0, false)
	before := listRows(h.View(e, 80, 24))

	typeIn(h, e, "first")
	press(h, e, 'j', tea.ModCtrl)
	typeIn(h, e, "second")
	press(h, e, tea.KeyEnter, tea.ModShift)
	typeIn(h, e, "third")
	press(h, e, tea.KeyEnter, tea.ModAlt)
	typeIn(h, e, `fourth\`)
	if m := key(h, e, "enter"); m != nil { // "\" then Enter: a newline
		t.Fatalf("backslash enter sent %#v", m)
	}
	typeIn(h, e, "fifth")
	want := "first\nsecond\nthird\nfourth\nfifth"
	if h.Input() != want {
		t.Fatalf("input %q", h.Input())
	}
	lines := h.View(e, 80, 24)
	out := plain(append([]string{}, lines...))
	for _, l := range strings.Split(want, "\n") {
		if !strings.Contains(out, l) {
			t.Fatalf("line %q not drawn:\n%s", l, out)
		}
	}
	if after := listRows(lines); after >= before {
		t.Fatalf("the list kept %d rows (was %d) under a 5-line input:\n%s", after, before, out)
	}
	_, y, ok := h.Cursor(e, 80, 24)
	if !ok || !strings.Contains(lines[y], "fifth") {
		t.Fatalf("cursor row %d is %q", y, lines[y])
	}
	// Undo takes the last word back (the composer's word-grouped undo).
	press(h, e, '_', tea.ModCtrl)
	if strings.HasSuffix(h.Input(), "fifth") {
		t.Fatalf("undo kept %q", h.Input())
	}
	typeIn(h, e, "fifth")
	if m, ok := key(h, e, "enter").(DispatchIntent); !ok || m.Text != want || m.Attach {
		t.Fatalf("enter: %#v", m)
	}
	if h.Input() != "" {
		t.Fatalf("input kept: %q", h.Input())
	}
}

// Ctrl+Enter dispatches and attaches (Claude Code's agent view key);
// Alt+Enter is a newline, as in the conversation.
func TestDispatchAndOpenKey(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true})
	h.SetOverview(entries(), "", t0, false)
	typeIn(h, e, "run the linter")
	if m, ok := press(h, e, tea.KeyEnter, tea.ModCtrl).(DispatchIntent); !ok || !m.Attach || m.Text != "run the linter" {
		t.Fatalf("ctrl+enter: %#v", m)
	}
}

// Up and Down move the caret inside a multi-row input and never move the
// selection there; with one row they move the list as before.
func TestDispatchUpDownCaretVersusList(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CameFrom: "a"})
	h.SetOverview(entries(), "", t0, false)
	typeIn(h, e, "one")
	press(h, e, 'j', tea.ModCtrl)
	typeIn(h, e, "two")
	press(h, e, 'j', tea.ModCtrl)
	typeIn(h, e, "three")
	h.View(e, 80, 24)
	sel := h.Selected()
	row := func() int { r, _ := h.in.CaretRow(h.inW); return r }
	if row() != 2 {
		t.Fatalf("caret row %d", row())
	}
	key(h, e, "up")
	key(h, e, "up")
	if row() != 0 || h.Selected() != sel {
		t.Fatalf("up: caret row %d, selection %q (was %q)", row(), h.Selected(), sel)
	}
	key(h, e, "up") // the top row: the key stays with the input
	if row() != 0 || h.Selected() != sel {
		t.Fatalf("up at the top: caret row %d, selection %q", row(), h.Selected())
	}
	typeIn(h, e, ">")
	if !strings.HasPrefix(h.Input(), "one>\n") { // the caret keeps its column

		t.Fatalf("typed at the wrong place: %q", h.Input())
	}
	key(h, e, "down")
	key(h, e, "down")
	key(h, e, "down")
	if row() != 2 || h.Selected() != sel {
		t.Fatalf("down: caret row %d, selection %q", row(), h.Selected())
	}
	// Home and End edit the line while there is text.
	key(h, e, "home")
	typeIn(h, e, "<")
	if !strings.HasSuffix(h.Input(), "\n<three") || h.Selected() != sel {
		t.Fatalf("home: %q, selection %q", h.Input(), h.Selected())
	}
	// One row of text: Claude Code marks no row while a task is typed
	// and the arrows do not move the list; an empty input gives the
	// keys back to it.
	key(h, e, "esc")
	key(h, e, "esc") // esc×2 clears a typed task, as Claude Code
	typeIn(h, e, "short")
	key(h, e, "up")
	if h.Selected() != sel {
		t.Fatal("up moved the selection while a task is typed")
	}
	if out := plain(h.View(e, 80, 24)); strings.Contains(out, "\n❯ ∙") || strings.Contains(out, "\n❯ ✻") {
		t.Fatalf("a row is marked while a task is typed:\n%s", out)
	}
	key(h, e, "esc")
	key(h, e, "esc")
	key(h, e, "up")
	if h.Selected() == sel {
		t.Fatal("up on an empty input did not move the selection")
	}
}

// A soft-wrapped long line is several rows too.
func TestDispatchUpDownInWrappedLine(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CameFrom: "a"})
	h.SetOverview(entries(), "", t0, false)
	typeIn(h, e, strings.Repeat("word ", 30))
	h.View(e, 60, 20)
	if _, rows := h.in.CaretRow(h.inW); rows < 2 {
		t.Fatalf("rows %d", rows)
	}
	key(h, e, "up")
	if h.Selected() != "a" {
		t.Fatalf("up in a wrapped line moved the selection to %q", h.Selected())
	}
}

// Multi-line paste keeps its lines; a long paste collapses to a
// placeholder and the full text is dispatched.
func TestDispatchPaste(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true})
	h.SetOverview(entries(), "", t0, false)
	h.Paste("fix the parser\nthen run the tests")
	if h.Input() != "fix the parser\nthen run the tests" {
		t.Fatalf("paste: %q", h.Input())
	}
	key(h, e, "esc")
	key(h, e, "esc")
	long := strings.Repeat("line\n", 9) + "end"
	h.Paste(long)
	if !strings.Contains(h.Input(), "[Pasted text #") {
		t.Fatalf("long paste not collapsed: %q", h.Input())
	}
	if m, ok := key(h, e, "enter").(DispatchIntent); !ok || m.Text != long {
		t.Fatalf("enter: %#v", m)
	}
}

// The cursor follows the input's caret row with 1, 3 and many lines,
// with and without the hint row.
func TestCursorRowMultiline(t *testing.T) {
	e := env(term.Unicode)
	for _, n := range []int{1, 3, 12} {
		for _, hint := range []string{"", tooShort} {
			h := New(Options{CanSubmit: true})
			h.SetOverview(entries(), "", t0, false)
			for i := 0; i < n; i++ {
				if i > 0 {
					press(h, e, 'j', tea.ModCtrl)
				}
				typeIn(h, e, "row"+string(rune('a'+i)))
			}
			h.Toast(hint, t0)
			lines := h.View(e, 80, 24)
			x, y, ok := h.Cursor(e, 80, 24)
			last := "row" + string(rune('a'+n-1))
			if !ok || !strings.Contains(lines[y], last) || x != 2+len(last) {
				t.Fatalf("%d lines, hint %q: cursor (%d,%d) on %q", n, hint, x, y, lines[y])
			}
			if hint != "" && !strings.Contains(plain(append([]string{}, lines...)), hint) {
				t.Fatalf("hint row missing")
			}
			// Claude Code: a notice stands in the footer's row.
			if want := map[bool]string{true: hint, false: "enter to"}[hint != ""]; !strings.Contains(lines[len(lines)-1], want) {
				t.Fatalf("last row lacks %q: %q", want, lines[len(lines)-1])
			}
			if n == 12 { // capped at max(3, 24/3) rows, scrolled to the caret
				rows := 0
				for _, l := range lines {
					if strings.Contains(l, "row") {
						rows++
					}
				}
				if rows != 8 {
					t.Fatalf("12 lines drawn in %d rows, want 8", rows)
				}
			}
			// Up from the last row puts the cursor one row higher.
			key(h, e, "up")
			if n > 1 {
				lines = h.View(e, 80, 24)
				_, y2, _ := h.Cursor(e, 80, 24)
				if y2 != y-1 && n < 12 {
					t.Fatalf("%d lines: up moved the cursor from row %d to %d", n, y, y2)
				}
				if !strings.Contains(lines[y2], "row"+string(rune('a'+n-2))) {
					t.Fatalf("%d lines: cursor row after up is %q", n, lines[y2])
				}
			}
		}
	}
}

// The peek reply takes multi-line text, grows inside the panel, keeps
// Up/Down while it holds text, and sends the whole text.
func TestPeekReplyMultiline(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CameFrom: "a"})
	h.SetOverview(entries(), "", t0, false)
	if m, ok := key(h, e, "space").(PeekIntent); !ok || m.SessionID != "a" {
		t.Fatalf("space: %#v", m)
	}
	h.SetPeek(PeekData{SessionID: "a"})
	typeIn(h, e, "check the logs")
	press(h, e, 'j', tea.ModCtrl)
	typeIn(h, e, "then")
	press(h, e, tea.KeyEnter, tea.ModShift)
	typeIn(h, e, "report back")
	if h.Reply() != "check the logs\nthen\nreport back" || h.Input() != "" {
		t.Fatalf("reply %q, input %q", h.Reply(), h.Input())
	}
	lines := h.View(e, 80, 24)
	out := plain(append([]string{}, lines...))
	for _, l := range []string{"check the logs", "then", "report back"} {
		if !strings.Contains(out, "│ ") || !strings.Contains(out, l) {
			t.Fatalf("reply line %q not in the peek:\n%s", l, out)
		}
	}
	x, y, ok := h.Cursor(e, 80, 24)
	if !ok || !strings.Contains(lines[y], "report back") || !strings.HasPrefix(ansi.Strip(lines[y]), "│ ") || x != 4+len("report back") {
		t.Fatalf("cursor (%d,%d) on %q", x, y, lines[y])
	}
	key(h, e, "up")
	if h.PeekOpen() != "a" || h.Selected() != "a" {
		t.Fatalf("up moved the peek to %q", h.PeekOpen())
	}
	lines = h.View(e, 80, 24)
	if _, y2, _ := h.Cursor(e, 80, 24); y2 != y-1 || !strings.Contains(lines[y2], "then") {
		t.Fatalf("up: cursor row %d (%q), was %d", y2, lines[y2], y)
	}
	key(h, e, "up")
	key(h, e, "up") // top row: stays
	if h.PeekOpen() != "a" {
		t.Fatalf("up at the top moved the peek to %q", h.PeekOpen())
	}
	if m, ok := key(h, e, "enter").(ReplyIntent); !ok || m.Text != "check the logs\nthen\nreport back" || m.SessionID != "a" {
		t.Fatalf("enter: %#v", m)
	}
	if h.Reply() != "" {
		t.Fatalf("reply kept: %q", h.Reply())
	}
	// An empty reply leaves Up/Down to the list (peek the next row).
	key(h, e, "up")
	if h.PeekOpen() == "a" {
		t.Fatal("up with an empty reply did not move the peek")
	}
}

// Failed sends come back: into the empty input, else onto the kill ring.
func TestDispatchFailedRestores(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true})
	h.SetOverview(entries(), "", t0, false)
	h.DispatchFailed("one\ntwo", "boom")
	if h.Input() != "one\ntwo" {
		t.Fatalf("input %q", h.Input())
	}
	key(h, e, "esc")
	key(h, e, "esc")
	typeIn(h, e, "new")
	h.DispatchFailed("lost", "boom")
	if h.Input() != "new" || !strings.Contains(plain(h.View(e, 80, 24)), "ctrl+y restores the text") {
		t.Fatalf("input %q", h.Input())
	}
	press(h, e, 'y', tea.ModCtrl)
	if h.Input() != "newlost" {
		t.Fatalf("ctrl+y: %q", h.Input())
	}
}

// A slash command typed as a reply that is not one of the view's own
// is the session's (Claude Code 2.1.358 types the reply into the
// session, live 2026-12-28): it is sent as a "command" reply and the
// row reads it. Without the daemon's feature the view refuses it.
func TestPeekReplySlashCommandGoesToTheSession(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CanCommand: true, CameFrom: "a"})
	h.SetOverview(entries(), "", t0, false)
	key(h, e, "space")
	h.SetPeek(PeekData{SessionID: "a"})
	typeIn(h, e, "/effort low")
	m, ok := key(h, e, "enter").(ReplyIntent)
	if !ok || m.Mode != "command" || m.Text != "/effort low" || m.SessionID != "a" {
		t.Fatalf("enter: %#v", m)
	}
	if h.Reply() != "" {
		t.Fatalf("reply kept: %q", h.Reply())
	}
	if out := plain(h.View(e, 100, 24)); !strings.Contains(out, "/effort low") || strings.Contains(out, "unknown hub command") {
		t.Fatalf("the row does not read the command:\n%s", out)
	}
	old := New(Options{CanSubmit: true, CameFrom: "a"})
	old.SetOverview(entries(), "", t0, false)
	key(old, e, "space")
	old.SetPeek(PeekData{SessionID: "a"})
	typeIn(old, e, "/effort low")
	if m := key(old, e, "enter"); m != nil {
		t.Fatalf("without hub_commands: %#v", m)
	}
	if out := plain(old.View(e, 100, 24)); !strings.Contains(out, "unknown hub command /effort") {
		t.Fatalf("no refusal:\n%s", out)
	}
}
