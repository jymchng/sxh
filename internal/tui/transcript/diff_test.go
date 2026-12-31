package transcript

import (
	"strings"
	"testing"
	"time"
)

func opsString(ops []diffOp) string {
	var b strings.Builder
	for _, op := range ops {
		b.WriteByte(op.kind)
		b.WriteString(op.text)
		b.WriteByte('|')
	}
	return b.String()
}

func TestLineDiff(t *testing.T) {
	cases := []struct{ a, b, want string }{
		{"a\nb\nc", "a\nx\nc", " a|-b|+x| c|"},
		{"a\nc", "a\nb\nc", " a|+b| c|"},
		{"a\nb\nc", "a\nc", " a|-b| c|"},
		{"", "x\ny", "+x|+y|"},
		{"x\ny", "", "-x|-y|"},
		{"same", "same", " same|"},
		{"a\nb\nc\nd", "b\nX\nd\ne", "-a| b|-c|+X| d|+e|"},
	}
	for _, c := range cases {
		if got := opsString(lineDiff(splitLines(c.a), splitLines(c.b))); got != c.want {
			t.Errorf("diff(%q, %q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
}

func TestLineDiffNumbers(t *testing.T) {
	ops := lineDiff([]string{"a", "b", "c"}, []string{"a", "x", "y", "c"})
	got := ""
	for _, op := range ops {
		got += string(op.kind) + itoa(op.oldN) + "/" + itoa(op.newN) + " "
	}
	if want := " 0/0 -1/-1 +-1/1 +-1/2  2/3 "; got != want {
		t.Errorf("line indexes %q, want %q", got, want)
	}
}

func TestWordDiff(t *testing.T) {
	ra, rb := wordDiff("# toybox", "# toybox demo")
	if len(ra) != 0 || len(rb) != 1 || "# toybox demo"[rb[0][0]:rb[0][1]] != " demo" {
		t.Errorf("word ranges: %v %v", ra, rb)
	}
	ra, rb = wordDiff("return a * b", "return a % b")
	if len(ra) != 1 || "return a * b"[ra[0][0]:ra[0][1]] != "*" || len(rb) != 1 {
		t.Errorf("changed operator: %v %v", ra, rb)
	}
	if ra, rb = wordDiff("completely different", "nothing alike here"); ra != nil || rb != nil {
		t.Errorf("rewritten lines get no word emphasis: %v %v", ra, rb)
	}
}

func TestEditErrorShowsError(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "Edit", map[string]any{"path": "a.go", "old_string": "x", "new_string": "y"},
		"old_string not found in a.go", true)
	got := strings.Join(strip(m.View(f.s, 80, 24, opts())), "\n")
	if !strings.Contains(got, "● Update(a.go)\n  ⎿ \u00a0Couldn't edit file") || strings.Contains(got, "Added") || strings.Contains(got, "not found in") {
		t.Errorf("a failed edit reads \"Couldn't edit file\":\n%s", got)
	}
	o := opts()
	o.Detailed = true
	if got := strings.Join(strip(m.View(f.s, 80, 24, o)), "\n"); !strings.Contains(got, "Error: old_string not found in a.go") {
		t.Errorf("the detailed view shows the error:\n%s", got)
	}
}

func TestWriteBodyTruncates(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "Write", map[string]any{"path": "n.txt", "content": numbers(14)}, "wrote", false)
	got := strings.Join(strip(m.View(f.s, 80, 24, opts())), "\n")
	for _, want := range []string{"  ⎿ \u00a0Wrote 14 lines to n.txt\n       1 1\n", "      10 10\n     … +4 lines\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	o := opts()
	o.Detailed = true
	if got := strings.Join(strip(m.View(f.s, 80, 24, o)), "\n"); !strings.Contains(got, "      14 14") || strings.Contains(got, "+4 lines") {
		t.Errorf("Detailed shows every written line:\n%s", got)
	}
}

// The detailed view names a written file by its whole path, the normal
// view by its path in the workspace (Claude Code 2.1.358, live, ctrl+o).
func TestWriteRowPathDetailed(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	ws := f.s.Info().WorkspacePath
	if ws == "" {
		t.Fatal("the fixture has no workspace")
	}
	f.runTool("T1", "c1", "Write", map[string]any{"file_path": ws + "/out.txt", "content": "one\ntwo\n"}, "wrote", false)
	if got := strings.Join(strip(m.View(f.s, 100, 24, opts())), "\n"); !strings.Contains(got, "Wrote 2 lines to out.txt\n") {
		t.Errorf("normal view:\n%s", got)
	}
	o := opts()
	o.Detailed = true
	if got := strings.Join(strip(m.View(f.s, 100, 24, o)), "\n"); !strings.Contains(got, "Wrote 2 lines to "+ws+"/out.txt\n") {
		t.Errorf("detailed view:\n%s", got)
	}
}

// Rows of 2.1.358 (live, OWN-139): an empty file, a file written over with
// what it held, and a long diff, which is not cut.
func TestWriteAndEditRows358(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "Write", map[string]any{"path": "e.txt", "content": ""}, "File created successfully at: e.txt", false)
	f.runTool("T1", "c2", "Write", map[string]any{"path": "s.txt", "content": "a\n"}, "The file s.txt has been updated successfully.", false)
	f.runTool("T1", "c3", "Edit", map[string]any{"path": "l.txt", "old_string": numbers(40), "new_string": strings.ReplaceAll(numbers(40), "\n", "x\n")}, "The file l.txt has been updated successfully.", false)
	got := strings.Join(strip(m.View(f.s, 80, 120, opts())), "\n")
	for _, want := range []string{
		"Wrote 0 lines to e.txt\n      1 (No content)\n",
		"● Write(s.txt)\n  ⎿ \u00a0\n\n",
		"      39 +39x ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// The detailed view of a Bash call (2.1.358, live, OWN-139): the command
// keeps its lines, tabs go to 8-column stops, carriage returns and
// backspaces are dropped, and the output leaves ten columns free.
func TestBashDetailedRows358(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "Bash", map[string]any{"command": "echo a\n\n\techo b"}, "\ta\tb\nab\rc\r\n"+strings.Repeat("z", 80)+"\n", false)
	o := opts()
	o.Detailed = true
	got := strings.Join(strip(m.View(f.s, 80, 30, o)), "\n")
	for _, want := range []string{
		"● Bash(echo a\n\n              echo b)\n",
		"  ⎿ \u00a0        a       b\n     abc\n     " + strings.Repeat("z", 70) + "\n     " + strings.Repeat("z", 10) + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}
