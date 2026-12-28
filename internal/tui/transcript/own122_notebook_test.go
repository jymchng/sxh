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

// Claude Code 2.1.358 (live): a finished group shows two lines of a
// command that did not run, "…" after the second; sxh showed five.
func TestUnrunHintKeepsTwoLines(t *testing.T) {
	g := groupState{unrunHint: []string{"$ touch a.txt", "touch b.txt", "touch c.txt", "touch d.txt"}}
	o := opts()
	rows := g.unrunRows(RenderCtx{W: 80, O: o})
	var got []string
	for _, r := range rows {
		got = append(got, strings.TrimRight(r.plain(), " "))
	}
	want := []string{"  ⎿ \u00a0$ touch a.txt", "     touch b.txt…"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows %q, want %q", got, want)
	}
	g.unrunHint = g.unrunHint[:2]
	if rows := g.unrunRows(RenderCtx{W: 80, O: o}); len(rows) != 2 || strings.Contains(rows[1].plain(), "…") {
		t.Errorf("two lines stay as they are: %v", rows)
	}
}

// Claude Code 2.1.358 (live, 100 columns, a reply's paragraphs): the
// line after an exactly full line holds one cell less. sxh filled it.
func TestWrapAfterAFullLine(t *testing.T) {
	l1 := strings.Repeat("aaaa ", 18) + "bbbbbbbb" // 98 cells
	plainLines := func(text string) []string {
		var out []string
		for _, l := range wrapSpans([]span{plainSpan(text)}, 98, 98) {
			out = append(out, l.plain())
		}
		return out
	}
	// 97 cells fit under the full line.
	l2 := strings.Repeat("cccc ", 18) + "ddddddd"
	if got := plainLines(l1 + " " + l2 + " eeee eeee"); len(got) != 3 || got[1] != l2 || got[2] != "eeee eeee" {
		t.Errorf("97 cells: %q", got)
	}
	// 98 do not: the last word goes down.
	if got := plainLines(l1 + " " + l2 + "d eeee eeee"); len(got) != 3 || got[1] != strings.TrimSpace(strings.Repeat("cccc ", 18)) || got[2] != "dddddddd eeee eeee" {
		t.Errorf("98 cells: %q", got)
	}
	// A line that is not full leaves the next one all its cells.
	short := strings.Repeat("aaaa ", 18) + "bbbbbbb" // 97 cells
	if got := plainLines(short + " " + l2 + "d eeee"); len(got) != 3 || got[1] != l2+"d" {
		t.Errorf("after a shorter line: %q", got)
	}
}
