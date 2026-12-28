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

// Claude Code 2.1.358 (live, 80 columns, OWN-122), the detailed view:
// a call's header shows its whole argument, later rows under the
// bracket; a file's path is as the call gave it; output and error
// text break at words. sxh cut the header to two rows, made the path
// relative and cut the output's rows where the row ended.
func TestDetailedHeaderAndOutputRows(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	var words []string
	for i := 0; i < 40; i++ {
		words = append(words, "word"+string(rune('0'+i/10))+string(rune('0'+i%10)))
	}
	out := strings.Join(words, " ")
	f.call("T1", "c1", "Bash", map[string]any{"command": "echo " + out, "description": "Echo many words"})
	f.result("T1", "c1", out, false)
	f.call("T1", "c2", "Read", map[string]any{"file_path": "/elsewhere/a/file-that-is-missing.txt"})
	f.result("T1", "c2", "File does not exist. Note: your current working directory is /a/rather/long/working/directory.", true)
	o := opts()
	o.Detailed = true
	m.Bottom()
	d := strings.Join(strip(m.View(f.s, 80, 40, o)), "\n")
	for _, want := range []string{
		"● Bash(echo word00 word01 word02 word03 word04 word05 word06 word07 word08\n" +
			"      word09 word10 word11 word12 word13 word14 word15 word16 word17 word18\n" +
			"      word19 word20 word21 word22 word23 word24 word25 word26 word27 word28\n" +
			"      word29 word30 word31 word32 word33 word34 word35 word36 word37 word38\n" +
			"      word39)\n",
		"  ⎿ \u00a0word00 word01 word02 word03 word04 word05 word06 word07 word08 word09\n" +
			"     word10 word11 word12 word13 word14 word15 word16 word17 word18 word19\n",
		"● Read(/elsewhere/a/file-that-is-missing.txt)\n",
		"  ⎿ \u00a0Error: File does not exist. Note: your current working directory is\n     /a/rather/long/working/directory.\n",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("detailed view lacks\n%s\nin\n%s", want, d)
		}
	}
}
