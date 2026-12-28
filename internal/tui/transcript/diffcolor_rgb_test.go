package transcript

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func diffCtxRGB(t *testing.T, name string, w int) RenderCtx {
	t.Helper()
	th, ok := theme.BuiltinFor(name, true)
	if !ok {
		t.Fatalf("no theme %q", name)
	}
	return RenderCtx{W: w, O: Options{Theme: th, Glyphs: term.Unicode}}
}

// A diff on a 24-bit terminal, as Claude Code 2.1.358 draws it with
// COLORTERM=truecolor (live, captures/cc-2.1.358/colours): the bands,
// gutters and syntax colours are RGB values, and a changed word keeps
// its syntax colour on the brighter band.
func TestDiffTrueColor(t *testing.T) {
	c := diffCtxRGB(t, "dark", 100)
	src := []string{"func helper(c *Config, n int) (string, error) {", "\tif n > 2 { // why", "\t\treturn \"x\", nil"}
	hi, ok := hunkSpans(src, "x.go", c.O.Theme)
	if !ok {
		t.Fatal("no highlighting for go")
	}
	ctx := diffLine(' ', 1, 1, src[0], hi[0], nil, c)[0]
	for _, want := range []string{"\x1b[38;2;102;217;239mfunc", "\x1b[38;2;166;226;46mhelper", "\x1b[38;2;253;151;31m(c *Config, n "} {
		if !strings.Contains(ctx, want) {
			t.Errorf("unchanged row lacks %q:\n%q", want, ctx)
		}
	}
	add := diffLine('+', 2, 1, src[1], hi[1], [][2]int{{4, 5}}, c)[0]
	for _, want := range []string{
		"\x1b[38;2;120;225;120;48;2;2;40;0m 2 +",
		"\x1b[38;2;255;125;170;48;2;2;40;0mif",
		"\x1b[38;2;248;248;242;48;2;4;71;0mn", // a changed word: the band is brighter
		"\x1b[38;2;200;150;255;48;2;2;40;0m2",
		"\x1b[38;2;175;170;145;48;2;2;40;0m// why",
	} {
		if !strings.Contains(add, want) {
			t.Errorf("added row lacks %q:\n%q", want, add)
		}
	}
	// A changed keyword keeps its colour.
	kw := diffLine('+', 2, 1, src[1], hi[1], [][2]int{{1, 3}}, c)[0]
	if !strings.Contains(kw, "\x1b[38;2;255;125;170;48;2;4;71;0mif") {
		t.Errorf("a changed keyword lost its colour:\n%q", kw)
	}
	del := diffLine('-', 2, 1, src[1], hi[1], [][2]int{{4, 5}}, c)[0]
	for _, want := range []string{"\x1b[38;2;225;115;115;48;2;61;1;0m 2 -", "\x1b[38;2;248;248;242;48;2;61;1;0m", "\x1b[38;2;248;248;242;48;2;92;2;0mn"} {
		if !strings.Contains(del, want) {
			t.Errorf("removed row lacks %q:\n%q", want, del)
		}
	}
	if strings.Contains(add+del+ctx, "38;5;") || strings.Contains(add+del+ctx, "48;5;") {
		t.Errorf("a palette index on a 24-bit terminal:\n%q\n%q\n%q", add, del, ctx)
	}

	// Light and light daltonized.
	l := diffCtxRGB(t, "light", 100)
	lhi, _ := hunkSpans(src, "x.go", l.O.Theme)
	la := diffLine('+', 3, 1, src[2], lhi[2], nil, l)[0]
	for _, want := range []string{"\x1b[38;2;20;110;45;48;2;220;255;220m 3 +", "\x1b[38;2;167;29;93;48;2;220;255;220mreturn", "\x1b[38;2;24;45;145;48;2;220;255;220m\"x\"", "\x1b[38;2;51;51;51;48;2;220;255;220m"} {
		if !strings.Contains(la, want) {
			t.Errorf("light added row lacks %q:\n%q", want, la)
		}
	}
	d := diffCtxRGB(t, "light-daltonized", 100)
	dhi, _ := hunkSpans(src, "x.go", d.O.Theme)
	da := diffLine('+', 2, 1, src[1], dhi[1], nil, d)[0]
	for _, want := range []string{"\x1b[38;2;36;87;138;48;2;219;237;255m 2 +", "\x1b[38;2;90;92;90;48;2;219;237;255m// why", "\x1b[38;2;0;98;120;48;2;219;237;255m2"} {
		if !strings.Contains(da, want) {
			t.Errorf("light daltonized added row lacks %q:\n%q", want, da)
		}
	}
	// The 256-colour rows are what they were.
	p := diffCtx(t, "dark", 100)
	phi, _ := hunkSpans(src, "x.go", p.O.Theme)
	if row := diffLine('+', 2, 1, src[1], phi[1], nil, p)[0]; !strings.Contains(row, "\x1b[38;5;218;48;5;22mif") || strings.Contains(row, "38;2;") {
		t.Errorf("256-colour added row changed: %q", row)
	}
}

// A quote's bar is dim in the text's colour (Claude Code 2.1.358, live:
// `\x1b[2m▎`), and the closing parenthesis of a Go function's parameters
// is the function's colour after a type in the list.
func TestQuoteBarAndGoFunction(t *testing.T) {
	th := theme.Default()
	var raw []string
	for _, r := range renderMarkdown("> a quoted line\n\n```go\nfunc add(a, b int) int {\n```\n", 60, th, term.Unicode, mdOpts{}) {
		raw = append(raw, r.render(theme.Spec{}))
	}
	out := strings.Join(raw, "\n")
	if !strings.Contains(out, "\x1b[2m▎\x1b[m") {
		t.Errorf("the quote's bar is not dim in the text's colour: %q", out)
	}
	if !strings.Contains(out, "\x1b[2;36mint\x1b[m\x1b[33m)\x1b[m") {
		t.Errorf("the parameter list does not end in the function's colour: %q", out)
	}
}
