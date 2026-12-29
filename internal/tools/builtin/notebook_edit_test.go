package builtin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// TOOL-25: NotebookEdit is Claude Code's NotebookEdit: it needs a read
// of the notebook, replaces, inserts and deletes cells with its texts,
// and writes the notebook back as JSON.stringify(nb, null, 1).
func TestNotebookEditLikeClaudeCode(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_nb")
	p := putFile(t, ws.Root(), "nb.ipynb", []byte(testNotebook))
	putFile(t, ws.Root(), "short.txt", []byte("a\n"))

	edit := func(in map[string]any) (string, bool) {
		before, _ := os.ReadFile(p)
		res := call("NotebookEdit", in)
		if !res.IsError {
			// HEAD-44: the file's text before and after, for print
			// mode's original_file and updated_file.
			after, _ := os.ReadFile(p)
			nb, _ := res.Data["notebook"].(map[string]any)
			if nb["original_file"] != string(before) || nb["updated_file"] != string(after) || string(before) == string(after) {
				t.Errorf("%v: original_file and updated_file are not the file's texts", in)
			}
		}
		return res.Output, res.IsError
	}
	// Not read yet.
	if out, isErr := edit(map[string]any{"path": "nb.ipynb", "cell_id": "c1", "new_source": "x"}); !isErr || out != tools.ToolUseError(errNotRead) {
		t.Fatalf("unread: %q", out)
	}
	if res := call("Read", map[string]any{"path": "nb.ipynb"}); res.IsError {
		t.Fatal(res.Output)
	}
	cases := []struct {
		in    map[string]any
		out   string
		isErr bool
	}{
		{map[string]any{"path": "nb.ipynb", "cell_id": "c1", "new_source": "print(1)"}, "Updated cell c1 with print(1)", false},
		{map[string]any{"path": "nb.ipynb", "edit_mode": "insert", "cell_id": "m1", "new_source": "x=2"}, "Cell type is required when using edit_mode=insert.", true},
		{map[string]any{"path": "nb.ipynb", "cell_id": "zzz", "new_source": "q"}, `Cell with ID "zzz" not found in notebook.`, true},
		{map[string]any{"path": "nb.ipynb", "cell_id": "cell-9", "new_source": "q"}, "Cell with index 9 does not exist in notebook.", true},
		{map[string]any{"path": "nb.ipynb", "new_source": "q"}, "Cell ID must be specified when not inserting a new cell.", true},
		{map[string]any{"path": "short.txt", "cell_id": "a", "new_source": "q"}, "File must be a Jupyter notebook (.ipynb file). For editing other file types, use the FileEdit tool.", true},
		{map[string]any{"path": "nb.ipynb", "edit_mode": "delete", "cell_id": "cell-0", "new_source": ""}, "Deleted cell cell-0", false},
		{map[string]any{"notebook_path": "nb.ipynb", "edit_mode": "insert", "cell_type": "markdown", "new_source": "# top"}, "", false},
	}
	for _, c := range cases {
		out, isErr := edit(c.in)
		if c.out == "" {
			if isErr || !strings.HasPrefix(out, "Inserted cell ") || !strings.HasSuffix(out, " with # top") {
				t.Fatalf("%v: %q", c.in, out)
			}
			continue
		}
		want := c.out
		if c.isErr {
			// Refused by its validation, before it ran: Claude Code's
			// <tool_use_error> tags.
			want = tools.ToolUseError(c.out)
		}
		if out != want || isErr != c.isErr {
			t.Fatalf("%v:\n got %q (err %v)\nwant %q", c.in, out, isErr, c.out)
		}
	}
	data, _ := os.ReadFile(p)
	got := string(data)
	// The new markdown cell is first (8 hex digit id), the code cell was
	// replaced (outputs cleared), the markdown cell deleted; keys keep
	// their order, one-space indent, the final newline kept.
	id := got[strings.Index(got, `"id": "`)+7:][:8]
	want := `{
 "cells": [
  {
   "cell_type": "markdown",
   "id": "` + id + `",
   "source": "# top",
   "metadata": {}
  },
  {
   "cell_type": "code",
   "id": "c1",
   "execution_count": null,
   "metadata": {},
   "outputs": [],
   "source": "print(1)"
  }
 ],
 "metadata": {
  "language_info": {
   "name": "python"
  }
 },
 "nbformat": 4,
 "nbformat_minor": 5
}
`
	if got != want {
		t.Fatalf("notebook:\n%s\nwant\n%s", got, want)
	}
	// Edit refuses a notebook.
	if res := call("Edit", map[string]any{"path": "nb.ipynb", "old_string": "top", "new_string": "T"}); !res.IsError || res.Output != tools.ToolUseError(errEditNotebook) {
		t.Fatalf("Edit: %+v", res)
	}
	// Changed on disk since the read.
	touchLater(t, p)
	if out, isErr := edit(map[string]any{"path": "nb.ipynb", "cell_id": "c1", "new_source": "y"}); !isErr || out != tools.ToolUseError(errModifiedSinceRead) {
		t.Fatalf("stale: %q", out)
	}
	// Markdown from code drops outputs and execution_count.
	call("Read", map[string]any{"path": "nb.ipynb"})
	if out, isErr := edit(map[string]any{"path": "nb.ipynb", "cell_id": "c1", "cell_type": "markdown", "new_source": "md"}); isErr {
		t.Fatal(out)
	}
	data, _ = os.ReadFile(p)
	if strings.Contains(string(data), "outputs") || strings.Contains(string(data), "execution_count") {
		t.Fatalf("markdown cell kept code keys:\n%s", data)
	}
}

// Notebooks without cell ids (nbformat < 4.5) get none on insert.
func TestNotebookEditOldFormat(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_nb_old")
	nb := `{"cells": [{"cell_type": "code", "metadata": {}, "source": ["a = 1\n"], "outputs": [], "execution_count": 3}], "metadata": {}, "nbformat": 4, "nbformat_minor": 2}`
	p := putFile(t, ws.Root(), "old.ipynb", []byte(nb))
	call("Read", map[string]any{"path": filepath.Base(p)})
	res := call("NotebookEdit", map[string]any{"path": "old.ipynb", "edit_mode": "insert", "cell_id": "cell-0", "cell_type": "code", "new_source": "b = 2"})
	if res.IsError || res.Output != "Inserted a new cell with b = 2" {
		t.Fatalf("insert: %+v", res)
	}
	res = call("NotebookEdit", map[string]any{"path": "old.ipynb", "cell_id": "cell-1", "new_source": "c = 3"})
	if res.IsError || res.Output != "Updated cell cell-1 with c = 3" {
		t.Fatalf("replace by index: %+v", res)
	}
	data, _ := os.ReadFile(p)
	if strings.Contains(string(data), `"id"`) || !strings.Contains(string(data), `"source": "c = 3"`) || strings.HasSuffix(string(data), "\n") {
		t.Fatalf("old notebook:\n%s", data)
	}
}

// D347-21 (Claude Code 2.1.347): in a notebook without cell ids, an
// insert or delete with cells after it says that their positional ids
// changed, and an edit by a positional id before the next Read is
// refused instead of changing the wrong cell.
func TestNotebookEditRenumberedCells(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_nb_renum")
	nb := `{"cells": [{"cell_type": "code", "metadata": {}, "source": ["a = 1\n"], "outputs": [], "execution_count": 1}, {"cell_type": "code", "metadata": {}, "source": ["b = 1\n"], "outputs": [], "execution_count": 2}, {"cell_type": "code", "metadata": {}, "source": ["c = 1\n"], "outputs": [], "execution_count": 3}], "metadata": {}, "nbformat": 4, "nbformat_minor": 2}`
	putFile(t, ws.Root(), "r.ipynb", []byte(nb))
	call("Read", map[string]any{"path": "r.ipynb"})
	res := call("NotebookEdit", map[string]any{"path": "r.ipynb", "edit_mode": "insert", "cell_id": "cell-0", "cell_type": "code", "new_source": "x = 0"})
	if res.IsError || res.Output != "Inserted a new cell with x = 0"+noteRenumbered {
		t.Fatalf("insert: %+v", res)
	}
	res = call("NotebookEdit", map[string]any{"path": "r.ipynb", "cell_id": "cell-2", "new_source": "q"})
	if !res.IsError || res.Output != tools.ToolUseError(fmt.Sprintf(errNotebookRenumbered, "cell-2")) {
		t.Fatalf("stale positional edit: %+v", res)
	}
	call("Read", map[string]any{"path": "r.ipynb"})
	res = call("NotebookEdit", map[string]any{"path": "r.ipynb", "cell_id": "cell-3", "new_source": "c = 2"})
	if res.IsError || res.Output != "Updated cell cell-3 with c = 2" {
		t.Fatalf("after a Read: %+v", res)
	}
	res = call("NotebookEdit", map[string]any{"path": "r.ipynb", "edit_mode": "delete", "cell_id": "cell-0", "new_source": ""})
	if res.IsError || res.Output != "Deleted cell cell-0"+noteRenumbered {
		t.Fatalf("delete: %+v", res)
	}
	// The last cell: none after it, no note.
	call("Read", map[string]any{"path": "r.ipynb"})
	res = call("NotebookEdit", map[string]any{"path": "r.ipynb", "edit_mode": "delete", "cell_id": "cell-2", "new_source": ""})
	if res.IsError || res.Output != "Deleted cell cell-2" {
		t.Fatalf("delete last: %+v", res)
	}
}
