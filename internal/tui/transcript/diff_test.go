package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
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

func TestEditDiffLayoutAndStartSeam(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "edit_file", map[string]any{
		"path": "calc.py", "old_string": "    return a * b\n\n\ndef div(a, b):",
		"new_string": "    return a * b\n\n\ndef mod(a, b):\n    return a % b\n\n\ndef div(a, b):",
	}, "edited calc.py", false)
	view := func() string { return strings.Join(strip(m.View(f.s, 80, 24, opts())), "\n") }
	want := "● Update(calc.py)\n" +
		"  ⎿  Added 4 lines\n" +
		"      13      return a * b\n" +
		"      14\n" +
		"      15\n" +
		"      16 +def mod(a, b):\n" +
		"      17 +    return a % b\n" +
		"      18 +\n" +
		"      19 +\n" +
		"      20  def div(a, b):"
	saved := EditLineStart
	t.Cleanup(func() { EditLineStart = saved })
	EditLineStart = func(call, result *state.Item, c RenderCtx) int { return 13 }
	m.Bottom()
	m.cache = map[string]*cacheEntry{} // the seam is not part of the cache key
	if got := view(); !strings.Contains(got, want) {
		t.Errorf("edit diff with real start line:\n%s\nwant:\n%s", got, want)
	}
}

func TestEditErrorShowsError(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "edit_file", map[string]any{"path": "a.go", "old_string": "x", "new_string": "y"},
		"old_string not found in a.go", true)
	got := strings.Join(strip(m.View(f.s, 80, 24, opts())), "\n")
	if !strings.Contains(got, "● Update(a.go)\n  ⎿  Error: old_string not found in a.go") || strings.Contains(got, "Added") {
		t.Errorf("an edit error shows the error, not the diff:\n%s", got)
	}
}

func TestWriteBodyTruncates(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "write_file", map[string]any{"path": "n.txt", "content": numbers(14)}, "wrote", false)
	got := strings.Join(strip(m.View(f.s, 80, 24, opts())), "\n")
	for _, want := range []string{"  ⎿  Wrote 14 lines to n.txt\n       1 1\n", "      10 10\n     … +4 lines (ctrl+o to expand)"} {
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
