package mods

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// cell is one terminal cell of a drawing. A wide grapheme takes its
// cell and marks the next one as its continuation (w == 0).
type cell struct {
	g    string
	w    int
	sp   theme.Spec
	link string
	set  bool
}

// Canvas is a grid of styled cells a tree is drawn on.
type Canvas struct {
	W, H int
	rows [][]cell
	// clip is the drawable rectangle (a Box with overflow hidden or a
	// scrolled region narrows it).
	clip rect
}

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool { return x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h }

func (r rect) intersect(o rect) rect {
	x0, y0 := max(r.x, o.x), max(r.y, o.y)
	x1, y1 := min(r.x+r.w, o.x+o.w), min(r.y+r.h, o.y+o.h)
	if x1 <= x0 || y1 <= y0 {
		return rect{x0, y0, 0, 0}
	}
	return rect{x0, y0, x1 - x0, y1 - y0}
}

// NewCanvas returns a blank w×h canvas.
func NewCanvas(w, h int) *Canvas {
	w, h = max(w, 0), max(h, 0)
	c := &Canvas{W: w, H: h, rows: make([][]cell, h), clip: rect{0, 0, w, h}}
	for i := range c.rows {
		c.rows[i] = make([]cell, w)
	}
	return c
}

// put writes s at (x, y) in sp, cut at the clip; it returns the columns
// advanced.
func (c *Canvas) put(x, y int, s string, sp theme.Spec, link string) int {
	start := x
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		cl := g.Str()
		w := g.Width()
		if cl == "\t" {
			cl, w = " ", 1
		}
		if w == 0 {
			continue
		}
		if c.clip.contains(x, y) && (w == 1 || c.clip.contains(x+1, y)) {
			c.clear(x, y)
			c.rows[y][x] = cell{g: cl, w: w, sp: c.under(x, y, sp), link: link, set: true}
			if w == 2 {
				c.clear(x+1, y)
				c.rows[y][x+1] = cell{w: 0, sp: c.rows[y][x].sp, set: true}
			}
		}
		x += w
	}
	return x - start
}

// under keeps a background painted earlier when sp sets none.
func (c *Canvas) under(x, y int, sp theme.Spec) theme.Spec {
	if sp.BG == nil && c.rows[y][x].sp.BG != nil {
		sp.BG = c.rows[y][x].sp.BG
	}
	return sp
}

// clear breaks a wide grapheme that (x, y) is part of.
func (c *Canvas) clear(x, y int) {
	cl := c.rows[y][x]
	if cl.set && cl.w == 0 && x > 0 && c.rows[y][x-1].w == 2 {
		c.rows[y][x-1].g, c.rows[y][x-1].w = " ", 1
	}
	if cl.set && cl.w == 2 && x+1 < c.W {
		c.rows[y][x+1] = cell{g: " ", w: 1, sp: cl.sp, set: true}
	}
}

// fill paints the background of a rectangle, keeping what is drawn.
func (c *Canvas) fill(r rect, sp theme.Spec) {
	r = r.intersect(c.clip)
	for y := r.y; y < r.y+r.h; y++ {
		for x := r.x; x < r.x+r.w; x++ {
			cl := &c.rows[y][x]
			if !cl.set {
				*cl = cell{g: " ", w: 1, sp: sp, set: true}
				continue
			}
			if sp.BG != nil {
				cl.sp.BG = sp.BG
			}
		}
	}
}

// Blank reports cells nothing was drawn on.
func (c *Canvas) Blank(x, y int) bool {
	if y < 0 || y >= c.H || x < 0 || x >= c.W {
		return true
	}
	cl := c.rows[y][x]
	return !cl.set || (cl.g == " " && cl.sp.BG == nil && !cl.sp.Reverse)
}

// Lines renders the canvas: each row exactly W cells, styled runs
// joined, trailing unstyled blanks kept as spaces.
func (c *Canvas) Lines() []string {
	out := make([]string, c.H)
	for y := range c.rows {
		out[y] = renderRow(c.rows[y])
	}
	return out
}

// Plain renders the canvas without styles.
func (c *Canvas) Plain() []string {
	out := make([]string, c.H)
	for y, row := range c.rows {
		var b strings.Builder
		for _, cl := range row {
			switch {
			case !cl.set:
				b.WriteByte(' ')
			case cl.w == 0:
			default:
				b.WriteString(cl.g)
			}
		}
		out[y] = b.String()
	}
	return out
}

func renderRow(row []cell) string {
	var b strings.Builder
	var run strings.Builder
	var cur theme.Spec
	curLink := ""
	flush := func() {
		if run.Len() == 0 {
			return
		}
		s := run.String()
		if !cur.IsZero() {
			s = cur.Style().Styled(s)
		}
		if curLink != "" {
			s = ansi.SetHyperlink(curLink) + s + ansi.ResetHyperlink()
		}
		b.WriteString(s)
		run.Reset()
	}
	for _, cl := range row {
		if cl.set && cl.w == 0 {
			continue
		}
		sp, link, g := cl.sp, cl.link, cl.g
		if !cl.set {
			sp, link, g = theme.Spec{}, "", " "
		}
		if sp != cur || link != curLink {
			flush()
			cur, curLink = sp, link
		}
		run.WriteString(g)
	}
	flush()
	return b.String()
}

// blit copies rows from.. of src (h of them) to (x, y), within the clip.
func (c *Canvas) blit(src *Canvas, x, y, from, h int) {
	for i := 0; i < h && from+i < src.H; i++ {
		ty := y + i
		if ty < 0 || ty >= c.H {
			continue
		}
		for k, cl := range src.rows[from+i] {
			tx := x + k
			if tx < 0 || tx >= c.W || !c.clip.contains(tx, ty) || !cl.set {
				continue
			}
			c.rows[ty][tx] = cl
		}
	}
}
