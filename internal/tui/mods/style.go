package mods

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// themeKeys maps Claude Code's theme keys (ThemeKey in claude-code.d.ts)
// onto sxh's tokens.
var themeKeys = map[string]theme.Token{
	"text":              theme.Text,
	"inverseText":       theme.TextStrong,
	"inactive":          theme.Subtle,
	"subtle":            theme.Subtle,
	"suggestion":        theme.Suggestion,
	"remember":          theme.ModeAcceptEdits,
	"success":           theme.Success,
	"error":             theme.Error,
	"warning":           theme.Warning,
	"merged":            theme.ModeAcceptEdits,
	"claude":            theme.Accent,
	"permission":        theme.Suggestion,
	"planMode":          theme.ModePlan,
	"autoAccept":        theme.ModeAcceptEdits,
	"promptBorder":      theme.Rule,
	"bashBorder":        theme.ShellBorder,
	"ide":               theme.Link,
	"diffAdded":         theme.DiffAddedBg,
	"diffRemoved":       theme.DiffRemovedBg,
	"diffAddedDimmed":   theme.DiffAddedBg,
	"diffRemovedDimmed": theme.DiffRemovedBg,
	"diffAddedWord":     theme.DiffAddedWord,
	"diffRemovedWord":   theme.DiffRemovedWord,
}

// namedColors are the names Ink (chalk) knows, as Claude Code 2.1.341
// draws them on the 256-colour dark theme, foreground and background
// alike (captures 75-2.1.341-prompt-named-fg/bg; magenta 169 in a Text,
// capture 38): its own palette, not the 16 ANSI colours.
var namedColors = map[string]ansi.Color{
	"black": ansi.IndexedColor(16), "red": ansi.IndexedColor(168), "green": ansi.IndexedColor(72),
	"yellow": ansi.IndexedColor(220), "blue": ansi.IndexedColor(68), "magenta": ansi.IndexedColor(169),
	"cyan": ansi.IndexedColor(38), "white": ansi.IndexedColor(231),
	"gray": ansi.IndexedColor(145), "grey": ansi.IndexedColor(145), "blackBright": ansi.IndexedColor(145),
	"redBright": ansi.IndexedColor(210), "greenBright": ansi.IndexedColor(114), "yellowBright": ansi.IndexedColor(227),
	"blueBright": ansi.IndexedColor(111), "magentaBright": ansi.IndexedColor(212), "cyanBright": ansi.IndexedColor(80),
	"whiteBright": ansi.IndexedColor(231),
}

// Color resolves a mod's colour prop: a theme key, a colour name, #rgb or
// #rrggbb, rgb(r,g,b), ansi256(n). bg picks the token's background where
// the token is a background. ok is false for a colour the terminal
// cannot name (drawn in the default colour, as Claude Code draws a
// colour it does not know).
func Color(th *theme.Theme, s string, bg bool) (ansi.Color, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "transparent" {
		return nil, false
	}
	if tok, ok := themeKeys[s]; ok && th != nil {
		sp := th.Spec(tok)
		if bg && sp.BG != nil {
			return sp.BG, true
		}
		if sp.FG != nil {
			return sp.FG, true
		}
		if sp.BG != nil {
			return sp.BG, true
		}
		return nil, false
	}
	if c, ok := namedColors[s]; ok {
		return c, true
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if len(h) != 6 {
			return nil, false
		}
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return nil, false
		}
		return rgb(uint8(v>>16), uint8(v>>8), uint8(v)), true
	}
	if inner, ok := cutFunc(s, "rgb"); ok {
		p := splitNums(inner)
		if len(p) == 3 {
			return rgb(uint8(p[0]), uint8(p[1]), uint8(p[2])), true
		}
		return nil, false
	}
	if inner, ok := cutFunc(s, "ansi256"); ok {
		p := splitNums(inner)
		if len(p) == 1 && p[0] >= 0 && p[0] < 256 {
			return ansi.IndexedColor(uint8(p[0])), true
		}
	}
	if inner, ok := cutFunc(s, "ansi"); ok {
		p := splitNums(inner)
		if len(p) == 1 && p[0] >= 0 && p[0] < 16 {
			return ansi.BasicColor(uint8(p[0])), true
		}
	}
	return nil, false
}

func cutFunc(s, name string) (string, bool) {
	if !strings.HasPrefix(s, name+"(") || !strings.HasSuffix(s, ")") {
		return "", false
	}
	return s[len(name)+1 : len(s)-1], true
}

func splitNums(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// rgb is a 24-bit colour rounded to the xterm 256-colour palette, as
// Claude Code's terminal renderer draws raw colours.
func rgb(r, g, b uint8) ansi.Color { return ansi.IndexedColor(nearest256(r, g, b)) }

var cube = [6]int{0, 95, 135, 175, 215, 255}

func nearest256(r, g, b uint8) uint8 {
	idx := func(v uint8) int {
		best, bd := 0, 1<<30
		for i, c := range cube {
			if d := abs(int(v) - c); d < bd {
				best, bd = i, d
			}
		}
		return best
	}
	ri, gi, bi := idx(r), idx(g), idx(b)
	cd := dist(int(r), int(g), int(b), cube[ri], cube[gi], cube[bi])
	ci := 16 + 36*ri + 6*gi + bi
	// The grey ramp 232..255.
	avg := (int(r) + int(g) + int(b)) / 3
	gi2 := max(0, min(23, (avg-8+5)/10))
	gv := 8 + 10*gi2
	if gd := dist(int(r), int(g), int(b), gv, gv, gv); gd < cd {
		return uint8(232 + gi2)
	}
	return uint8(ci)
}

func dist(r1, g1, b1, r2, g2, b2 int) int {
	return (r1-r2)*(r1-r2) + (g1-g2)*(g1-g2) + (b1-b2)*(b1-b2)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// textSpec is a Text's own style over the inherited one. dimColor draws
// in the theme's subtle grey (246 on the dark theme, capture 14), not
// SGR 2.
func textSpec(th *theme.Theme, n *Node, in theme.Spec) theme.Spec {
	sp := in
	if n.Bool("dimColor") {
		sp.FG = th.Spec(theme.Subtle).FG
	}
	if c, ok := Color(th, n.Str("color"), false); ok {
		sp.FG = c
	}
	if c, ok := Color(th, n.Str("backgroundColor"), true); ok {
		sp.BG = c
	}
	if n.Bool("bold") || n.Str("weight") == "bold" || n.Str("weight") == "semibold" {
		sp.Bold = true
	}
	if n.Bool("italic") {
		sp.Italic = true
	}
	if n.Bool("underline") {
		sp.Underline = true
	}
	if n.Bool("strikethrough") {
		sp.Strikeout = true
	}
	if n.Bool("inverse") {
		sp.Reverse = true
	}
	return sp
}

// space is a Box spacing prop in cells: a number, or a step (across: xs
// and sm 1, md 2, lg 3, xl 4; down: xs and sm 0, md and lg 1, xl 2).
func space(n *Node, k string, across bool) (int, bool) {
	if n.Props == nil {
		return 0, false
	}
	switch v := n.Props[k].(type) {
	case float64:
		return max(int(v), 0), true
	case string:
		steps := map[string][2]int{"xs": {1, 0}, "sm": {1, 0}, "md": {2, 1}, "lg": {3, 1}, "xl": {4, 2}}
		if s, ok := steps[v]; ok {
			if across {
				return s[0], true
			}
			return s[1], true
		}
	}
	return 0, false
}

// edges is a spacing on four sides.
type edges struct{ top, right, bottom, left int }

// sides reads padding or margin (prefix "padding"/"margin"): the side
// wins over its axis, the axis over the whole.
func sides(n *Node, prefix string) edges {
	var e edges
	if v, ok := space(n, prefix, true); ok {
		e.left, e.right = v, v
	}
	if v, ok := space(n, prefix, false); ok {
		e.top, e.bottom = v, v
	}
	if v, ok := space(n, prefix+"X", true); ok {
		e.left, e.right = v, v
	}
	if v, ok := space(n, prefix+"Y", false); ok {
		e.top, e.bottom = v, v
	}
	if v, ok := space(n, prefix+"Top", false); ok {
		e.top = v
	}
	if v, ok := space(n, prefix+"Bottom", false); ok {
		e.bottom = v
	}
	if v, ok := space(n, prefix+"Left", true); ok {
		e.left = v
	}
	if v, ok := space(n, prefix+"Right", true); ok {
		e.right = v
	}
	return e
}

// border is one Box border style's glyphs.
type border struct {
	tl, t, tr, r, br, b, bl, l string
	// leftOnly: the quote bar.
	leftOnly bool
}

// borders are the terminal's Box border styles (spec-from-docs §6.7);
// an unknown name draws none.
var borders = map[string]border{
	"single":       {"┌", "─", "┐", "│", "┘", "─", "└", "│", false},
	"double":       {"╔", "═", "╗", "║", "╝", "═", "╚", "║", false},
	"round":        {"╭", "─", "╮", "│", "╯", "─", "╰", "│", false},
	"bold":         {"┏", "━", "┓", "┃", "┛", "━", "┗", "┃", false},
	"singleDouble": {"╓", "─", "╖", "║", "╜", "─", "╙", "║", false},
	"doubleSingle": {"╒", "═", "╕", "│", "╛", "═", "╘", "│", false},
	"classic":      {"+", "-", "+", "|", "+", "-", "+", "|", false},
	"arrow":        {"↘", "↓", "↙", "←", "↖", "↑", "↗", "→", false},
	"dashed":       {"┌", "╌", "┐", "╎", "┘", "╌", "└", "╎", false},
	"quote":        {l: "▎", leftOnly: true},
}

// borderOf returns a Box's border and its widths on each side.
func borderOf(n *Node) (border, edges, bool) {
	b, ok := borders[n.Str("borderStyle")]
	if !ok {
		return border{}, edges{}, false
	}
	if b.leftOnly {
		return b, edges{left: 1}, true
	}
	e := edges{1, 1, 1, 1}
	for k, p := range map[string]*int{"borderTop": &e.top, "borderBottom": &e.bottom, "borderLeft": &e.left, "borderRight": &e.right} {
		if v, isB := n.Props[k].(bool); isB && !v {
			*p = 0
		}
	}
	return b, e, true
}
