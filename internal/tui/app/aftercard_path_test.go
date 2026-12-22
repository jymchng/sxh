package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// pathCall adds a Bash call of turn that a closed path was in the way of.
func pathCall(f *fixture, turn, callID string, seq int64, ask map[string]any) {
	ev := f.ev("message.created", map[string]any{"item_id": callID + "-c", "turn_id": turn, "type": state.ItemToolCall})
	ev.Item = item(callID+"-c", turn, state.ItemToolCall, seq, map[string]any{"call_id": callID, "name": "Bash",
		"arguments": map[string]any{"command": "cat ~/priv/f", "description": "Read a closed file"}})
	f.emit(ev)
	ask["turn_id"], ask["call_id"] = turn, callID
	f.emit(f.eph("sandbox.path_blocked", ask))
	res := f.ev("message.created", map[string]any{"item_id": callID + "-r", "turn_id": turn, "type": state.ItemToolResult})
	res.Item = item(callID+"-r", turn, state.ItemToolResult, seq+1, map[string]any{"call_id": callID, "output": "No such file or directory",
		"is_error": true, "exit_code": 1, "cwd": "/home/dev/src/calc", "sandboxed": true})
	f.emit(res)
}

func pathFixture(t *testing.T, ask map[string]any) *fixture {
	t.Helper()
	f := afterCardFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
	pathCall(f, "t1", "c1", 1, ask)
	f.mustNotContain("in the sandbox?")
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	return f
}

// Claude Code 2.1.354 (D354-19; live, captures cc-2.1.354/sandbox-ask): a
// path of sandbox.filesystem.ask is asked about as a blocked site is.
// Nothing is sent on No or when a message closes the question.
func TestSandboxPathPrompt(t *testing.T) {
	ask := func() map[string]any {
		return map[string]any{"path": "/home/dev/priv", "always": true, "write": true}
	}
	f := pathFixture(t, ask())
	f.mustContain("  ╭ Allow /home/dev/priv in the sandbox? Sandboxed commands could then read it and change it\n  ╰ " + netKeysRow + "\n")
	f.mustNotContain("Blocked /home")
	f.key("ctrl+x")
	f.key("y")
	calls := f.link.CallsTo("sandbox.path.allow")
	if len(calls) != 1 {
		t.Fatalf("%d calls", len(calls))
	}
	if p := callParams(t, calls[0]); p["path"] != "/home/dev/priv" || p["scope"] != "user" || p["retry"] != true || p["host"] != nil {
		t.Fatalf("always: %v", p)
	}
	f.mustContain("  ⎿ \u00a0✔ Always allowed in all projects\n")

	f = pathFixture(t, ask())
	f.key("ctrl+x")
	f.key("d")
	f.mustNotContain("in the sandbox?", "Blocked /home", "✔")
	if n := len(f.link.CallsTo("sandbox.path.allow")); n != 0 || f.m.afterCardOn() {
		t.Fatalf("deny: %d calls", n)
	}

	f = pathFixture(t, ask())
	f.typeText("hello")
	f.key("enter")
	f.mustNotContain("in the sandbox?")
	if n := len(f.link.CallsTo("sandbox.path.allow")); n != 0 {
		t.Fatalf("a message: %d calls", n)
	}
}

// A project's entry is not saved: no "always", and its key allows for the
// session. A path the yes opens for reading only says so; a reason of
// the user's settings follows, and the text wraps under a bar.
func TestSandboxPathPromptProjectEntry(t *testing.T) {
	f := pathFixture(t, map[string]any{"path": "/home/dev/open", "always": false, "write": false})
	f.mustContain("  ╭ Allow /home/dev/open in the sandbox? Sandboxed commands could then read it\n  ╰ ctrl+x o this session · ctrl+x d deny · https:")
	f.key("ctrl+x")
	f.key("y")
	calls := f.link.CallsTo("sandbox.path.allow")
	if len(calls) != 1 || callParams(t, calls[0])["scope"] != "session" {
		t.Fatalf("calls %v", calls)
	}
	f.mustContain("  ⎿ \u00a0✔ Allowed for this session\n")

	f = pathFixture(t, map[string]any{"path": "/home/dev/priv", "always": true, "write": true, "reason": "Tax papers, ask me every time you need one of them"})
	f.mustContain("  ╭ Allow /home/dev/priv in the sandbox? Sandboxed commands could then read it and change it. Tax papers, ask me every\n  │ time you need one of them\n  ╰ ctrl+x y always")
}

// A question of a background command or a subagent, whose turn is over or
// not this session's, comes at once above the prompt input; its answer
// is a notice, with a long path cut from the left.
func TestSandboxPathPromptLate(t *testing.T) {
	f := afterCardFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	path := "/home/dev/some/quite/long/way/down/to/the/closed/priv"
	f.emit(f.eph("sandbox.path_blocked", map[string]any{"path": path, "turn_id": "", "call_id": "", "always": true, "write": true}))
	f.mustContain("\n╭ Allow " + path + " in the sandbox?")
	f.key("ctrl+x")
	f.key("y")
	_ = f.screen()
	want := "always allowed …" + path[len(path)-39:] + " in all projects"
	if got := f.toastText(); got != want {
		t.Fatalf("notice %q, want %q", got, want)
	}
}

// Claude Code 2.1.354 (D354-116; live): in fullscreen a click on a choice
// of the sandbox's question answers as its key; the separators, the frame
// and the link do nothing.
func TestSandboxPromptClicks(t *testing.T) {
	// at is the screen place of text.
	at := func(f *fixture, text string) (x, y int) {
		t.Helper()
		lines, _ := f.m.Render(f.m.w, f.m.h)
		for y, l := range lines {
			if i := strings.Index(ansi.Strip(l), text); i >= 0 {
				return ansi.StringWidth(ansi.Strip(l)[:i]), y
			}
		}
		t.Fatalf("no %q on the screen", text)
		return 0, 0
	}
	path := func() *fixture {
		f := pathFixture(t, map[string]any{"path": "/home/dev/priv", "always": true, "write": true})
		f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
		return f
	}
	late := func() *fixture {
		f := afterCardFixture(t)
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
		f.emit(f.eph("sandbox.path_blocked", map[string]any{"path": "/home/dev/priv", "always": true, "write": true}))
		return f
	}
	for name, start := range map[string]func() *fixture{"under the call": path, "above the input": late} {
		for _, c := range []struct {
			text, scope string // scope "": denied
		}{{"ctrl+x y always", "user"}, {"ctrl+x o this session", "session"}, {"ctrl+x d deny", ""}} {
			for _, end := range []int{0, len(c.text) - 1} {
				f := start()
				x, y := at(f, c.text)
				// Beside the choice: nothing.
				for _, dx := range []int{-1, len(c.text)} {
					click(f, x+dx, y)
				}
				click(f, x, y-1)
				// Nor do they fold or unfold the call's rows.
				if nx, ny := at(f, c.text); nx != x || ny != y {
					t.Fatalf("%s, %s: a click beside it moved the question", name, c.text)
				}
				if n := len(f.link.CallsTo("sandbox.path.allow")); n != 0 || f.m.afterCard.netAsk == nil {
					t.Fatalf("%s, %s: a click beside it answered", name, c.text)
				}
				click(f, x+end, y)
				calls := f.link.CallsTo("sandbox.path.allow")
				if f.m.afterCard.netAsk != nil || (c.scope == "") != (len(calls) == 0) {
					t.Fatalf("%s, %s: %d calls", name, c.text, len(calls))
				}
				if c.scope != "" && callParams(t, calls[0])["scope"] != c.scope {
					t.Fatalf("%s, %s: %v", name, c.text, calls[0])
				}
			}
		}
		f := start()
		x, y := at(f, "https://code.claude.com/docs/en/sandboxing")
		click(f, x+3, y)
		if f.m.afterCard.netAsk == nil {
			t.Fatalf("%s: the link answered", name)
		}
	}
	// A site's question too; without the fullscreen mouse, no click counts.
	for _, clicks := range []bool{true, false} {
		f := afterCardFixture(t)
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = clicks, clicks
		f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
		netCall(f, "t1", "c1", 1, "example.org")
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
		x, y := at(f, "ctrl+x o this session")
		click(f, x+2, y)
		if n := len(netAllowCalls(t, f)); (n == 1) != clicks {
			t.Fatalf("mouse clicks %v: %d answers", clicks, n)
		}
	}
	// On a narrow screen the choices wrap; each is still where it is drawn.
	f := path()
	f.send(tea.WindowSizeMsg{Width: 34, Height: 40})
	x, y := at(f, "ctrl+x d deny")
	click(f, x+1, y)
	if f.m.afterCard.netAsk != nil {
		t.Fatal("a wrapped choice took no click")
	}
}
