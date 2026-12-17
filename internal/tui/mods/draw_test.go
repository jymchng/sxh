package mods

import (
	"encoding/json"
	"strings"
	"testing"
)

func tree(t *testing.T, js string) *Node {
	t.Helper()
	n, err := Decode(json.RawMessage(js))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func plain(d *Drawing) string {
	var out []string
	for _, l := range d.Plain {
		out = append(out, strings.TrimRight(l, " "))
	}
	return strings.Join(out, "\n")
}

// MOD-100: the band's tree (turn-band): a dim Text and a Button in a row
// Box, `[ Hide ]` bold, the Text in grey 248 (capture 14; 246 before Claude Code 2.1.348).
func TestDrawBandRow(t *testing.T) {
	n := tree(t, `{"type":"Box","props":{},"children":[
		{"type":"Text","props":{"dimColor":true},"children":["Last turn: ",0,"s, ",1," tool calls"," "]},
		{"type":"Button","props":{"key":"hide","label":"Hide","onPress":true}}]}`)
	d := Draw(n, 115, 0, Ctx{})
	if got := plain(d); got != "Last turn: 0s, 1 tool calls [ Hide ]" {
		t.Fatalf("band row %q", got)
	}
	if !strings.Contains(d.Lines[0], "\x1b[38;5;248mLast turn: 0s, 1 tool calls \x1b[m") {
		t.Fatalf("the Text is not grey: %q", d.Lines[0])
	}
	if !strings.Contains(d.Lines[0], "\x1b[1m[ Hide ]") {
		t.Fatalf("the Button is not bold: %q", d.Lines[0])
	}
	if len(d.Controls) != 1 || d.Controls[0].Key != "hide" || d.Controls[0].X != 28 {
		t.Fatalf("controls %+v", d.Controls)
	}
	f := Draw(n, 115, 0, Ctx{Focus: "hide"})
	if !strings.Contains(f.Lines[0], "\x1b[1;7m[ Hide ]") {
		t.Fatalf("the focused Button is not bold and reversed: %q", f.Lines[0])
	}
}

// MOD-100: a column of Texts wraps a long word hard at the pane's width
// (capture 54: the viewport JSON breaks mid-word at 49 columns).
func TestDrawPaneColumnWraps(t *testing.T) {
	n := tree(t, `{"type":"Box","props":{"flexDirection":"column"},"children":[
		{"type":"Text","props":{"bold":true},"children":["title=","Props"]},
		{"type":"Text","children":["placement=","dock"," bodyColumns=",49]},
		{"type":"Text","children":["viewport=","{\"columns\":70,\"rows\":40,\"isFullscreen\":true}"]}]}`)
	got := plain(Draw(n, 49, 0, Ctx{}))
	want := "title=Props\nplacement=dock bodyColumns=49\nviewport={\"columns\":70,\"rows\":40,\"isFullscreen\":t\nrue}"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// MOD-100: a round Box with paddingX 1 (the extras Welcome, capture 53),
// and M7: a bare string in a Box is drawn.
func TestDrawRoundBoxAndBareString(t *testing.T) {
	n := tree(t, `{"type":"Box","props":{"borderStyle":"round","paddingX":1},"children":[{"type":"Text","children":["extras: a welcome of its own"]}]}`)
	got := plain(Draw(n, 30+4, 0, Ctx{}))
	want := "╭────────────────────────────────╮\n│ extras: a welcome of its own   │\n╰────────────────────────────────╯"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	bare := tree(t, `{"type":"Box","children":["bare text in a Box"]}`)
	if got := plain(Draw(bare, 40, 0, Ctx{})); got != "bare text in a Box" {
		t.Fatalf("bare string %q", got)
	}
}

func TestDrawElements(t *testing.T) {
	cases := []struct{ js, want string }{
		{`{"type":"Button","props":{"label":"On","hotkey":"1","plain":true}}`, "1: On"},
		{`{"type":"Text","props":{"wrap":"truncate-end"},"children":["abcdefghij"]}`, "abcd…"},
		{`{"type":"Text","props":{"wrap":"truncate-start"},"children":["abcdefghij"]}`, "…ghij"},
		{`{"type":"Text","props":{"wrap":"truncate-middle"},"children":["abcdefghij"]}`, "ab…ij"},
		{`{"type":"Text","props":{"maxLines":1},"children":["ab cd ef"]}`, "ab c…"},
		{`{"type":"Link","props":{"href":"https://x.dev","label":"docs"}}`, "docs"},
		{`{"type":"Box","props":{"borderStyle":"quote"},"children":["q"]}`, "▎q"},
	}
	for _, c := range cases {
		if got := plain(Draw(tree(t, c.js), 5, 0, Ctx{})); got != c.want {
			t.Errorf("%s: got %q want %q", c.js, got, c.want)
		}
	}
	in := tree(t, `{"type":"Input","props":{"key":"note","label":"Note","placeholder":"Type a note and press Enter","submitLabel":"⏎ add"}}`)
	if got := plain(Draw(in, 45, 0, Ctx{})); got != "Note: Type a note and press Enter       ⏎ add" {
		t.Fatalf("input %q", got)
	}
	p := tree(t, `{"type":"Progress","props":{"label":"Build","value":1,"max":2}}`)
	if got := plain(Draw(p, 20, 0, Ctx{})); got != "Build █████░░░░░ 50%" {
		t.Fatalf("progress %q", got)
	}
	e := tree(t, `{"type":"Box","props":{"flexDirection":"column"},"children":[{"type":"engine","ref":"r1"},{"type":"Text","children":["under"]}]}`)
	d := Draw(e, 20, 0, Ctx{Engine: func(ref string, w int) []string { return []string{"● Update(.env)"} }})
	if got := plain(d); got != "● Update(.env)\nunder" {
		t.Fatalf("engine %q", got)
	}
	dup := tree(t, `{"type":"Box","children":[{"type":"Button","props":{"label":"A"}},{"type":"Button","props":{"label":"A"}},{"type":"Input","props":{}}]}`)
	if d := Draw(dup, 40, 0, Ctx{}); len(d.Errors) != 2 {
		t.Fatalf("errors %v", d.Errors)
	}
}

// MOD-100 (2.1.341): in a Pane, the overflowY "scroll" Box takes the
// rows the rest leaves and scrolls what it holds; the reply field under
// it stays put, and the Box around it ignores height, minHeight and
// position.
func TestDrawPaneFill(t *testing.T) {
	n := tree(t, `{"type":"Box","props":{"flexDirection":"column","height":2,"minHeight":9,"position":"absolute"},"children":[
		{"type":"Text","children":["header"]},
		{"type":"Box","props":{"overflowY":"scroll","flexDirection":"column","height":1},"children":[
			{"type":"Text","children":["l1"]},{"type":"Text","children":["l2"]},{"type":"Text","children":["l3"]},
			{"type":"Text","children":["l4"]},{"type":"Text","children":["l5"]}]},
		{"type":"Input","props":{"key":"reply","placeholder":"reply"}}]}`)
	d := Draw(n, 20, 0, Ctx{Fill: 5, FillScroll: 1})
	got := strings.Split(plain(d), "\n")
	// 3 rows for the fill: 2 of what it holds and the count row.
	want := []string{"header", "l2", "l3", "↑ 1 more · ↓ 2 more"}
	if d.H != 5 || len(got) != 5 || strings.Join(got[:4], "|") != strings.Join(want, "|") {
		t.Fatalf("fill drawing (H %d):\n%s", d.H, plain(d))
	}
	if !strings.Contains(d.Lines[3], "\x1b[38;5;248m↑ 1 more · ↓ 2 more") {
		t.Fatalf("the count row is not grey: %q", d.Lines[3])
	}
	if d.FillContent != 5 || d.FillRows != 3 || d.FillScroll != 1 {
		t.Fatalf("fill %d/%d at %d", d.FillContent, d.FillRows, d.FillScroll)
	}
	if len(d.Controls) != 1 || d.Controls[0].Y != 4 {
		t.Fatalf("the reply field moved: %+v", d.Controls)
	}
	// At the top only what is below is counted; at the end only above.
	if d := Draw(n, 20, 0, Ctx{Fill: 5}); strings.Split(plain(d), "\n")[3] != "↓ 3 more" {
		t.Fatalf("top:\n%s", plain(d))
	}
	if d := Draw(n, 20, 0, Ctx{Fill: 5, FillScroll: 99}); d.FillScroll != 3 || strings.Split(plain(d), "\n")[2] != "l5" || strings.Split(plain(d), "\n")[3] != "↑ 3 more" {
		t.Fatalf("clamped:\n%s", plain(d))
	}
	// What fits shows whole, with no count row.
	if d := Draw(n, 20, 0, Ctx{Fill: 7}); strings.Contains(plain(d), "more") {
		t.Fatalf("a count row with nothing hidden:\n%s", plain(d))
	}
	// Outside a Pane (no Fill) the Box is laid out as written.
	if d := Draw(n, 20, 0, Ctx{}); d.FillContent != 0 {
		t.Fatalf("a fill outside a pane: %+v", d)
	}
}
