package composer

import (
	"image/color"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// SetDrawCaret has View draw the caret itself, as Claude Code 2.1.341
// does: a reverse-video cell in the style of the run it stands on (a
// reverse space after the text, the first cell of a virtual text it
// stands before, the first cell of the placeholder or the ghost text).
// View still reports the caret's cell, where the host parks the hidden
// terminal cursor for IMEs and screen readers.
func (m *Model) SetDrawCaret(on bool) { m.drawCaret = on }

// DrawsCaret reports whether View draws the caret.
func (m *Model) DrawsCaret() bool { return m.caretOn() }

func (m *Model) caretOn() bool { return m.drawCaret || m.opts.DrawCaret }

// caretSpec is the caret's cell over a run in sp: reversed, less a colour
// that would hide it (Claude Code 2.1.341, capture 81): a colour matching
// its background, a colour matching the terminal's background, or a
// background matching the terminal's foreground.
func caretSpec(th *theme.Theme, sp theme.Spec) theme.Spec {
	termBG, termFG := ansi.Color(ansi.IndexedColor(16)), ansi.Color(ansi.IndexedColor(231))
	if th != nil && !th.Dark {
		termBG, termFG = termFG, termBG
	}
	if sp.FG != nil && sp.BG != nil && sameColor(sp.FG, sp.BG) {
		sp.FG = nil
	}
	if sp.FG != nil && (sameColor(sp.FG, termBG) || sameColor(sp.FG, ansi.Black) && th != nil && th.Dark) {
		sp.FG = nil
	}
	if sp.BG != nil && sameColor(sp.BG, termFG) {
		sp.BG = nil
	}
	sp.Reverse = true
	return sp
}

func sameColor(a, b color.Color) bool {
	r1, g1, b1, a1 := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}

// markSpec is the style a mark draws in (zero for none).
func (m *Model) markSpec(marks []mark, mi int) theme.Spec {
	switch {
	case mi < 0:
		return theme.Spec{}
	case marks[mi].spec != nil:
		return *marks[mi].spec
	case m.theme() != nil:
		return m.theme().Spec(marks[mi].tok)
	}
	return theme.Spec{}
}

// caretFirst draws s's first grapheme as a plain reverse caret and the
// rest in sp (the placeholder, the ghost text: Ink's text input draws
// the dim placeholder so); a reverse space for no text.
func (m *Model) caretFirst(s string, sp theme.Spec) string {
	if s == "" {
		return caretSpec(m.theme(), theme.Spec{}).Render(" ")
	}
	rs := []rune(s)
	b := graphemeBounds(rs)
	first, rest := string(rs[:b[1]]), string(rs[b[1]:])
	out := caretSpec(m.theme(), theme.Spec{}).Render(first)
	if rest != "" {
		out += sp.Render(rest)
	}
	return out
}

// caretCellWidth is the width the end-of-text caret takes.
func caretCellWidth() int { return term.Width(" ") }
