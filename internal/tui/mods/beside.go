package mods

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The BesidePrompt site (Claude Code 2.1.337 `cU`, `pTe`, `mTe`; type
// file `BesidePrompt`): a cell at the right of the prompt, on the foot
// of the row under it. The input and its footer give the cell's columns
// up. A Box of the cell drawn `position: "absolute"` with
// `anchor: "above"` floats above the prompt instead: it paints over the
// transcript and is cut at the queued lines.

// BesideColumns is how many columns the prompt may give up at terminal
// width w (`hZ`): the cells' `maxColumns` is one less.
func BesideColumns(w int) int {
	return max(0, min(w-60, w/3+1))
}

// BesideFloat is the room of a floating Box at a w×h terminal: at most
// 8 rows and a third of the screen, at most 40 columns.
func BesideFloat(w, h int) (rows, cols int) {
	return min(8, h/3), min(40, w)
}

// Beside is a BesidePrompt drawing.
type Beside struct {
	// Cell is the cell's drawing, W columns wide (nil when it draws
	// nothing in the flow); Columns is what the prompt gives up: the
	// cell and the blank before it.
	Cell    *Drawing
	Columns int
	// Float is the drawing of the floating Boxes in their room
	// (floatColumns × floatRows), nil without one.
	Float *Drawing
}

// floating reports a Box that floats above the prompt.
func floating(n *Node) bool { return absolute(n) && n.Str("anchor") == "above" }

// withoutFloats copies a tree without its floating Boxes, which are
// appended to *out.
func withoutFloats(n *Node, out *[]*Node) *Node {
	if n == nil {
		return nil
	}
	cp := *n
	cp.Children = nil
	for _, c := range n.Children {
		if c == nil {
			continue
		}
		if floating(c) {
			*out = append(*out, c)
			continue
		}
		cp.Children = append(cp.Children, withoutFloats(c, out))
	}
	return &cp
}

// DrawBeside draws a BesidePrompt tree: the cell at its own width, at
// most maxColumns (a wider one is left out, as Claude Code leaves out
// the cells that do not fit), and the floating Boxes in their room.
func DrawBeside(tree *Node, maxColumns, floatRows, floatColumns int, c Ctx) Beside {
	var b Beside
	if tree == nil {
		return b
	}
	if c.Theme == nil {
		c.Theme = theme.Default()
	}
	if c.Glyphs == nil {
		c.Glyphs = term.Unicode
	}
	var floats []*Node
	cell := withoutFloats(tree, &floats)
	r := &renderer{c: c, keys: map[string]bool{}}
	// The width the cell measures.
	if w := r.natural(cell, 1<<12); w > 0 && w <= maxColumns {
		if d := Draw(cell, w, 0, c); d.H > 0 && strings.TrimSpace(strings.Join(d.Plain, "")) != "" {
			b.Cell, b.Columns = d, w+1
		}
	}
	if len(floats) > 0 && floatRows > 0 && floatColumns > 0 {
		// `bottom` left out is 0; `left` and `right` count from the room.
		room := &Node{Type: "Box", Props: map[string]any{"width": float64(floatColumns), "height": float64(floatRows)}}
		for _, f := range floats {
			cp := *f
			cp.Props = map[string]any{}
			for k, v := range f.Props {
				cp.Props[k] = v
			}
			delete(cp.Props, "top")
			if _, ok := cp.Props["bottom"]; !ok {
				cp.Props["bottom"] = float64(0)
			}
			room.Children = append(room.Children, &cp)
		}
		if d := Draw(room, floatColumns, floatRows, c); d.H > 0 {
			b.Float = d
		}
	}
	return b
}

// span is the columns of row y a drawing painted (first and last).
func (d *Drawing) span(y int) (x0, x1 int, ok bool) {
	if d == nil || d.canvas == nil || y < 0 || y >= d.canvas.H {
		return 0, 0, false
	}
	x0, x1 = -1, -1
	for x, cl := range d.canvas.rows[y] {
		if cl.set {
			if x0 < 0 {
				x0 = x
			}
			x1 = x
		}
	}
	return x0, x1, x0 >= 0
}

// Over paints row y of the drawing over line, a row w cells wide, with
// the drawing's left edge at column x. What the drawing left blank
// outside its painted span shows the line.
func (d *Drawing) Over(line string, y, x, w int) string {
	x0, x1, ok := d.span(y)
	if !ok {
		return line
	}
	from, to := max(x+x0, 0), min(x+x1+1, w)
	if from >= to {
		return line
	}
	seg := ansi.Cut(d.Lines[y], from-x, to-x)
	left := term.PadRight(ansi.Truncate(line, from, ""), from)
	return left + seg + ansi.Cut(line, to, w)
}
