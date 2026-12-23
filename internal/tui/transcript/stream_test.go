package transcript

import (
	"math/rand"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// streamDocs are answers whose Markdown crosses the split rules: loose
// and nested lists, fences with blank lines (closed, unclosed, ~~~,
// indented), indented code, quotes, tables, setext headings, HTML blocks
// that span blank lines, escapes, tabs and wide text.
var streamDocs = map[string]string{
	"mixed": "# Plan\n\nI'll add **mod()** next to `div()` and run the [tests](https://example.com/t).\n\n" +
		"Steps:\n\n1. read calc.py\n2. add mod()\n\n3. run make test\n\nThen a paragraph after the list.\n\n" +
		"- tight a\n- tight b\n  - nested\n\n- loose c\n\n  continued c\n\nAfter.\n\n" +
		"```python\ndef mod(a, b):\n\n    return a % b\n\n\n# done\n```\n\nAnd ~~~ fences:\n\n~~~\nx\n\ny\n~~~\n\n" +
		"    indented code\n\n    more code\nback to text\n\n" +
		"> quoted\n>\n> second quote paragraph\n\nlazy\n\n" +
		"| a | b |\n|---|---|\n| 1 | 2 |\n\n| c |\n|---|\n| 3 |\n\n" +
		"Title\n=====\n\nSub\n---\n\n***\n\n" +
		"<details>\n<summary>more</summary>\n\nhidden\n\n</details>\n\n" +
		"<!-- a comment\n\nwith a blank line -->\n\n<pre>\nkeep\n\nspaces\n</pre>\n\n" +
		"Tabs\tand\twide 界界 👩‍👩‍👧 text, \x1b[31mred\x1b[0m and \x1b]0;title\x07.\n\n" +
		"1) paren list\n\n2) second\n\nThe end.",
	"open-fence":    "Here is code:\n\n```go\nfunc main() {\n\n\tprintln(\"hi\")\n\nNot closed yet, so this is code.\n\nStill code.",
	"list-in-fence": "- item\n\n  ```\n  code\n\n  more\n  ```\n\n- next\n\nDone.\n\nLast paragraph.",
	"long": strings.Repeat("A paragraph with some **bold** words and a `code` span that wraps across lines.\n\n", 40) +
		strings.Repeat("- bullet point number one\n", 10) + "\nClosing words.",
}

// streamCtx renders without syntax colours: chroma gives each regex
// match 250 ms and falls back to plain code on a timeout, so on a loaded
// machine the same block can render highlighted once and plain the next
// time. Splitting never depends on highlighting.
func streamCtx(m *Model, s *state.Session, w int, links bool) RenderCtx {
	o := opts()
	o.Hyperlinks = links
	o.NoSyntax = true
	c := RenderCtx{S: s, W: w, O: o.withDefaults()}
	if links { // with links also what else the first-party view turns on
		c.wide = &wideSites{}
	}
	return c
}

// cuts splits doc into deltas of random rune-aligned sizes.
func cuts(doc string, r *rand.Rand, maxN int) []string {
	var out []string
	for len(doc) > 0 {
		n := 1 + r.Intn(maxN)
		if n > len(doc) {
			n = len(doc)
		}
		for n < len(doc) && !utf8.RuneStart(doc[n]) {
			n++
		}
		out = append(out, doc[:n])
		doc = doc[n:]
	}
	return out
}

// TestStreamIncrementalMatchesWholeRender: after every delta the
// incremental stream render equals rendering the whole text so far.
func TestStreamIncrementalMatchesWholeRender(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	type combo struct {
		w     int
		links bool
		maxN  int
	}
	combos := []combo{{80, true, 3}, {23, false, 11}, {40, false, 40}}
	if testing.Short() {
		combos = combos[1:2]
	}
	var names []string
	for n := range streamDocs {
		names = append(names, n)
	}
	sort.Strings(names) // the cuts depend on the order
	for _, name := range names {
		doc := streamDocs[name]
		for _, cb := range combos {
			w, links, maxN := cb.w, cb.links, cb.maxN
			if len(doc) < 300 {
				maxN = 1 // small documents: every rune is a delta
			} else if len(doc) > 2000 {
				maxN *= 8
			}
			{
				{
					m := New()
					s := state.New()
					m.s = s
					c := streamCtx(m, s, w, links)
					text := ""
					for i, d := range cuts(doc, r, maxN) {
						text += d
						st := &state.Stream{TurnID: "T1", Text: text}
						got := m.renderStream(st, c)
						want := []string(nil)
						if strings.TrimSpace(text) != "" {
							want = streamWhole(text, c)
						}
						if strings.Join(got, "\n") != strings.Join(want, "\n") {
							t.Fatalf("%s w=%d links=%v max=%d delta %d (%d bytes): incremental render differs\n--- whole\n%s\n--- incremental\n%s",
								name, w, links, maxN, i, len(text), strings.Join(want, "\n"), strings.Join(got, "\n"))
						}
					}
				}
			}
		}
	}
}

// The cache follows the turn, the width and a text that is not an
// extension of the last one.
func TestStreamCacheResets(t *testing.T) {
	m := New()
	s := state.New()
	m.s = s
	c := streamCtx(m, s, 60, false)
	doc := streamDocs["long"]
	_ = m.renderStream(&state.Stream{TurnID: "T1", Text: doc}, c)
	if m.stream == nil || m.stream.closed == 0 || len(m.stream.lines) == 0 {
		t.Fatalf("closed blocks were not cached: %+v", m.stream)
	}
	for _, tc := range []struct {
		name string
		st   *state.Stream
		c    RenderCtx
	}{
		{"other turn", &state.Stream{TurnID: "T2", Text: "fresh text\n\nsecond"}, c},
		{"replaced text", &state.Stream{TurnID: "T1", Text: "Different start\n\nand more"}, c},
		{"width", &state.Stream{TurnID: "T1", Text: doc}, streamCtx(m, s, 30, false)},
		{"links", &state.Stream{TurnID: "T1", Text: doc}, streamCtx(m, s, 30, true)},
	} {
		got := m.renderStream(tc.st, tc.c)
		if strings.Join(got, "\n") != strings.Join(streamWhole(tc.st.Text, tc.c), "\n") {
			t.Fatalf("%s: stale cache", tc.name)
		}
	}
}

// ARCH-10: a delta costs the open block, not the whole answer. Render
// work is measured as the bytes handed to the Markdown renderer.
func TestStreamRendersOnlyTheOpenBlock(t *testing.T) {
	m := New()
	s := state.New()
	m.s = s
	c := streamCtx(m, s, 80, false)
	text := ""
	for i := 0; i < 400; i++ {
		text += "Paragraph " + itoa(i) + " with a few words in it.\n\n"
		_ = m.renderStream(&state.Stream{TurnID: "T1", Text: text}, c)
	}
	open := len(text) - m.stream.closed
	if open > 200 {
		t.Fatalf("open region is %d bytes of %d: closed blocks are re-rendered", open, len(text))
	}
}

// streamWhole renders the whole streamed text at once, holding back the
// unfinished last row as renderStream does.
func streamWhole(text string, c RenderCtx) []string {
	md := bulletMD(text, c)
	if !strings.HasSuffix(text, "\n") {
		md = trimBlankTail(md)
		if len(md) > 0 {
			md = trimBlankTail(md[:len(md)-1])
		}
	}
	if out := bulletLines(md, true, c); len(out) > 0 {
		return out
	}
	return []string{c.O.Theme.Render(theme.TextStrong, c.O.Glyphs.Bullet)}
}

// REND-05 (owner decision 2026-12-10, Claude Code 2.1.339): streaming
// text shows a whole row at a time and no caret. A line shows once its
// newline arrives; a wrapped line row by row; the bullet stands alone
// until a row is complete; a closing code fence holds back the fence's
// last line until the fence's newline.
func TestStreamWholeRows(t *testing.T) {
	m := New()
	s := state.New()
	m.s = s
	c := streamCtx(m, s, 24, false)
	render := func(turn, text string) []string {
		return strip(m.renderStream(&state.Stream{TurnID: turn, Text: text}, c))
	}
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"Alpha", []string{"●"}},
		{"Alpha line one.\n", []string{"● Alpha line one."}},
		{"Alpha line one.\nPartial", []string{"● Alpha line one."}},
		{"Partial words that wrap past one row", []string{"● Partial words that"}},
		{"Done.\n\n```\ncode 1\n", []string{"● Done.", "", "  code 1"}},
		{"Done.\n\n```\ncode 1\ncode 2", []string{"● Done.", "", "  code 1"}},
		{"Done.\n\n```\ncode 1\ncode 2\n```", []string{"● Done.", "", "  code 1"}},
		{"Done.\n\n```\ncode 1\ncode 2\n```\n", []string{"● Done.", "", "  code 1", "  code 2"}},
	} {
		got := render("T"+tc.text, tc.text)
		for i := range got {
			got[i] = strings.TrimRight(got[i], " ")
		}
		if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%q:\n got %q\nwant %q", tc.text, got, tc.want)
		}
	}
	for _, l := range render("Tc", "no caret at all\n") {
		if strings.Contains(l, "▍") {
			t.Fatalf("caret drawn: %q", l)
		}
	}
	if StreamShowsText("Partial", 80) || !StreamShowsText("Line.\nPartial", 80) || !StreamShowsText(strings.Repeat("word ", 30), 80) {
		t.Fatal("StreamShowsText")
	}
}

// unitDocs cross the boundaries of the open region's units (PERF-TUI-16):
// lists (tight, loose, ordered past 9, nested, with code, lazy lines,
// ended by text, a heading, a fence, another marker or a thematic
// break, empty items), fences (with and without a language, empty,
// with trailing empty lines, unclosed, ~~~, closing lines that are not
// closing), and what turns the units off (link reference definitions).
var unitDocs = map[string]string{
	"tight-list":  strings.Repeat("- item with `code` and **bold** words that wrap across the row\n", 30),
	"loose-later": "- a\n- b\n- c\n\n- d loosens it\n- e\n",
	"ordered": "Steps:\n" + func() string {
		var b strings.Builder
		for i := 1; i <= 14; i++ {
			b.WriteString(itoa(i) + ". step " + itoa(i) + " does a thing\n")
		}
		return b.String()
	}() + "\nDone.\n",
	"nested":      "- top\n  - inner one\n  - inner two\n- next\n  continued here\n- with code\n\n  ```go\n  x := 1\n\n  y := 2\n  ```\n- after code\n",
	"lazy":        "- first line\nlazy continuation\n- second\n===\n- third\n",
	"list-ends":   "- a\n- b\n# Heading\n- c\n* other bullet\n* again\n+ plus\n1) paren\n2) two\n- - -\n- x\n---\n- y\n> quote\n- z\n| t |\n",
	"list-fence":  "- a\n- b\n```\ncode after list\n```\n- c\nText right after.\n",
	"empty-items": "-\n- b\n-\n\n  foo\n- c\n\n\n- d\n",
	"sibling":     "- a\n - b\n  - c\n   - d\n- e\n",
	"para-two":    "Intro text\n2. not a list\n1. a list\n2. two\n",
	"fences":      "Before\n```python\nprint(1)\n\n\n```\n```\n```\nText\n~~~\nx\n\n~~~~\n~~~\n``` ```\nstill code\n   ```   \nafter\n```js\nlet a = 1;\n\n",
	"fence-start": "```\n\nleading blank\n```\n\n```\n\n\n",
	"refs":        "- see [x][r]\n- [r]: https://example.com\n- after\n",
	// A definition after a split point: the regions render apart, so
	// only the comparison with the open region rendered whole holds.
	"mix-refs":   "- see [x][r]\n- more\n\n[r]: https://example.com\n- after\n",
	"html-list":  "<div>\n- not\n- a list\n</div>\n\n- a list\n- here\n",
	"table-list": "| a | b |\n|---|---|\n| 1 | 2 |\n- after table\n- two\n",
	"long-code":  "Here is the file:\n\n```go\n" + strings.Repeat("func f(a, b int) int { return a*2 + b }\n\n", 40) + "```\nAfter.\n",
	"tabs":       "- a\tb\n-\tc\n\t- d\n```\n\tindented\n```\n",
}

// TestStreamUnitsMatchWholeRender: after every delta of every unit
// document (and of random mixes of their parts) the stream rendered in
// units equals the stream with its open region rendered whole (the
// rendering before PERF-TUI-16), and for the unit documents the whole
// text rendered at once, at several widths, with and without links.
func TestStreamUnitsMatchWholeRender(t *testing.T) {
	r := rand.New(rand.NewSource(16))
	var names []string
	for n := range unitDocs {
		names = append(names, n)
	}
	sort.Strings(names)
	docs := map[string]string{}
	for _, n := range names {
		docs[n] = unitDocs[n]
	}
	// Random mixes: parts of the documents joined by a newline, a blank
	// line or nothing.
	var parts []string
	for _, n := range names {
		for _, p := range strings.SplitAfter(unitDocs[n], "\n") {
			if p != "" {
				parts = append(parts, p)
			}
		}
	}
	for k := 0; k < 40; k++ {
		var b strings.Builder
		for i := 0; i < 25; i++ {
			b.WriteString(parts[r.Intn(len(parts))])
			if r.Intn(5) == 0 {
				b.WriteString("\n")
			}
		}
		docs["mix"+itoa(k)] = b.String()
	}
	var all []string
	for n := range docs {
		all = append(all, n)
	}
	sort.Strings(all)
	for _, name := range all {
		doc := docs[name]
		for _, w := range []int{18, 47, 120} {
			m := New()
			s := state.New()
			m.s = s
			c := streamCtx(m, s, w, w == 47)
			text := ""
			var ref *streamCache
			for i, d := range cuts(doc, r, 7) {
				text += d
				st := &state.Stream{TurnID: "T1", Text: text}
				got := m.renderStream(st, c)
				want := wholeOpenStream(&ref, st, c)
				if strings.Join(got, "\n") != strings.Join(want, "\n") {
					t.Fatalf("%s w=%d delta %d (%q): incremental render differs\n--- open region rendered whole\n%s\n--- in units\n%s",
						name, w, i, text, strings.Join(want, "\n"), strings.Join(got, "\n"))
				}
				if !strings.Contains(name, "mix") && strings.TrimSpace(text) != "" {
					// These documents have no split point that renders
					// apart differently: the units are also the whole.
					if whole := streamWhole(text, c); strings.Join(got, "\n") != strings.Join(whole, "\n") {
						t.Fatalf("%s w=%d delta %d (%q): differs from the whole render\n--- whole\n%s\n--- in units\n%s",
							name, w, i, text, strings.Join(whole, "\n"), strings.Join(got, "\n"))
					}
				}
			}
		}
	}
}

// PERF-TUI-16: a long list and a long code fence stream with the work of
// the open item or line, not of the whole block: the bytes parsed per
// delta stay bounded.
func TestStreamUnitsRenderOnlyTheOpenPart(t *testing.T) {
	for name, doc := range map[string]string{
		"list":  strings.Repeat("- item with a few words in it, `code` and **bold**\n", 300),
		"fence": "Code:\n\n```go\n" + strings.Repeat("x := compute(a, b) // a line of code\n", 300) + "```\n",
		"after": "Intro:\n" + strings.Repeat("1. step with words\n", 300),
	} {
		m := New()
		s := state.New()
		m.s = s
		c := streamCtx(m, s, 80, false)
		text := ""
		for _, d := range cuts(doc, rand.New(rand.NewSource(3)), 16) {
			text += d
			_ = m.renderStream(&state.Stream{TurnID: "T1", Text: text}, c)
		}
		oc := m.stream.open
		if oc == nil || oc.off {
			t.Fatalf("%s: the open region is rendered whole", name)
		}
		if n := len(text) - max(oc.ustart, oc.lopen); oc.unit == unitList && n > 200 || oc.unit == unitPlain && len(text)-oc.ustart > 200 {
			t.Fatalf("%s: %d bytes are parsed per delta (unit %d)", name, n, oc.unit)
		}
	}
}

// wholeOpenStream is renderStream with the open region rendered whole on
// every delta (before PERF-TUI-16), its closed regions kept in *ref.
func wholeOpenStream(ref **streamCache, st *state.Stream, c RenderCtx) []string {
	raw := st.Text
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	sc := *ref
	if sc == nil || !strings.HasPrefix(raw, sc.seen) {
		sc = &streamCache{turnID: st.TurnID, key: streamKeyOf(c)}
		*ref = sc
	}
	sc.scan(raw)
	if sc.split > sc.closed {
		if md := bulletMD(raw[sc.closed:sc.split], c); len(md) > 0 {
			if len(sc.lines) > 0 {
				md = append([]sline{{}}, md...)
			}
			sc.lines = append(sc.lines, bulletLines(md, len(sc.lines) == 0, c)...)
		}
		sc.closed = sc.split
	}
	out := append(append([]string(nil), sc.lines...), wholeOpen(raw[sc.closed:], c, !strings.HasSuffix(raw, "\n"), len(sc.lines) == 0)...)
	if len(out) == 0 {
		return []string{c.O.Theme.Render(theme.TextStrong, c.O.Glyphs.Bullet)}
	}
	return out
}
