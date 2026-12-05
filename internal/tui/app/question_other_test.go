package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// PLAN-06: the "Type something." row puts the terminal cursor on its
// caret (Claude Code declares the cursor there; no drawn caret), the
// hint names the editor, and ctrl+g runs $EDITOR on the typed answer.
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
	if _, cur := f.m.Render(f.m.w, f.m.h); cur != nil {
		t.Fatalf("cursor %v before the field has focus", cur)
	}
	f.key("3")
	lines, cur := f.m.Render(f.m.w, f.m.h)
	row := -1
	for i, l := range lines {
		if strings.Contains(l, "3. ") && strings.Contains(l, "Type something.") {
			row = i
		}
	}
	if cur == nil || cur[0] != 5 || cur[1] != row {
		t.Fatalf("cursor %v, want [5 %d]\n%s", cur, row, f.screen())
	}
	if s := f.screen(); !strings.Contains(s, "ctrl+g to edit in ed.sh · Esc to cancel") || strings.Contains(s, "▏") {
		t.Fatalf("hint or drawn caret:\n%s", s)
	}
	f.typeText("abc")
	if _, cur := f.m.Render(f.m.w, f.m.h); cur == nil || cur[0] != 8 || cur[1] != row {
		t.Fatalf("cursor after typing %v", cur)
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
