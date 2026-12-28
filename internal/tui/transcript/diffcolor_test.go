package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func diffCtx(t *testing.T, name string, w int) RenderCtx {
	t.Helper()
	th, ok := theme.Builtin(name)
	if !ok {
		t.Fatalf("no theme %q", name)
	}
	return RenderCtx{W: w, O: Options{Theme: th, Glyphs: term.Unicode}}
}

// A diff row as Claude Code 2.1.358 draws it: five columns of indent,
// the number, the marker, the code; a long line wraps with the marker
// again and no number; changed rows are padded to the screen less 12.
func TestDiffLineWrapsAndPads(t *testing.T) {
	c := diffCtx(t, "dark", 40) // rows of 28: gutter 4, marker, 23 of code
	long := strings.Repeat("abcdefghij", 3)
	rows := diffLine('+', 7, 2, long, nil, nil, c)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %q", len(rows), rows)
	}
	want := []string{
		"     " + "  7 +" + long[:23],
		"     " + "    +" + long[23:] + strings.Repeat(" ", 23-7),
	}
	for i, r := range rows {
		if got := ansi.Strip(r); got != want[i] {
			t.Errorf("row %d = %q, want %q", i, got, want[i])
		}
	}
	// A short changed row is padded with its band, an unchanged one is not.
	if got := ansi.Strip(diffLine('-', 3, 2, "x", nil, nil, c)[0]); got != "       3 -x"+strings.Repeat(" ", 22) {
		t.Errorf("removed row = %q", got)
	}
	if got := ansi.Strip(diffLine(' ', 3, 2, "x", nil, nil, c)[0]); got != "       3  x" {
		t.Errorf("context row = %q", got)
	}
	// A written file's line has no marker column.
	if got := ansi.Strip(diffLine(0, 3, 2, "x", nil, nil, c)[0]); got != "       3 x" {
		t.Errorf("written row = %q", got)
	}
}

// The colours of the dark theme's rows (live, 256 colours): "+" 114 on
// 22, "-" 174 on 52, text 231, a changed word 231 on 28, a dim gutter
// on unchanged lines.
func TestDiffLineColours(t *testing.T) {
	c := diffCtx(t, "dark", 60)
	add := diffLine('+', 1, 1, "a bb c", nil, [][2]int{{2, 4}}, c)[0]
	for _, want := range []string{"\x1b[38;5;114;48;5;22m 1 +", "\x1b[38;5;231;48;5;22ma ", "\x1b[38;5;231;48;5;28mbb"} {
		if !strings.Contains(add, want) {
			t.Errorf("added row lacks %q:\n%q", want, add)
		}
	}
	del := diffLine('-', 1, 1, "a", nil, nil, c)[0]
	for _, want := range []string{"\x1b[38;5;174;48;5;52m 1 -", "\x1b[38;5;231;48;5;52ma"} {
		if !strings.Contains(del, want) {
			t.Errorf("removed row lacks %q:\n%q", want, del)
		}
	}
	if ctx := diffLine(' ', 1, 1, "a", nil, nil, c)[0]; !strings.Contains(ctx, "\x1b[2m 1  ") {
		t.Errorf("context gutter is not dim: %q", ctx)
	}
	// Light: 22 on 194, text 236; the ANSI theme has no band and dims
	// the removed text.
	l := diffLine('+', 1, 1, "a", nil, nil, diffCtx(t, "light", 60))[0]
	if !strings.Contains(l, "\x1b[38;5;22;48;5;194m 1 +") || !strings.Contains(l, "\x1b[38;5;236;48;5;194ma") {
		t.Errorf("light added row: %q", l)
	}
	a := diffLine('-', 1, 1, "a", nil, nil, diffCtx(t, "dark-ansi", 60))[0]
	if !strings.Contains(a, "\x1b[91m 1 -") || !strings.Contains(a, "\x1b[2;37ma") || strings.Contains(a, "48;") {
		t.Errorf("ansi removed row: %q", a)
	}
}

// The syntax theme of a diff (Monokai Extended on dark): declaring
// keyword 81, declared name 148, parameters 208, type 148, keyword 204
// (218 on the added band), number 141 (189), string 186, comment 246
// (251); removed lines are not highlighted.
func TestDiffSyntaxPalette(t *testing.T) {
	c := diffCtx(t, "dark", 100)
	src := []string{
		"func helper(c *Config, n int) (string, error) {",
		"\tif n > 2 { // why",
		"\t\treturn \"x\", nil",
	}
	hi, ok := hunkSpans(src, "x.go", c.O.Theme)
	if !ok {
		t.Fatal("no highlighting for go")
	}
	ctx := diffLine(' ', 1, 1, src[0], hi[0], nil, c)[0]
	for _, want := range []string{"\x1b[38;5;81mfunc", "\x1b[38;5;148mhelper", "\x1b[38;5;208m(c *Config, n ", "\x1b[38;5;148mint", "\x1b[38;5;148mstring"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("unchanged row lacks %q:\n%q", want, ctx)
		}
	}
	add := diffLine('+', 2, 1, src[1], hi[1], nil, c)[0]
	for _, want := range []string{"\x1b[38;5;218;48;5;22mif", "\x1b[38;5;189;48;5;22m2", "\x1b[38;5;251;48;5;22m// why"} {
		if !strings.Contains(add, want) {
			t.Errorf("added row lacks %q:\n%q", want, add)
		}
	}
	off := diffLine(' ', 3, 1, src[2], hi[2], nil, c)[0]
	for _, want := range []string{"\x1b[38;5;204mreturn", "\x1b[38;5;186m\"x\"", "\x1b[38;5;141mnil"} {
		if !strings.Contains(off, want) {
			t.Errorf("unchanged row lacks %q:\n%q", want, off)
		}
	}
	del := diffLine('-', 2, 1, src[1], hi[1], nil, c)[0]
	if strings.Contains(del, "38;5;204") || strings.Contains(del, "38;5;218") {
		t.Errorf("removed row is highlighted: %q", del)
	}
	// Python: the parentheses stay outside the parameters; a decorator
	// is a comment's colour.
	py, _ := hunkSpans([]string{"def method(self, a):", "@decorator"}, "x.py", c.O.Theme)
	row := diffLine(' ', 1, 1, "def method(self, a):", py[0], nil, c)[0]
	for _, want := range []string{"\x1b[38;5;81mdef", "\x1b[38;5;148mmethod", "\x1b[38;5;208mself, a"} {
		if !strings.Contains(row, want) {
			t.Errorf("python row lacks %q:\n%q", want, row)
		}
	}
	if row := diffLine(' ', 2, 1, "@decorator", py[1], nil, c)[0]; !strings.Contains(row, "\x1b[38;5;246m@decorator") {
		t.Errorf("decorator row: %q", row)
	}
}

// No word emphasis when more than 0.4 of the pair's characters changed.
func TestWordDiffThreshold(t *testing.T) {
	if a, b := wordDiff("line two", "line two with more words"); a != nil || b != nil {
		t.Errorf("emphasis on a mostly new line: %v %v", a, b)
	}
	a, b := wordDiff("    c.Count += i", "    c.Count += i * 2")
	if len(a) != 0 || len(b) != 1 || b[0] != [2]int{16, 20} {
		t.Errorf("ranges = %v %v, want none and [16 20]", a, b)
	}
}

// "Added 7 lines, removed 1 line": the counts in bold.
func TestDiffSummaryBold(t *testing.T) {
	got := sline(diffSummary(7, 1)).render(theme.Spec{})
	if want := "Added \x1b[1m7\x1b[m lines, removed \x1b[1m1\x1b[m line"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if got := sline(diffSummary(0, 2)).plain(); got != "Removed 2 lines" {
		t.Errorf("summary = %q", got)
	}
}

// A Write over an existing file is drawn as an edit: the summary and the
// diff, not "Wrote N lines" and the text.
func TestWriteOverShowsDiff(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Write", map[string]any{"path": "w.txt", "content": "one\n2\nthree\nfour\n"})
	f.resultWith("T1", "c1", "The file w.txt has been updated successfully.", false,
		editData("w.txt", hunk(1, 1, []string{"one", "two", "three"}, []string{"one", "2", "three", "four"})))
	got := bottomText(m, f, 80, 24)
	want := "● Write(w.txt)\n" +
		"  ⎿ \u00a0Added 2 lines, removed 1 line\n" +
		"      1  one\n" +
		"      2 -two\n" +
		"      2 +2\n" +
		"      3  three\n" +
		"      4 +four\n"
	if !strings.Contains(got+"\n", want) {
		t.Errorf("write over a file:\n%s\nwant:\n%s", got, want)
	}
	// A new file: the count and the name in bold, the lines numbered.
	f.call("T1", "c2", "Write", map[string]any{"path": "n.txt", "content": "a\nb\n"})
	f.result("T1", "c2", "File created successfully at: n.txt", false)
	got = bottomText(m, f, 80, 24)
	if !strings.Contains(got+"\n", "  ⎿ \u00a0Wrote 2 lines to n.txt\n      1 a\n      2 b\n") {
		t.Errorf("new file:\n%s", got)
	}
	m.Bottom()
	if raw := strings.Join(m.View(f.s, 80, 24, opts()), "\n"); !strings.Contains(raw, "Wrote \x1b[1m2\x1b[m lines to \x1b[1mn.txt\x1b[m") {
		t.Errorf("the count and the name are not bold:\n%q", raw)
	}
}

// Markdown as Claude Code 2.1.358 draws it: a list inside a list is
// lettered, one inside that has roman numerals; a link without OSC 8
// support is "text (url)" in the text's own style; a fence without a
// language has the colour of inline code; a long line of code breaks at
// a word; a comment is green and upright, a Go function's name plain.
func TestMarkdownAs358(t *testing.T) {
	th := theme.Default()
	render := func(src string, w int) (string, string) {
		rows := renderMarkdown(src, w, th, term.Unicode, mdOpts{})
		var plain, raw []string
		for _, r := range rows {
			plain = append(plain, strings.TrimRight(r.plain(), " "))
			raw = append(raw, r.render(theme.Spec{}))
		}
		return strings.Join(plain, "\n"), strings.Join(raw, "\n")
	}
	plain, _ := render("1. one\n   1. sub one\n   2. sub two\n      1. deep\n      2. deeper\n2. two\n", 60)
	if want := "1. one\n   a. sub one\n   b. sub two\n      i. deep\n      ii. deeper\n2. two"; plain != want {
		t.Errorf("nested ordered list:\n%s\nwant:\n%s", plain, want)
	}
	plain, raw := render("See [the docs](https://example.com/d) and <https://example.org>, or https://example.net.", 100)
	if !strings.Contains(raw, "\x1b]8;;https://example.net\x07https://example.net\x1b]8;;\x07.") &&
		!strings.Contains(raw, "\x1b]8;;https://example.net\x1b\\https://example.net\x1b]8;;\x1b\\.") {
		t.Errorf("a URL written out is not a link: %q", raw)
	}
	if plain != "See the docs (https://example.com/d) and https://example.org, or https://example.net." {
		t.Errorf("links: %q", plain)
	}
	if strings.Contains(raw, "\x1b[4") || strings.Contains(raw, "94m") {
		t.Errorf("a link without OSC 8 support is styled: %q", raw)
	}
	if !strings.Contains(raw, "\x1b]8;;https://example.com/d\x07https://example.com/d\x1b]8;;\x07") &&
		!strings.Contains(raw, "\x1b]8;;https://example.com/d\x1b\\https://example.com/d\x1b]8;;\x1b\\") {
		t.Errorf("the url is not a link: %q", raw)
	}
	_, raw = render("```\nplain block\n```\n", 60)
	if !strings.Contains(raw, "\x1b[38;5;153mplain block") {
		t.Errorf("a fence with no language: %q", raw)
	}
	plain, _ = render("```js\nconst veryLongName = someFunction(argumentOne, argumentTwo, argumentThree);\n```\n", 50)
	if want := "const veryLongName = someFunction(argumentOne,\nargumentTwo, argumentThree);"; plain != want {
		t.Errorf("wrapped code:\n%s\nwant:\n%s", plain, want)
	}
	_, raw = render("```go\n// note\nfunc main() {\n\tfmt.Println(1)\n}\n```\n", 60)
	if !strings.Contains(raw, "\x1b[32m// note\x1b[m") || !strings.Contains(raw, "\x1b[94mfunc\x1b[m main() {") || strings.Contains(raw, "\x1b[33m") {
		t.Errorf("go block: %q", raw)
	}
	_, raw = render("```js\nx = someFunction(1)\n```\n", 60)
	if !strings.Contains(raw, "\x1b[33msomeFunction\x1b[m(") {
		t.Errorf("js call: %q", raw)
	}
	_, raw = render("```json\n{\"a\": 1}\n```\n", 60)
	if !strings.Contains(raw, "\x1b[36m\"a\"\x1b[m") {
		t.Errorf("json key: %q", raw)
	}
	_, raw = render("```diff\n-old\n+new\n```\n", 60)
	if !strings.Contains(raw, "\x1b[31m-old") || !strings.Contains(raw, "\x1b[32m+new") {
		t.Errorf("diff fence: %q", raw)
	}
}

// A NotebookEdit that failed reads "Couldn't edit notebook"; the
// detailed view keeps the error.
func TestNotebookEditFailure(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "NotebookEdit", map[string]any{"notebook_path": "n.ipynb", "cell_id": "c0", "new_source": "x = 1"})
	f.result("T1", "c1", "File has not been read yet. Read it first before writing to it.", true)
	got := bottomText(m, f, 80, 24)
	if !strings.Contains(got, "  ⎿ \u00a0Couldn't edit notebook") || strings.Contains(got, "File has not been read") {
		t.Errorf("failed notebook edit:\n%s", got)
	}
	o := opts()
	o.Detailed = true
	m.Bottom()
	if d := strings.Join(strip(m.View(f.s, 80, 24, o)), "\n"); !strings.Contains(d, "File has not been read yet") {
		t.Errorf("detailed view:\n%s", d)
	}
}

// The tabs a line starts with are two columns each in a diff and in a
// written file's lines.
func TestDiffLeadingTabs(t *testing.T) {
	if got := LeadingTabs("\t\tx\ty"); got != "    x\ty" {
		t.Errorf("LeadingTabs = %q", got)
	}
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Write", map[string]any{"path": "n.go", "content": "func f() {\n\treturn\n}\n"})
	f.result("T1", "c1", "File created successfully at: n.go", false)
	if got := bottomText(m, f, 80, 24); !strings.Contains(got, "      2   return\n") {
		t.Errorf("written file:\n%s", got)
	}
}
