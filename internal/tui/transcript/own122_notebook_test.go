package transcript

import (
	"strings"
	"testing"
	"time"
)

// Claude Code 2.1.358's detailed view of a NotebookEdit call (live,
// OWN-122): the path as given, the cell, the first 30 characters of the
// new source and "…", the cell type when named and the edit mode
// ("replace" when not named). sxh kept the brief header.
func TestNotebookEditDetailedHeader(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "NotebookEdit", map[string]any{"notebook_path": "/w/n.ipynb", "cell_id": "c1", "new_source": "print(1)"})
	f.result("T1", "c1", "File has not been read yet. Read it first before writing to it.", true)
	f.call("T1", "c2", "NotebookEdit", map[string]any{"notebook_path": "/w/n.ipynb", "new_source": "0123456789012345678901234567890123456789", "edit_mode": "insert", "cell_type": "markdown"})
	f.result("T1", "c2", "File has not been read yet. Read it first before writing to it.", true)
	o := opts()
	o.Detailed = true
	m.Bottom()
	d := strings.Join(strip(m.View(f.s, 120, 24, o)), "\n")
	for _, want := range []string{
		"● Edit Notebook(/w/n.ipynb@c1, content: print(1)…, edit_mode: replace)\n",
		"● Edit Notebook(/w/n.ipynb, content: 012345678901234567890123456789…, cell_type: markdown, edit_mode: insert)\n",
		"Error: File has not been read yet. Read it first before writing to it.",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("detailed view lacks %q:\n%s", want, d)
		}
	}
	if got := bottomText(m, f, 120, 24); !strings.Contains(got, "● Edit Notebook(/w/n.ipynb@c1)\n") {
		t.Errorf("brief view:\n%s", got)
	}
}
