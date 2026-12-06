package transcript

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TOOL-20, TOOL-23, TOOL-25: read_file, search_files and notebook_edit
// rows read as Claude Code's Read, Glob and NotebookEdit rows.
func TestReadGlobNotebookRows(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "look")
	f.call("T1", "r1", "read_file", map[string]any{"path": "shot.png"})
	f.item("T1", state.ItemToolResult, map[string]any{"call_id": "r1", "output": "Read image (3KB)", "read": map[string]any{"type": "image", "size": 3072}})
	f.call("T1", "r2", "read_file", map[string]any{"path": "nb.ipynb"})
	f.item("T1", state.ItemToolResult, map[string]any{"call_id": "r2", "output": "<cell id=\"a\">x</cell>", "read": map[string]any{"type": "notebook", "cells": 4}})
	f.call("T1", "r3", "read_file", map[string]any{"path": "doc.pdf", "pages": "1-3"})
	f.item("T1", state.ItemToolResult, map[string]any{"call_id": "r3", "output": "PDF pages", "read": map[string]any{"type": "pdf_pages", "pages": 3, "size": 1258291}})
	f.call("T1", "r4", "read_file", map[string]any{"path": "a.go"})
	f.item("T1", state.ItemToolResult, map[string]any{"call_id": "r4", "output": "1\tpackage a\n2\t\n\n<system-reminder>x</system-reminder>", "read": map[string]any{"type": "text", "lines": 2}})
	f.runTool("T1", "g1", "search_files", map[string]any{"pattern": "**/*.go", "path": "src"}, "src/a.go\nsrc/b.go\n(Showing 2 of 9 matching files; 7 more are not listed. Narrow the pattern or path to see the rest.)", false)
	f.runTool("T1", "n1", "notebook_edit", map[string]any{"notebook_path": "nb.ipynb", "cell_id": "c1", "new_source": "print(1)\nprint(2)"}, "Updated cell c1 with print(1)\nprint(2)", false)
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	o.Detailed = true
	scr := screenText(m, f.s, 100, 60, o)
	for _, want := range []string{
		"⎿  Read image (3KB)", "⎿  Read 4 cells", "⎿  Read 3 pages (1.2MB)", "⎿  Read 2 lines",
		`● Search(pattern: "**/*.go", path: "src")`, "⎿  Found 2 files",
		"● Edit Notebook(nb.ipynb@c1)", "⎿  Updated cell c1:", "       print(2)",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
}

func TestCCBytes(t *testing.T) {
	for n, want := range map[int64]string{12: "12 bytes", 1024: "1KB", 1536: "1.5KB", 3 << 20: "3MB"} {
		if got := ccBytes(n); got != want {
			t.Fatalf("ccBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
