package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// ideDiffFixture: a session with an editor as its server "ide" (a lock
// file in a temporary folder), a daemon that shows diffs in it.
func ideDiffFixture(t *testing.T, saveHint bool) *fixture {
	t.Helper()
	f, _ := ideFixture(t, false)
	withCaps(f, append([]string{"ide_diff", "mcp_dynamic_config", "session_configure"}, tui3Features...)...)
	f.m.s.Info().Config["mcp_config"] = `{"mcpServers":{"ide":{"type":"ws","url":"ws://127.0.0.1:41001"}}}`
	f.link.CallFn = func(method string, params, result any) error {
		if method == "ide.diff.open" {
			return json.Unmarshal([]byte(`{"opened":true,"ide_name":"Visual Studio Code","tab_name":"✻ [Claude Code] calc.py (1a2b3c) ⧉"}`), result)
		}
		return nil
	}
	old := dialogs.IDESaveHint
	dialogs.IDESaveHint = func() bool { return saveHint }
	t.Cleanup(func() { dialogs.IDESaveHint = old })
	return f
}

// TestIDEDiffPrompt (requirement EXT-21; Claude Code 2.1.337's
// showingDiffInIDE): the prompt of an Edit asks the daemon to show the
// change in the connected editor; meanwhile it is titled "Opened changes
// in <editor> ⧉" and has no diff, with "Save file to continue…" in an
// editor's terminal; its answers stay. When the editor fails the diff is
// back. With diffTool "terminal" the editor is not asked.
func TestIDEDiffPrompt(t *testing.T) {
	f := ideDiffFixture(t, true)
	editRequested(f)
	calls := f.link.CallsTo("ide.diff.open")
	if len(calls) != 1 {
		t.Fatalf("ide.diff.open calls = %d", len(calls))
	}
	raw, _ := json.Marshal(calls[0].Args)
	if s := string(raw); !strings.Contains(s, `"approval_id":"ap-1"`) || !strings.Contains(s, `"ide_name":"Visual Studio Code"`) || strings.Contains(s, "running_in_windows") {
		t.Fatalf("ide.diff.open %s", s)
	}
	f.mustContain("Opened changes in Visual Studio Code ⧉", "Save file to continue…", "Do you want to make this edit to calc.py?", "1. Yes")
	f.mustNotContain("raise ZeroDivisionError", "╌╌╌")

	// The editor went away: the prompt shows the change itself.
	f.emit(f.eph("ide.diff_closed", map[string]any{"approval_id": "ap-1", "outcome": "failed"}))
	f.mustContain("raise ZeroDivisionError", "Do you want to make this edit to calc.py?")
	f.mustNotContain("Opened changes in")

	// Another client's request shows here too.
	f.emit(f.eph("ide.diff_opened", map[string]any{"approval_id": "ap-1", "ide_name": "Cursor"}))
	f.mustContain("Opened changes in Cursor ⧉")
	// Answered: the mark goes with the prompt.
	f.emit(f.ev("permission.approved", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Edit", "state": "APPROVED", "resolved_by": "ide"}))
	if len(ideDiffs(f.m.s)) != 0 {
		t.Fatalf("the diff mark stayed: %v", ideDiffs(f.m.s))
	}
	f.mustNotContain("Opened changes in")

	// No "Save file to continue…" outside an editor's terminal.
	f = ideDiffFixture(t, false)
	editRequested(f)
	f.mustContain("Opened changes in Visual Studio Code ⧉")
	f.mustNotContain("Save file to continue…", "raise ZeroDivisionError")

	// diffTool terminal: the terminal's own diff, the editor is not asked.
	f = ideDiffFixture(t, true)
	f.m.prefs = f.m.prefs.With(prefs.DiffTool, "terminal")
	editRequested(f)
	if n := len(f.link.CallsTo("ide.diff.open")); n != 0 {
		t.Fatalf("diffTool terminal: %d ide.diff.open calls", n)
	}
	f.mustContain("raise ZeroDivisionError")

	// No editor, or a daemon without the feature: nothing is asked.
	f = ideDiffFixture(t, true)
	f.m.s.Info().Config["mcp_config"] = ""
	editRequested(f)
	if n := len(f.link.CallsTo("ide.diff.open")); n != 0 {
		t.Fatalf("no editor: %d ide.diff.open calls", n)
	}
	f = ideDiffFixture(t, true)
	withCaps(f, tui3Features...)
	editRequested(f)
	if n := len(f.link.CallsTo("ide.diff.open")); n != 0 {
		t.Fatalf("no ide_diff feature: %d ide.diff.open calls", n)
	}

	// The daemon cannot show it (not connected, nothing to show).
	f = ideDiffFixture(t, true)
	f.link.CallFn = func(method string, params, result any) error {
		return json.Unmarshal([]byte(`{"opened":false,"reason":"not_connected"}`), result)
	}
	editRequested(f)
	f.mustContain("raise ZeroDivisionError")
}

// TestIDEDiffToolRow: /config's "Diff tool" row (Claude Code's, auto or
// terminal) is there while the session has an editor.
func TestIDEDiffToolRow(t *testing.T) {
	f := ideDiffFixture(t, false)
	f.command("/config")
	f.typeText("Diff tool")
	f.mustContain("Diff tool", "auto")
	f = ideDiffFixture(t, false)
	f.m.s.Info().Config["mcp_config"] = ""
	f.command("/config")
	f.typeText("Diff tool")
	f.mustNotContain("Diff tool  ")
}

// TestGoldenIDEDiffPrompt: the prompt of an edit shown in the editor.
func TestGoldenIDEDiffPrompt(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	for _, sz := range [][2]int{{120, 40}, {80, 24}} {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			f := ideDiffFixture(t, true)
			f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			editRequested(f)
			f.checkFrame()
			lines, _ := f.m.Render(sz[0], sz[1])
			base := fmt.Sprintf("permission-edit-ide_%dx%d", sz[0], sz[1])
			golden(t, base+".plain", f.screen()+"\n")
			golden(t, base+".ansi", strings.Join(lines, "\n")+"\n")
		})
	}
}

// TestIDEDiffPromptLayout: one blank row between the head and the
// question, with and without the save hint.
func TestIDEDiffPromptLayout(t *testing.T) {
	for _, hint := range []bool{true, false} {
		f := ideDiffFixture(t, hint)
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		editRequested(f)
		want := " Opened changes in Visual Studio Code ⧉\n calc.py\n\n Do you want to make this edit to calc.py?"
		if hint {
			want = " Opened changes in Visual Studio Code ⧉\n calc.py\n Save file to continue…\n\n Do you want to make this edit to calc.py?"
		}
		if scr := f.screen(); !strings.Contains(scr, want) {
			t.Fatalf("hint %v:\n%s", hint, scr)
		}
	}
}

// TestMCPHidesIDEServer: the connected editor (server "ide") is not in
// /mcp's panel, nor a target of its verbs, as in Claude Code 2.1.337.
func TestMCPHidesIDEServer(t *testing.T) {
	script := func(l *daemonlink.FakeLink) {
		l.Respond("mcp.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false, "servers": append(mcpServers(),
			obj{"name": "ide", "scope": "dynamic", "transport": "ws", "summary": "ws://127.0.0.1:41001", "status": "connected", "enabled": true, "approval": "not_required"})})
	}
	f := newTUI4Fixture(t, script, "mcp")
	f.command("/mcp")
	f.mustContain("github", "notes")
	f.mustNotContain("ide ", "41001", "6 servers")
	f.key("esc")
	f.command("/mcp reconnect ide")
	f.mustContain(`MCP server "ide" not found`)
	if got := mcpVisible(mcpdlg.List{Servers: []mcpdlg.Server{{Name: "ide"}}}); len(got.Servers) != 0 {
		t.Fatalf("only the editor: %v", got.Servers)
	}
}
