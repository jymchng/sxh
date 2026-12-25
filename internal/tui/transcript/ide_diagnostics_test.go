package transcript

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestIDEDiagnosticsRow (requirement EXT-21; Claude Code 2.1.337's
// `diagnostics` attachment row): "Found N new diagnostic issues in M
// files (ctrl+o to expand)"; the detailed transcript lists each file and
// its problems. Other notices stay hidden.
func TestIDEDiagnosticsRow(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "edit")
	files := []ide.DiagFile{
		{URI: "file:///w/src/a.go", Diagnostics: []ide.Diagnostic{
			{Message: "undefined: y", Severity: "Error", Range: ide.Range{Start: ide.Position{Line: 2, Character: 8}}, Code: "UndeclaredName", Source: "compiler"},
			{Message: "unused", Severity: "Warning", Range: ide.Range{Start: ide.Position{Line: 9, Character: 0}}},
		}},
		{URI: "_claude_fs_right:/w/b.ts", Diagnostics: []ide.Diagnostic{{Message: "no \x1b[31mescapes", Severity: "Hint"}}},
	}
	st, _ := json.Marshal(map[string]any{"files": files})
	f.item("T1", state.ItemAPISystem, map[string]any{"kind": IDEDiagnosticsKind, "text": ide.NewDiagnosticsNote(files), "state": string(st)})
	f.item("T1", state.ItemAPISystem, map[string]any{"kind": "environment", "text": "HIDDEN-NOTICE", "state": "x"})
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 120, 20, opts())
	if !strings.Contains(scr, "  Found 3 new diagnostic issues in 2 files (ctrl+o to expand)") || strings.Contains(scr, "undefined: y") || strings.Contains(scr, "HIDDEN-NOTICE") {
		t.Fatalf("row:\n%s", scr)
	}
	o := opts()
	o.Detailed = true
	scr = screenText(m, f.s, 120, 30, o)
	for _, want := range []string{
		"  /w/src/a.go (file://):",
		"    ✘ [Line 3:9] undefined: y [UndeclaredName] (compiler)",
		"    ⚠ [Line 10:1] unused",
		"  /w/b.ts (claude_fs_right):",
		"    ★ [Line 1:1] no ",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("detailed transcript lacks %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "ctrl+o to expand") || strings.Contains(scr, "\x1b[31m") || strings.Contains(scr, "HIDDEN-NOTICE") {
		t.Fatalf("detailed transcript:\n%s", scr)
	}

	// One problem in one file.
	m = New()
	f = newFx(t).withModel(m)
	f.startTurn("T1", "edit")
	st, _ = json.Marshal(map[string]any{"files": files[1:]})
	f.item("T1", state.ItemAPISystem, map[string]any{"kind": IDEDiagnosticsKind, "text": "x", "state": string(st)})
	f.finish("T1", state.TurnCompleted, "")
	if scr := screenText(m, f.s, 120, 20, opts()); !strings.Contains(scr, "  Found 1 new diagnostic issue in 1 file (ctrl+o to expand)") {
		t.Fatalf("singular row:\n%s", scr)
	}
}
