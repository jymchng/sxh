package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// PLAN-06: the "Type something else" row draws its caret as an inverse cell
// with the terminal cursor hidden (Claude Code 2.1.336, live capture
// 2026-12-05), the hint names the editor as Claude Code does (a capital
// first letter, "Vim" for vi), and ctrl+g runs $EDITOR on the typed
// answer.
func TestQuestionOtherCursorAndEditor(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "ed.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'edited answer\\n' > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", script)
	syncExec(t)
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	questionRequested(f, "int-q", "ses-1")
	// Claude Code draws the caret (an inverse cell) and keeps the
	// terminal cursor hidden, parked on it (plan A3, capture 79): the
	// cursor the frame asks for is the caret's cell, none without one.
	caret := func() (int, int, bool) {
		lines, cur := f.m.Render(f.m.w, f.m.h)
		for i, l := range lines {
			if j := strings.Index(l, "\x1b[7"); j >= 0 && strings.Contains(ansi.Strip(l), "3. ") {
				x := term.Width(ansi.Strip(l[:j]))
				if cur == nil || cur[0] != x || cur[1] != i {
					t.Fatalf("terminal cursor %v, want it parked on the caret %d,%d", cur, x, i)
				}
				return x, i, true
			}
		}
		if cur != nil {
			t.Fatalf("terminal cursor %v with no caret drawn", cur)
		}
		return 0, 0, false
	}
	if _, _, ok := caret(); ok {
		t.Fatalf("caret before the field has focus\n%s", f.screen())
	}
	f.key("3")
	row := -1
	for i, l := range strings.Split(f.screen(), "\n") {
		if strings.Contains(l, "3. ") && strings.Contains(l, "Type something else") {
			row = i
		}
	}
	if x, y, ok := caret(); !ok || x != 7 || y != row {
		t.Fatalf("caret %d,%d,%v, want 7,%d\n%s", x, y, ok, row, f.screen())
	}
	if s := f.screen(); !strings.Contains(s, "ctrl+g to edit in Ed.sh · esc to cancel") || strings.Contains(s, "▏") {
		t.Fatalf("hint or drawn bar caret:\n%s", s)
	}
	f.typeText("abc")
	if x, y, ok := caret(); !ok || x != 10 || y != row {
		t.Fatalf("caret after typing %d,%d,%v", x, y, ok)
	}
	f.key("ctrl+g")
	if s := f.screen(); !strings.Contains(s, "❯ 3. edited answer") {
		t.Fatalf("editor result:\n%s", s)
	}
	f.key("enter")
	p := rpcParams(t, f, "interaction.answer", 0)
	b, _ := json.Marshal(p["answer"])
	if string(b) != `{"answers":{"Should I name the file gamma.txt or delta.txt?":{"other":"edited answer"}}}` {
		t.Fatalf("answer = %s", b)
	}
}

// PLAN-06: Claude Code's editor names in "ctrl+g to edit in <editor>".
func TestEditorDisplayName(t *testing.T) {
	for in, want := range map[string]string{
		"vi": "Vim", "/usr/bin/vim": "Vim", "code --wait": "VS Code", "nano": "nano",
		"emacs -nw": "Emacs", "hx": "Hx", "/opt/ed.sh": "Ed.sh", "": "IDE",
	} {
		if got := editorDisplayName(strings.Fields(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
