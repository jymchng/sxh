// Package layout provides sizes, the vertical region allocator and the
// rule/padding primitives every view uses (design §2.1). It imports nothing
// else from internal/tui except term (width functions are shared so layout
// and rendering always agree).
package layout

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Size is a terminal area in cells.
type Size struct{ W, H int }

// TooSmall reports a size with no cell to draw in. Claude Code 2.1.341
// has no minimum terminal size and draws down to one row and a few
// columns (live, captures cc-2.1.341/small), so neither does sxh
// (TERM-11, owner decision 2026-12-11).
func (s Size) TooSmall() bool { return s.W < 1 || s.H < 1 }

// Region is one vertical slice requested by a component.
type Region struct {
	Name    string
	Min     int // rows always kept (unless the screen cannot hold the fixed rows)
	Want    int // natural height
	Flex    bool
	ShedPri int // higher sheds first when rows are short (0 = never beyond Min)
}

// Allocate distributes total rows over regions. Every region first gets its
// Min. Remaining rows go to non-flex regions up to Want, in ascending
// ShedPri order (so high-ShedPri regions lose first), then all leftovers go
// to the flex region(s), split evenly. The result always sums to at most
// total.
func Allocate(total int, regions []Region) []int {
	out := make([]int, len(regions))
	left := max(total, 0) // a negative total must not yield negative heights
	for i, r := range regions {
		m := r.Min
		if m > left {
			m = left
		}
		out[i] = m
		left -= m
	}
	// Grant Want to non-flex regions, lowest shed priority first.
	order := make([]int, 0, len(regions))
	for i, r := range regions {
		if !r.Flex {
			order = append(order, i)
		}
	}
	for a := 1; a < len(order); a++ { // insertion sort by ShedPri (stable)
		for b := a; b > 0 && regions[order[b]].ShedPri < regions[order[b-1]].ShedPri; b-- {
			order[b], order[b-1] = order[b-1], order[b]
		}
	}
	for _, i := range order {
		need := regions[i].Want - out[i]
		if need <= 0 {
			continue
		}
		if need > left {
			need = left
		}
		out[i] += need
		left -= need
	}
	var flex []int
	for i, r := range regions {
		if r.Flex {
			flex = append(flex, i)
		}
	}
	for k, i := range flex {
		share := left / (len(flex) - k)
		out[i] += share
		left -= share
	}
	return out
}

// Rule draws a full-width rule of glyph g.
func Rule(w int, g string) string {
	if w <= 0 {
		return ""
	}
	gw := ansi.StringWidth(g)
	if gw <= 0 {
		gw = 1
	}
	return strings.Repeat(g, w/gw) + strings.Repeat(" ", w%gw)
}

// TitledRule draws a rule with a right-aligned title: "──── calc-mod ─".
// The title is truncated to fit; if nothing fits it is dropped.
func TitledRule(w int, g, title string) string {
	if title == "" || w < 8 {
		return Rule(w, g)
	}
	maxT := w - 6
	if ansi.StringWidth(title) > maxT {
		title = ansi.Truncate(title, maxT, "…")
	}
	tail := " " + title + " " + g
	return Rule(w-ansi.StringWidth(tail), g) + tail
}

// Fit truncates every line to w cells and pads or trims the slice to
// exactly h lines (h < 0 keeps the line count).
func Fit(lines []string, w, h int) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if ansi.StringWidth(l) > w {
			l = ansi.Truncate(l, w, "")
		}
		out = append(out, l)
	}
	if h >= 0 {
		if len(out) > h {
			out = out[:h]
		}
		for len(out) < h {
			out = append(out, "")
		}
	}
	return out
}

// Tail returns the last h lines (padding at the top when short).
func Tail(lines []string, h int) []string {
	if h <= 0 {
		return nil
	}
	if len(lines) >= h {
		return lines[len(lines)-h:]
	}
	pad := make([]string, h-len(lines), h)
	return append(pad, lines...)
}

// SplitLines splits a rendered block into lines; an empty block is no lines.
func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// JoinRight places right at the right edge of a w-cell line that starts
// with left, keeping margin cells on the right and at least gap cells
// between them. If they do not fit, right is dropped.
func JoinRight(left, right string, w, margin, gap int) string {
	lw, rw := ansi.StringWidth(left), ansi.StringWidth(right)
	if right == "" || lw+gap+rw+margin > w {
		if lw > w {
			return ansi.Truncate(left, w, "…")
		}
		return left
	}
	return left + strings.Repeat(" ", w-margin-lw-rw) + right
}

// Center centres s in w cells.
func Center(s string, w int) string {
	sw := ansi.StringWidth(s)
	if sw >= w {
		return s
	}
	return strings.Repeat(" ", (w-sw)/2) + s
}

// Overlay draws over onto the right part of base (both single lines of at
// most w cells): used for the scroll pill over the last transcript row.
func Overlay(base, over string, w int, align string) string {
	ow := ansi.StringWidth(over)
	if ow >= w {
		return ansi.Truncate(over, w, "")
	}
	var col int
	switch align {
	case "center":
		col = (w - ow) / 2
	default:
		col = w - ow - 2
		if col < 0 {
			col = 0
		}
	}
	left := ansi.Truncate(base, col, "")
	if lw := ansi.StringWidth(left); lw < col {
		left += strings.Repeat(" ", col-lw)
	}
	return left + over
}
