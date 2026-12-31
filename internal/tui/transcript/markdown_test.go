package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func md(src string, w int) []string {
	return renderLines(renderMarkdown(term.Sanitize(src, term.Markdown), w, theme.Default(), term.Unicode, mdOpts{links: true}), theme.Spec{})
}

func mdPlain(src string, w int) string { return strings.Join(strip(md(src, w)), "\n") }

func TestMarkdownInlineStyles(t *testing.T) {
	out := strings.Join(md("**b** *i* ***bi*** ~~s~~ `c` [l](https://x.example)", 80), "\n")
	for _, want := range []string{
		"\x1b[1mb\x1b[m", "\x1b[3mi\x1b[m", "\x1b[1;3mbi\x1b[m", "~~s~~", "\x1b[38;5;153mc\x1b[m",
		ansi.SetHyperlink("https://x.example") + "\x1b[94ml\x1b[m" + ansi.ResetHyperlink(),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(ansi.Strip(out), "`") || strings.Contains(ansi.Strip(out), "**") {
		t.Errorf("markup characters left in %q", ansi.Strip(out))
	}
}

func TestMarkdownHeadingsQuoteListsRule(t *testing.T) {
	got := mdPlain("# One\n\n## Two\n\n> quoted **text**\n\n- a\n  - b\n    - c\n\n3. three\n4. four\n\n---\n\npara", 40)
	want := "One\n\nTwo\n\n▎ quoted text\n\n- a\n  - b\n    - c\n\n3. three\n4. four\n\n---\n\npara"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	styled := md("# One\n\n## Two\n\n> q", 40)
	if !strings.HasPrefix(styled[0], "\x1b[1;3;4m") || !strings.HasPrefix(styled[2], "\x1b[1m") {
		t.Errorf("heading styles: %q %q", styled[0], styled[2])
	}
	if !strings.Contains(styled[4], "\x1b[2m▎\x1b[m \x1b[3mq") {
		t.Errorf("quote bar and italic text: %q", styled[4])
	}
}

func TestMarkdownLinks(t *testing.T) {
	long := "https://x.example/" + strings.Repeat("a", 2100)
	cases := []struct {
		src  string
		link string // "" = no hyperlink expected
	}{
		{"[a](https://ok.example/p?q=1)", "https://ok.example/p?q=1"},
		{"[a](http://ok.example)", "http://ok.example"},
		{"<mailto:me@example.com>", "mailto:me@example.com"},
		{"<me@example.com>", "mailto:me@example.com"},
		{"[a](file:///tmp/x)", "file:///tmp/x"},
		{"[a](javascript:alert(1))", ""},
		{"[a](ftp://x.example)", ""},
		{"[a](relative/path.md)", ""},
		{"[a](" + long + ")", ""},
		{"[a](https://x.example/&#x202e;evil)", "https://x.example/&#x202e;evil"}, // an entity is text
		{"[a](https://x.example/\u202eevil)", "https://x.example/evil"},
	}
	for _, c := range cases {
		out := strings.Join(md(c.src, 200), "")
		has := strings.Contains(out, "\x1b]8;")
		if c.link == "" && has {
			t.Errorf("%q: unexpected hyperlink in %q", c.src, out)
		}
		if c.link != "" && !strings.Contains(out, ansi.SetHyperlink(c.link)) {
			t.Errorf("%q: want hyperlink %q in %q", c.src, c.link, out)
		}
	}
}

func TestMarkdownCodeBlocks(t *testing.T) {
	out := md("```python\ndef f(x):\n    return 1  # one\n```", 80)
	if len(out) != 2 || ansi.Strip(out[0]) != "def f(x):" || ansi.Strip(out[1]) != "    return 1  # one" {
		t.Fatalf("code block without fences, indentation kept: %q", strip(out))
	}
	if !strings.Contains(out[0], "\x1b[94mdef\x1b[m") || !strings.Contains(out[1], "\x1b[32m1\x1b[m") ||
		!strings.Contains(out[1], "\x1b[32m# one\x1b[m") {
		t.Errorf("chroma classes should map to the Code tokens: %q", out)
	}
	// An unknown language: its name on a dim row, the code plain.
	plain := md("```nosuchlang\nx = 1\n```", 80)
	if len(plain) != 2 || plain[0] != "\x1b[38;5;248mnosuchlang\x1b[m" || plain[1] != "x = 1" {
		t.Errorf("unknown language: %q", plain)
	}
	wrapped := strip(md("```\n"+strings.Repeat("x", 25)+"\n```", 10))
	if len(wrapped) != 3 || wrapped[0] != strings.Repeat("x", 10) || wrapped[2] != "xxxxx" {
		t.Errorf("code is hard-wrapped: %q", wrapped)
	}
}

// mdCols renders src for a terminal cols wide, as an assistant message's
// text (two cells narrower).
func mdCols(src string, cols int) string { return mdPlain(src, cols-2) }

const tableBranches = "| Branch | Commits | Latest work |\n|---|---|---|\n" +
	"| worktree-agent-worktree | 2 | enter_worktree and exit_worktree tools, with the session moving into the worktree and back |\n" +
	"| worktree-agent-toolsearch | 6 | built-in tools deferred behind ToolSearch, selected by name or by keyword search |\n" +
	"| b | 1 | x |"

// OWN-014 P10: a table wider than the terminal keeps its grid and wraps
// its cells, exactly as Claude Code 2.1.341 does (capture
// cc-2.1.341/tables/table-80.txt): each column keeps its longest word,
// the spare width goes to the column that lacks it, shorter cells sit in
// the middle of the row, the header is centred and not bold, and a line
// after an exactly full one starts with its space.
func TestMarkdownTableWrapsCellsInGrid(t *testing.T) {
	want := `┌───────────────────────────┬─────────┬────────────────────────────────────┐
│          Branch           │ Commits │            Latest work             │
├───────────────────────────┼─────────┼────────────────────────────────────┤
│                           │         │ enter_worktree and exit_worktree   │
│ worktree-agent-worktree   │ 2       │ tools, with the session moving     │
│                           │         │ into the worktree and back         │
├───────────────────────────┼─────────┼────────────────────────────────────┤
│                           │         │ built-in tools deferred behind     │
│ worktree-agent-toolsearch │ 6       │ ToolSearch, selected by name or by │
│                           │         │  keyword search                    │
├───────────────────────────┼─────────┼────────────────────────────────────┤
│ b                         │ 1       │ x                                  │
└───────────────────────────┴─────────┴────────────────────────────────────┘`
	if got := mdCols(tableBranches, 80); got != want {
		t.Errorf("80 columns:\n%s\nwant:\n%s", got, want)
	}
	// 120 columns (capture table-120.txt): two-line cells start on the
	// row's first line.
	want = `┌───────────────────────────┬─────────┬────────────────────────────────────────────────────────────────────────────┐
│          Branch           │ Commits │                                Latest work                                 │
├───────────────────────────┼─────────┼────────────────────────────────────────────────────────────────────────────┤
│ worktree-agent-worktree   │ 2       │ enter_worktree and exit_worktree tools, with the session moving into the   │
│                           │         │ worktree and back                                                          │
├───────────────────────────┼─────────┼────────────────────────────────────────────────────────────────────────────┤
│ worktree-agent-toolsearch │ 6       │ built-in tools deferred behind ToolSearch, selected by name or by keyword  │
│                           │         │ search                                                                     │
├───────────────────────────┼─────────┼────────────────────────────────────────────────────────────────────────────┤
│ b                         │ 1       │ x                                                                          │
└───────────────────────────┴─────────┴────────────────────────────────────────────────────────────────────────────┘`
	if got := mdCols(tableBranches, 120); got != want {
		t.Errorf("120 columns:\n%s\nwant:\n%s", got, want)
	}
	// The header is not bold in the grid.
	for _, l := range md(tableBranches, 78) {
		if strings.Contains(l, "Branch") && strings.Contains(l, "\x1b[1m") {
			t.Errorf("bold header: %q", l)
		}
	}
}

// A small table keeps its natural widths (at least 3 cells a column),
// with a rule after every row and the column alignment (capture
// tables/table-small.txt).
func TestMarkdownTableAlignment(t *testing.T) {
	want := `┌────────┬───────┬────────┐
│  Name  │ Right │ Centre │
├────────┼───────┼────────┤
│ a      │     1 │   x    │
├────────┼───────┼────────┤
│ bbbbbb │    22 │   yy   │
└────────┴───────┴────────┘`
	src := "| Name | Right | Centre |\n|:--|--:|:-:|\n| a | 1 | x |\n| bbbbbb | 22 | yy |"
	for _, cols := range []int{80, 40} {
		if got := mdCols(src, cols); got != want {
			t.Errorf("%d columns:\n%s\nwant:\n%s", cols, got, want)
		}
	}
	if got := mdCols("| a | b |\n|---|---|\n| 1 | 2 |", 80); !strings.HasPrefix(got, "┌─────┬─────┐\n│  a  │  b  │\n") {
		t.Errorf("columns are at least 3 cells wide:\n%s", got)
	}
}

// The narrow form (captures tables/table-40.txt, table-tall-120.txt): a
// table whose grid would be wider than the terminal less 4, or with a
// cell taller than 4 lines, is drawn as records: `Header: value` with
// the header bold, continuation lines indented by 2 and wrapped 2 short
// of the width, and a rule of at most 40 cells between records.
func TestMarkdownTableFallback(t *testing.T) {
	want := `Branch: worktree-agent-worktree
Commits: 2
Latest work: enter_worktree and
  exit_worktree tools, with the
  session moving into the worktree
  and back
────────────────────────────────────
Branch: worktree-agent-toolsearch
Commits: 6
Latest work: built-in tools deferred
  behind ToolSearch, selected by
  name or by keyword search
────────────────────────────────────
Branch: b
Commits: 1
Latest work: x`
	if got := mdCols(tableBranches, 40); got != want {
		t.Errorf("40 columns:\n%s\nwant:\n%s", got, want)
	}
	out := md(tableBranches, 38)
	if !strings.HasPrefix(out[0], "\x1b[1mBranch:\x1b[m worktree") {
		t.Errorf("record header not bold: %q", out[0])
	}
	// A cell of more than 4 lines: records, the rule 40 cells wide.
	long := "the session actor that moves a session into a worktree and back again when asked to, including the checks for running tasks and other sessions that are needed before removing it, and a few more words to make this cell really long so that it needs more than four lines even at one hundred and twenty columns wide, yes it does need them, more and more words follow here to be sure about it, and still more words, and more, and more, and more, and more words again"
	src := "| Path | Note |\n|---|---|\n| .claude/worktrees/agent-worktree/internal/application/worktree_session.go | " + long + " |\n| b | short |"
	want = `Path: .claude/worktrees/agent-worktree/internal/application/worktree_session.go
Note: the session actor that moves a session into a worktree and back again when asked to, including the checks for
  running tasks and other sessions that are needed before removing it, and a few more words to make this cell really
  long so that it needs more than four lines even at one hundred and twenty columns wide, yes it does need them,
  more and more words follow here to be sure about it, and still more words, and more, and more, and more, and more
  words again
────────────────────────────────────────
Path: b
Note: short`
	if got := mdCols(src, 120); got != want {
		t.Errorf("tall cell:\n%s\nwant:\n%s", got, want)
	}
	// Longest words that do not fit together break inside words, under
	// one cap (Claude Code 2.1.336: ".claude/worktrees/agent-wo" /
	// "rktree").
	hard := mdCols("| A | B |\n|---|---|\n| aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa | bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb |", 40)
	want = `┌────────────────┬────────────────┐
│       A        │       B        │
├────────────────┼────────────────┤
│ aaaaaaaaaaaaaa │ bbbbbbbbbbbbbb │
│ aaaaaaaaaaaaaa │ bbbbbbbbbbbbbb │
│ aa             │ bb             │
└────────────────┴────────────────┘`
	if hard != want {
		t.Errorf("hard-wrapped cells:\n%s\nwant:\n%s", hard, want)
	}
	// No line is wider than the width, however narrow.
	for _, w := range []int{1, 5, 12, 20, 33} {
		for _, l := range strip(md(tableBranches, w)) {
			if term.Width(l) > w {
				t.Errorf("width %d: %q is %d cells", w, l, term.Width(l))
			}
		}
	}
}

// At most 200 body rows are drawn; a row says how many are left out.
func TestMarkdownTableRowCap(t *testing.T) {
	var b strings.Builder
	b.WriteString("| n |\n|---|\n")
	for i := 0; i < 1500; i++ {
		b.WriteString("| x |\n")
	}
	out := strip(md(b.String(), 78))
	if got := out[len(out)-1]; got != "… 1,300 more rows not shown" {
		t.Errorf("last row = %q", got)
	}
	if n := strings.Count(strings.Join(out, "\n"), "│ x   │"); n != 200 {
		t.Errorf("%d rows drawn", n)
	}
}

func TestMarkdownRawHTMLAndEntitiesAreText(t *testing.T) {
	got := mdPlain("<div>\n<script>alert(1)</script>\n</div>\n\ninline <b>bold</b> &amp; &#27;[31m &rlm;x", 80)
	for _, want := range []string{"<div>", "<script>alert(1)</script>", "inline <b>bold</b> &amp; &#27;[31m &rlm;x"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.ContainsAny(strings.Join(md("&#27;[31m &#x9b; &rlm;", 80), ""), "\x1b\u009b‏") {
		t.Error("an entity decoded to a control or bidi character")
	}
	if img := mdPlain("![a cat](https://x/cat.png)", 80); img != "a cat (https://x/cat.png)" {
		t.Errorf("image: %q", img)
	}
}

func TestMarkdownStylesNeverCrossLines(t *testing.T) {
	src := "**bold text that runs long enough to wrap over several lines** and " +
		"[a link that also wraps around](https://x.example) then `code that wraps too`"
	for _, w := range []int{12, 20, 33} {
		for _, l := range md(src, w) {
			if openStyle(l) || (strings.Contains(l, "\x1b]8;") && !strings.HasSuffix(sgrTail(l), ansi.ResetHyperlink())) {
				t.Errorf("w=%d: style or link leaks past the line: %q", w, l)
			}
			if term.Width(l) > w {
				t.Errorf("w=%d: %d cells: %q", w, term.Width(l), l)
			}
		}
	}
}

// sgrTail drops trailing SGR resets so a line ending in a hyperlink close
// can be checked.
func sgrTail(l string) string {
	for strings.HasSuffix(l, "\x1b[m") {
		l = strings.TrimSuffix(l, "\x1b[m")
	}
	if i := strings.LastIndex(l, ansi.ResetHyperlink()); i >= 0 {
		return l[:i+len(ansi.ResetHyperlink())]
	}
	return l
}

func TestWrapCJKAndEmoji(t *testing.T) {
	lines := wrapSpans([]span{plainSpan("ab 日本語のテキスト 👩‍👩‍👧👩‍👩‍👧 end")}, 9, 9)
	var got []string
	for _, l := range lines {
		got = append(got, l.plain())
		if l.width() > 9 {
			t.Errorf("%q is %d cells", l.plain(), l.width())
		}
	}
	want := []string{"ab 日本語", "のテキス", "ト 👩‍👩‍👧👩‍👩‍👧", "end"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := wrapRanges("  indented words here", 12, 12); len(got) != 2 || got[0] != [2]int{0, 10} {
		t.Errorf("leading indentation is kept on the first line: %v", got)
	}
}

// REND-21: owner/repo#123 in prose links to the issue when the terminal
// takes OSC 8; the text is unchanged; code and existing links are left
// alone.
func TestMarkdownIssueReferences(t *testing.T) {
	out := strings.Join(md("Fixed in sxh-io/sxh#42, see also `a/b#1` and [x/y#2](https://e.example).", 200), "")
	if !strings.Contains(out, ansi.SetHyperlink("https://github.com/sxh-io/sxh/issues/42")) {
		t.Fatalf("no issue link: %q", out)
	}
	if strings.Contains(out, "github.com/a/b") || strings.Contains(out, "github.com/x/y") {
		t.Fatalf("code span or link text linked: %q", out)
	}
	if got := ansi.Strip(out); got != "Fixed in sxh-io/sxh#42, see also a/b#1 and x/y#2." {
		t.Fatalf("text changed: %q", got)
	}
}

// CONF-174: maxProseWidth wraps paragraphs, headings and list items at
// the cap; code blocks keep the full width.
func TestMaxProseWidth(t *testing.T) {
	src := strings.Repeat("word ", 30) + "\n\n- " + strings.Repeat("item ", 20) + "\n\n```\n" + strings.Repeat("x", 90) + "\n```"
	got := renderLines(renderMarkdown(src, 100, theme.Default(), term.Unicode, mdOpts{prose: 40}), theme.Spec{})
	code := false
	for _, l := range got {
		w := term.Width(strings.TrimRight(ansi.Strip(l), " "))
		if strings.Contains(l, strings.Repeat("x", 90)) {
			code = true
			continue
		}
		if w > 40 {
			t.Fatalf("prose line of %d cells: %q", w, l)
		}
	}
	if !code {
		t.Fatalf("the code block was wrapped:\n%s", strings.Join(got, "\n"))
	}
}

// REND-29: a single line break in an answer stays a line break, as Claude
// Code 2.1.341 draws it (live 2026-12-11); a code span still joins.
func TestSoftLineBreak(t *testing.T) {
	got := mdPlain("Line 01 of the answer.\nLine 02 of the answer.\n- item one\n  continued\n\n`a\nb`", 80)
	want := "Line 01 of the answer.\nLine 02 of the answer.\n- item one\n  continued\n\na b"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Markdown made to be slow: every reader of an opener without its closer
// is bounded, and so is the depth of containers.
func TestMarkdownHostile(t *testing.T) {
	const n = 10000
	for name, src := range map[string]string{
		"stars":      strings.Repeat("*a ", n),
		"star pairs": strings.Repeat("**a *b ", n),
		"under":      strings.Repeat("_a ", n),
		"brackets":   strings.Repeat("[", n),
		"links":      strings.Repeat("[a](", n),
		"link names": strings.Repeat("[a", n),
		"titles":     strings.Repeat("[a](b \"", n),
		"ticks":      strings.Repeat("`a``", n),
		"quotes":     strings.Repeat(">", n) + "a",
		"quote rows": strings.Repeat("> a\n>> b\n", n/10),
		"lists":      strings.Repeat("- ", n) + "a",
		"list steps": func() string {
			var b strings.Builder
			for i := 0; i < 400; i++ {
				b.WriteString(strings.Repeat("  ", i) + "- a\n")
			}
			return b.String()
		}(),
		"tags":     strings.Repeat("<a ", n),
		"comments": strings.Repeat("a <!-- ", n),
		"php":      strings.Repeat("a <? ", n),
		"urls":     strings.Repeat("http://a.b(", n),
		"dots":     "http://a.b" + strings.Repeat(".)", n),
		"pipes":    strings.Repeat("|", n) + "\n" + strings.Repeat("|-", n),
		"tables":   strings.Repeat("|a|\n", n),
		"headings": strings.Repeat("a\nb\n", n),
		"escapes":  strings.Repeat("\\", n),
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			renderMarkdown(src, 80, theme.Default(), term.Unicode, mdOpts{links: true})
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("%s for %d bytes", d, len(src))
			}
		})
	}
}
