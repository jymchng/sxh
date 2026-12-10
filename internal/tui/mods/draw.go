package mods

import (
	"cmp"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Ctx is what a drawing needs from its site.
type Ctx struct {
	Theme  *theme.Theme
	Glyphs *term.GlyphSet
	// Plugin is the mod that drew the tree (Client failures name it).
	Plugin string
	// Focus is the key of the focused control in this drawing ("" none).
	Focus string
	// Values holds what the person typed in Inputs not yet re-rendered,
	// by key; Cursor the caret of the focused Input.
	Values map[string]string
	Cursor int
	// Highlight is the highlighted option of the focused Select.
	Highlight int
	// SelectOpen: the focused Select shows its options.
	SelectOpen bool
	// Engine draws Claude Code's own drawing of the site (an EngineNode)
	// at width w; nil draws nothing in its place.
	Engine func(ref string, w int) []string
	// Client draws a Client element at width w: the module's tree, or an
	// error the engine shows in its place.
	Client func(n *Node, w int) (*Node, error)
	// Hyperlinks: Link draws an OSC 8 link.
	Hyperlinks bool
	// Frame advances animations (Progress with no value).
	Frame int
	// Fill is the rows a Pane's body has: with it, the first Box with
	// overflowY "scroll" (the fill) takes the rows the rest leaves and
	// scrolls what it holds by FillScroll (Claude Code 2.1.341).
	Fill       int
	FillScroll int
}

// Control is a focusable element of a drawing, in tree order.
type Control struct {
	Key    string
	Kind   string // Button, Input, Select, Client, Markdown
	Node   *Node
	X, Y   int
	W, H   int
	Hotkey string
	Action string
	Role   string
	// AutoFocus: the element asked for the focus when drawn.
	AutoFocus bool
	// Plugin drew it; Client is the key of the Client instance whose
	// module drew it ("" for a hooks module's element: its handlers are
	// in the daemon).
	Plugin string
	Client string
}

// Stack puts drawings one under another (the band's rows, one drawing
// per plugin), offsetting their controls.
func Stack(ds []*Drawing) *Drawing {
	out := &Drawing{}
	for _, d := range ds {
		if d == nil {
			continue
		}
		for _, c := range d.Controls {
			c.Y += out.H
			out.Controls = append(out.Controls, c)
		}
		out.Lines = append(out.Lines, d.Lines...)
		out.Plain = append(out.Plain, d.Plain...)
		out.Errors = append(out.Errors, d.Errors...)
		out.H += d.H
		out.W = max(out.W, d.W)
	}
	return out
}

// Drawing is a laid-out tree.
type Drawing struct {
	Lines    []string // styled rows, each exactly W cells
	Plain    []string
	W, H     int
	Controls []Control
	// Errors are the tree's problems the engine reports (a control with
	// no key, a key drawn twice).
	Errors []string
	// FillContent and FillRows: a fill Box's content rows and the rows
	// it shows (0 when the tree has none); FillScroll is the offset
	// drawn, clamped.
	FillContent, FillRows, FillScroll int
	canvas                            *Canvas
}

// Blank reports a cell the drawing left blank (Underlay draws there).
func (d *Drawing) Blank(x, y int) bool { return d.canvas == nil || d.canvas.Blank(x, y) }

// Draw lays a tree out at width w. The height is the tree's own, at
// most maxH rows (0: no limit).
func Draw(n *Node, w, maxH int, c Ctx) *Drawing {
	if c.Theme == nil {
		c.Theme = theme.Default()
	}
	if c.Glyphs == nil {
		c.Glyphs = term.Unicode
	}
	r := &renderer{c: c, keys: map[string]bool{}}
	if c.Fill > 0 && n != nil && w > 0 {
		r.findFill(n, w)
	}
	h := 0
	if n != nil && w > 0 {
		h = r.height(n, w)
	}
	if maxH > 0 && h > maxH {
		h = maxH
	}
	cv := NewCanvas(w, h)
	if n != nil && w > 0 && h > 0 {
		r.draw(n, cv, 0, 0, w, r.height(n, w), theme.Spec{})
	}
	d := &Drawing{Lines: cv.Lines(), Plain: cv.Plain(), W: w, H: h, Controls: r.controls, Errors: r.errs, canvas: cv}
	if r.fill != nil {
		d.FillContent, d.FillRows, d.FillScroll = r.fillContent, r.fillRows, r.fillOff
	}
	return d
}

// findFill finds a Pane tree's fill Box (the first with overflowY
// "scroll") and sizes it: it takes the rows the rest leaves. The Boxes
// around it ignore height, minHeight, position, flexWrap and their other
// children's percentage heights (2.1.341).
func (r *renderer) findFill(n *Node, w int) {
	var path []*Node
	var walk func(x *Node) bool
	walk = func(x *Node) bool {
		if hidden(x) {
			return false
		}
		if x.Type == "Box" && x.Str("overflowY") == "scroll" {
			r.fill = x
			return true
		}
		path = append(path, x)
		for _, k := range x.Children {
			if k != nil && walk(k) {
				return true
			}
		}
		path = path[:len(path)-1]
		return false
	}
	if !walk(n) {
		return
	}
	r.around = map[*Node]bool{}
	for _, x := range path {
		r.around[x] = true
	}
	// The rest's rows, with the fill holding nothing.
	r.fillRows = 0
	rest := r.height(n, w)
	r.fillRows = max(r.c.Fill-rest, 0)
	// What it holds, at its own width, drawn whole and shown in part.
	inner := *r.fill
	inner.Props = map[string]any{}
	for k, v := range r.fill.Props {
		switch k {
		case "overflowY", "height", "minHeight", "margin", "marginTop", "marginBottom", "marginLeft", "marginRight", "marginX", "marginY":
		default:
			inner.Props[k] = v
		}
	}
	r.fillInner = &inner
}

type renderer struct {
	c        Ctx
	controls []Control
	keys     map[string]bool
	errs     []string
	clients  int
	// fill is a Pane's fill Box, around the Boxes that hold it,
	// fillInner its content as a plain Box; fillRows the rows it
	// shows, fillContent the rows it holds, fillOff the offset drawn.
	fill        *Node
	fillInner   *Node
	around      map[*Node]bool
	fillRows    int
	fillContent int
	fillOff     int
}

// isBlock reports elements laid out as boxes (everything but text runs).
func isInline(n *Node) bool { return n.Type == TextNode }

// pct reads a size prop: a count, or "N%" of parent.
func pct(n *Node, k string, parent int) (int, bool) {
	if n.Props == nil {
		return 0, false
	}
	switch v := n.Props[k].(type) {
	case float64:
		return max(int(v), 0), true
	case string:
		if s, ok := strings.CutSuffix(strings.TrimSpace(v), "%"); ok {
			f, err := strconv.ParseFloat(s, 64)
			if err == nil {
				return max(int(f*float64(parent)/100), 0), true
			}
		}
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return max(int(f), 0), true
		}
	}
	return 0, false
}

func hidden(n *Node) bool { return n == nil || n.Str("display") == "none" }

func absolute(n *Node) bool { return n.Type == "Box" && n.Str("position") == "absolute" }

// children are a node's laid-out children: fragments opened, hidden and
// absolute ones left out of the flow.
func flow(n *Node) []*Node {
	var out []*Node
	for _, c := range n.flatten() {
		if hidden(c) || absolute(c) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// flow is flow with the fill rule: a Box around the fill keeps an
// absolute child in the flow (position is ignored there).
func (r *renderer) flow(n *Node) []*Node {
	if r.around == nil {
		return flow(n)
	}
	var out []*Node
	for _, c := range n.flatten() {
		if hidden(c) || (absolute(c) && !r.around[c] && c != r.fill) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// absolute is absolute with the fill rule.
func (r *renderer) absolute(n *Node) bool {
	return absolute(n) && !r.around[n] && n != r.fill
}

// natural is a node's max-content width, at most avail.
func (r *renderer) natural(n *Node, avail int) int {
	if avail <= 0 || hidden(n) {
		return 0
	}
	m := sides(n, "margin")
	inner := avail - m.left - m.right
	if inner <= 0 {
		return 0
	}
	if v, ok := pct(n, "width", avail); ok && n.Type != "Text" {
		return min(v+m.left+m.right, avail)
	}
	var w int
	switch n.Type {
	case TextNode:
		w = naturalWidth([]span{{text: clean(n.Text)}})
	case "Text":
		w = naturalWidth(r.spans(n, theme.Spec{}))
	case "Box", "Fragment":
		_, b, _ := borderOf(n)
		p := sides(n, "padding")
		extra := b.left + b.right + p.left + p.right
		room := max(inner-extra, 0)
		kids := r.flow(n)
		if column(n) {
			for _, k := range kids {
				w = max(w, r.natural(k, room))
			}
		} else {
			gap := gapX(n)
			for i, k := range kids {
				if i > 0 {
					w += gap
				}
				w += r.natural(k, max(room-w, 0))
			}
		}
		w += extra
	case "Button":
		w = naturalWidth(r.buttonSpans(n, false))
	case "Link":
		w = naturalWidth([]span{{text: linkText(n)}})
	case "Input":
		w = inner
	case "Select":
		w = naturalWidth([]span{{text: r.selectRow(n)}})
		for _, o := range options(n) {
			w = max(w, 4+naturalWidth([]span{{text: o.label}}))
		}
	case "Code":
		for _, l := range strings.Split(clean(n.Str("source")), "\n") {
			w = max(w, term.Width(l)+gutterWidth(n))
		}
	case "Markdown":
		w = inner
	case "Progress":
		w = inner
	case "Raster", "Image":
		c, _ := n.Num("columns")
		w = int(c)
	case "Client":
		if v, ok := pct(n, "width", avail); ok {
			w = v
		} else if t, err := r.client(n, inner); err == nil && t != nil {
			w = r.natural(t, inner)
		} else if err != nil {
			w = naturalWidth([]span{{text: r.clientError(n, err)}})
		}
	case EngineNode:
		if r.c.Engine != nil {
			for _, l := range r.c.Engine(n.Ref, inner) {
				w = max(w, term.Width(l))
			}
		}
	default:
		// An element the terminal does not draw (Svg, Shader): nothing.
		return 0
	}
	return min(w+m.left+m.right, avail)
}

func column(n *Node) bool {
	d := n.Str("flexDirection")
	return d == "column" || d == "column-reverse"
}

func gapX(n *Node) int {
	if v, ok := space(n, "columnGap", true); ok {
		return v
	}
	v, _ := space(n, "gap", true)
	return v
}

func gapY(n *Node) int {
	if v, ok := space(n, "rowGap", false); ok {
		return v
	}
	v, _ := space(n, "gap", false)
	return v
}

// height is a node's height at width w (margins included).
func (r *renderer) height(n *Node, w int) int {
	if hidden(n) || w <= 0 {
		return 0
	}
	m := sides(n, "margin")
	inner := w - m.left - m.right
	if inner <= 0 {
		return 0
	}
	if n == r.fill && r.fill != nil {
		return r.fillRows + m.top + m.bottom
	}
	if v, ok := pct(n, "height", 0); ok && n.Type == "Box" && !r.around[n] {
		if _, isPct := n.Props["height"].(string); !isPct {
			return v + m.top + m.bottom
		}
	}
	var h int
	switch n.Type {
	case TextNode:
		h = len(layoutText([]span{{text: clean(n.Text)}}, inner, "wrap", 0))
	case "Text":
		mx, _ := n.Num("maxLines")
		h = len(layoutText(r.spans(n, theme.Spec{}), inner, n.Str("wrap"), int(mx)))
	case "Box", "Fragment":
		_, b, _ := borderOf(n)
		p := sides(n, "padding")
		room := max(inner-b.left-b.right-p.left-p.right, 0)
		h = r.contentHeight(n, room) + b.top + b.bottom + p.top + p.bottom
		if v, ok := pct(n, "minHeight", 0); ok && !r.around[n] {
			h = max(h, v)
		}
	case "Button":
		h = len(layoutText(r.buttonSpans(n, false), inner, "wrap", 0))
	case "Link":
		h = len(layoutText([]span{{text: linkText(n)}}, inner, "wrap", 0))
	case "Input":
		h = max(1, r.inputRows(n))
	case "Select":
		h = 1
		if r.c.SelectOpen && r.c.Focus != "" && n.Key() == r.c.Focus {
			h += len(options(n))
		}
	case "Code":
		h = len(r.codeLines(n, inner))
	case "Markdown":
		h = len(dialogs.PaneMarkdown(r.c.Theme, clean(n.Str("text")), inner, 0))
	case "Progress":
		h = 1
	case "Raster", "Image":
		rows, _ := n.Num("rows")
		h = int(rows)
	case "Client":
		if _, isPct := n.Props["height"].(string); isPct && r.around != nil {
			// A percentage height beside the fill is ignored.
			if t, err := r.client(n, inner); err == nil && t != nil {
				h = r.height(t, inner)
			} else if err != nil {
				h = 1
			}
		} else if v, ok := pct(n, "height", 0); ok {
			h = v
		} else if t, err := r.client(n, inner); err == nil && t != nil {
			h = r.height(t, inner)
		} else if err != nil {
			h = 1
		}
	case EngineNode:
		if r.c.Engine != nil {
			h = len(r.c.Engine(n.Ref, inner))
		}
	}
	return h + m.top + m.bottom
}

// widths lays a row's children out across room: each starts at its
// natural width; an overflow shrinks the wider children, free room goes
// to flexGrow.
func (r *renderer) widths(kids []*Node, room, gap int) []int {
	ws := make([]int, len(kids))
	total := 0
	for i, k := range kids {
		ws[i] = r.natural(k, room)
		total += ws[i]
	}
	total += gap * max(len(kids)-1, 0)
	if total > room {
		over := total - room
		for over > 0 {
			// Shrink the widest shrinkable child by one.
			best := -1
			for i, k := range kids {
				if s, ok := k.Num("flexShrink"); ok && s == 0 {
					continue
				}
				if ws[i] > 0 && (best < 0 || ws[i] > ws[best]) {
					best = i
				}
			}
			if best < 0 {
				break
			}
			ws[best]--
			over--
		}
	} else if free := room - total; free > 0 {
		grow := 0.0
		for _, k := range kids {
			if g, ok := k.Num("flexGrow"); ok && g > 0 {
				grow += g
			}
		}
		if grow > 0 {
			given := 0
			last := -1
			for i, k := range kids {
				if g, ok := k.Num("flexGrow"); ok && g > 0 {
					d := int(float64(free) * g / grow)
					ws[i] += d
					given += d
					last = i
				}
			}
			if last >= 0 {
				ws[last] += free - given
			}
		}
	}
	return ws
}

func (r *renderer) contentHeight(n *Node, room int) int {
	kids := r.flow(n)
	if len(kids) == 0 {
		return 0
	}
	if column(n) {
		h := 0
		for i, k := range kids {
			if i > 0 {
				h += gapY(n)
			}
			h += r.height(k, r.childWidth(n, k, room))
		}
		return h
	}
	ws := r.widths(kids, room, gapX(n))
	h := 0
	for i, k := range kids {
		h = max(h, r.height(k, ws[i]))
	}
	return h
}

// childWidth is a column child's width: the whole room (stretch), or its
// natural width when the column aligns its items elsewhere or the child
// sets one.
func (r *renderer) childWidth(parent, k *Node, room int) int {
	if v, ok := pct(k, "width", room); ok && k.Type != "Text" {
		return min(v, room)
	}
	switch parent.Str("alignItems") {
	case "flex-start", "center", "flex-end":
		return r.natural(k, room)
	}
	switch k.Str("alignSelf") {
	case "flex-start", "center", "flex-end":
		return r.natural(k, room)
	}
	return room
}

// draw paints n in the rectangle (x, y, w, h).
func (r *renderer) draw(n *Node, c *Canvas, x, y, w, h int, in theme.Spec) {
	if hidden(n) || w <= 0 || h <= 0 {
		return
	}
	m := sides(n, "margin")
	x, y, w, h = x+m.left, y+m.top, w-m.left-m.right, h-m.top-m.bottom
	if w <= 0 || h <= 0 {
		return
	}
	if n == r.fill && r.fillInner != nil {
		r.drawFill(c, x, y, w, h, in)
		return
	}
	switch n.Type {
	case TextNode:
		r.paintLines(c, x, y, w, h, layoutText([]span{{text: clean(n.Text), sp: in}}, w, "wrap", 0))
	case "Text":
		mx, _ := n.Num("maxLines")
		r.paintLines(c, x, y, w, h, layoutText(r.spans(n, in), w, n.Str("wrap"), int(mx)))
	case "Box", "Fragment":
		r.drawBox(n, c, x, y, w, h, in)
	case "Button":
		r.drawButton(n, c, x, y, w, h, in)
	case "Link":
		sp := in.Merge(r.c.Theme.Spec(theme.Link))
		link := ""
		if r.c.Hyperlinks {
			link = n.Str("href")
		}
		r.paintLines(c, x, y, w, h, layoutText([]span{{text: linkText(n), sp: sp, link: link}}, w, "wrap", 0))
	case "Input":
		r.drawInput(n, c, x, y, w, h, in)
	case "Select":
		r.drawSelect(n, c, x, y, w, h, in)
	case "Code":
		r.paintLines(c, x, y, w, h, r.codeLines(n, w))
	case "Markdown":
		rows := dialogs.PaneMarkdown(r.c.Theme, clean(n.Str("text")), w, 0)
		if n.Bool("dimColor") {
			for i, l := range rows {
				rows[i] = r.c.Theme.Render(theme.Subtle, ansi.Strip(l))
			}
		}
		r.paintRaw(c, x, y, w, h, rows)
		if n.Has("onLinkPress") {
			r.addControl(n, "Markdown", x, y, w, h)
		}
	case "Progress":
		r.drawProgress(n, c, x, y, w, in)
	case "Raster":
		r.drawRaster(n, c, x, y, w, h)
	case "Image":
		r.drawImage(n, c, x, y, w, h, in)
	case "Client":
		r.drawClient(n, c, x, y, w, h, in)
	case EngineNode:
		if r.c.Engine != nil {
			r.paintRaw(c, x, y, w, h, r.c.Engine(n.Ref, w))
		}
	}
}

func (r *renderer) paintLines(c *Canvas, x, y, w, h int, ls []line) {
	for i, l := range ls {
		if i >= h {
			break
		}
		cx := x
		for _, s := range l {
			cx += c.put(cx, y+i, s.text, s.sp, s.link)
			if cx >= x+w {
				break
			}
		}
	}
}

// paintRaw places pre-styled rows (the engine's own drawing, Markdown):
// each row is kept whole in its first cell.
func (r *renderer) paintRaw(c *Canvas, x, y, w, h int, rows []string) {
	for i, row := range rows {
		if i >= h || y+i >= c.H || !c.clip.contains(x, y+i) {
			continue
		}
		row = term.Truncate(row, min(w, c.clip.x+c.clip.w-x))
		rw := term.Width(row)
		if rw == 0 {
			continue
		}
		c.rows[y+i][x] = cell{g: row, w: rw, set: true}
		for k := 1; k < rw && x+k < c.W; k++ {
			c.rows[y+i][x+k] = cell{w: 0, set: true}
		}
	}
}

func (r *renderer) drawBox(n *Node, c *Canvas, x, y, w, h int, in theme.Spec) {
	th := r.c.Theme
	if bg, ok := Color(th, n.Str("backgroundColor"), true); ok {
		in.BG = bg
		c.fill(rect{x, y, w, h}, theme.Spec{BG: bg})
	}
	b, be, hasB := borderOf(n)
	if hasB {
		bsp := theme.Spec{BG: in.BG}
		if col, ok := Color(th, n.Str("borderColor"), false); ok {
			bsp.FG = col
		}
		if n.Bool("borderDimColor") {
			bsp.Faint = true
		}
		r.drawBorder(c, x, y, w, h, b, be, bsp)
	}
	p := sides(n, "padding")
	ix, iy := x+be.left+p.left, y+be.top+p.top
	iw, ih := w-be.left-be.right-p.left-p.right, h-be.top-be.bottom-p.top-p.bottom
	if iw <= 0 || ih <= 0 {
		return
	}
	saved := c.clip
	if n.Str("overflow") == "hidden" || n.Str("overflowY") == "scroll" || n.Str("overflowX") == "scroll" {
		c.clip = c.clip.intersect(rect{ix, iy, iw, ih})
	}
	defer func() { c.clip = saved }()
	kids := r.flow(n)
	if column(n) {
		if n.Str("flexDirection") == "column-reverse" {
			kids = reversed(kids)
		}
		hs := make([]int, len(kids))
		total := 0
		for i, k := range kids {
			hs[i] = r.height(k, r.childWidth(n, k, iw))
			total += hs[i]
		}
		total += gapY(n) * max(len(kids)-1, 0)
		cy := iy + justify(n.Str("justifyContent"), ih-total, len(kids), 0)
		step := justifyStep(n.Str("justifyContent"), ih-total, len(kids))
		for i, k := range kids {
			cw := r.childWidth(n, k, iw)
			cx := ix + alignOffset(n, k, iw-cw)
			r.draw(k, c, cx, cy, cw, hs[i], in)
			cy += hs[i] + gapY(n) + step
		}
	} else {
		if n.Str("flexDirection") == "row-reverse" {
			kids = reversed(kids)
		}
		ws := r.widths(kids, iw, gapX(n))
		total := gapX(n) * max(len(kids)-1, 0)
		for _, v := range ws {
			total += v
		}
		cx := ix + justify(n.Str("justifyContent"), iw-total, len(kids), 0)
		step := justifyStep(n.Str("justifyContent"), iw-total, len(kids))
		for i, k := range kids {
			kh := ih
			if a := n.Str("alignItems"); a == "flex-start" || a == "center" || a == "flex-end" {
				kh = r.height(k, ws[i])
			}
			ky := iy
			switch n.Str("alignItems") {
			case "center":
				ky += max((ih-kh)/2, 0)
			case "flex-end":
				ky += max(ih-kh, 0)
			}
			r.draw(k, c, cx, ky, ws[i], kh, in)
			cx += ws[i] + gapX(n) + step
		}
	}
	// Absolute children: placed by their offsets inside the padding box,
	// drawn over the flow.
	for _, k := range n.flatten() {
		if hidden(k) || !r.absolute(k) {
			continue
		}
		top, _ := k.Num("top")
		left, _ := k.Num("left")
		kw := r.natural(k, iw)
		if v, ok := pct(k, "width", iw); ok {
			kw = v
		}
		if right, ok := k.Num("right"); ok {
			if _, hasLeft := k.Num("left"); !hasLeft {
				left = float64(iw - kw - int(right))
			}
		}
		kh := r.height(k, kw)
		if bottom, ok := k.Num("bottom"); ok {
			if _, hasTop := k.Num("top"); !hasTop {
				top = float64(ih - kh - int(bottom))
			}
		}
		km := sides(k, "margin")
		kw += 0
		r.draw(k, c, ix+int(left), iy+int(top), max(kw, km.left+km.right+1), kh, in)
	}
}

func reversed(ns []*Node) []*Node {
	out := make([]*Node, len(ns))
	for i, n := range ns {
		out[len(ns)-1-i] = n
	}
	return out
}

func justify(mode string, free, n, _ int) int {
	if free <= 0 {
		return 0
	}
	switch mode {
	case "center":
		return free / 2
	case "flex-end":
		return free
	case "space-around":
		if n > 0 {
			return free / (2 * n)
		}
	case "space-evenly":
		return free / (n + 1)
	}
	return 0
}

func justifyStep(mode string, free, n int) int {
	if free <= 0 || n == 0 {
		return 0
	}
	switch mode {
	case "space-between":
		if n > 1 {
			return free / (n - 1)
		}
	case "space-around":
		return free / n
	case "space-evenly":
		return free / (n + 1)
	}
	return 0
}

func alignOffset(parent, k *Node, free int) int {
	if free <= 0 {
		return 0
	}
	a := k.Str("alignSelf")
	if a == "" || a == "auto" {
		a = parent.Str("alignItems")
	}
	switch a {
	case "center":
		return free / 2
	case "flex-end":
		return free
	}
	return 0
}

func (r *renderer) drawBorder(c *Canvas, x, y, w, h int, b border, e edges, sp theme.Spec) {
	if b.leftOnly {
		for i := 0; i < h; i++ {
			c.put(x, y+i, b.l, sp, "")
		}
		return
	}
	if e.top > 0 {
		row := ""
		if e.left > 0 {
			row += b.tl
		}
		row += strings.Repeat(b.t, max(w-e.left-e.right, 0))
		if e.right > 0 {
			row += b.tr
		}
		c.put(x, y, row, sp, "")
	}
	if e.bottom > 0 && h > 1 {
		row := ""
		if e.left > 0 {
			row += b.bl
		}
		row += strings.Repeat(b.b, max(w-e.left-e.right, 0))
		if e.right > 0 {
			row += b.br
		}
		c.put(x, y+h-1, row, sp, "")
	}
	for i := e.top; i < h-e.bottom; i++ {
		if e.left > 0 {
			c.put(x, y+i, b.l, sp, "")
		}
		if e.right > 0 {
			c.put(x+w-1, y+i, b.r, sp, "")
		}
	}
}

// spans flattens a Text's children into styled runs.
func (r *renderer) spans(n *Node, in theme.Spec) []span {
	sp := in
	if n.Type == "Text" {
		sp = textSpec(r.c.Theme, n, in)
	}
	var out []span
	for _, k := range n.flatten() {
		switch k.Type {
		case TextNode:
			out = append(out, span{text: clean(k.Text), sp: sp})
		case "Text":
			out = append(out, r.spans(k, sp)...)
		case "Link":
			link := ""
			if r.c.Hyperlinks {
				link = k.Str("href")
			}
			out = append(out, span{text: linkText(k), sp: sp.Merge(r.c.Theme.Spec(theme.Link)), link: link})
		default:
			// A non-text element inside a Text is drawn as its text (M7's
			// leniency: the terminal draws rather than refuses).
			if t := k.plainText(); t != "" {
				out = append(out, span{text: clean(t), sp: sp})
			}
		}
	}
	return out
}

func linkText(n *Node) string {
	if l := n.Str("label"); l != "" {
		return clean(l)
	}
	if t := n.plainText(); t != "" {
		return clean(t)
	}
	return clean(n.Str("href"))
}

// buttonSpans is a Button's face: `[ label ]` bold, `1: label` when
// plain with a hotkey; focused, bold and reversed (capture 16).
func (r *renderer) buttonSpans(n *Node, focused bool) []span {
	sp := theme.Spec{Bold: true}
	if n.Bool("dimColor") {
		sp = theme.Spec{FG: r.c.Theme.Spec(theme.Subtle).FG}
	}
	label := clean(n.Str("label"))
	if label == "" {
		label = clean(n.plainText())
	}
	face := "[ " + label + " ]"
	if n.Bool("plain") {
		face = label
		if hk := n.Str("hotkey"); hk != "" {
			face = hk + ": " + label
		}
	}
	if focused {
		sp.Bold, sp.Reverse = true, true
	}
	return []span{{text: face, sp: sp}}
}

func (r *renderer) addControl(n *Node, kind string, x, y, w, h int) {
	k := n.Key()
	if k == "" {
		if kind != "Markdown" {
			r.errs = append(r.errs, fmt.Sprintf("%s needs a key", kind))
		}
		return
	}
	if r.keys[k] {
		r.errs = append(r.errs, fmt.Sprintf("%s %q is drawn twice", kind, k))
		return
	}
	r.keys[k] = true
	r.controls = append(r.controls, Control{Key: k, Kind: kind, Node: n, X: x, Y: y, W: w, H: h,
		Hotkey: n.Str("hotkey"), Action: n.Str("action"), Role: n.Str("role"), AutoFocus: n.Bool("autoFocus"),
		Plugin: cmp.Or(n.Plugin, r.c.Plugin), Client: n.Str("__client")})
}

func (r *renderer) drawButton(n *Node, c *Canvas, x, y, w, h int, in theme.Spec) {
	focused := r.c.Focus != "" && n.Key() == r.c.Focus
	spans := r.buttonSpans(n, focused)
	for i := range spans {
		spans[i].sp.BG = in.BG
		if focused {
			spans[i].sp.BG = nil
		}
	}
	ls := layoutText(spans, w, "wrap", 0)
	r.paintLines(c, x, y, w, h, ls)
	bw := 0
	for _, l := range ls {
		bw = max(bw, l.width())
	}
	r.addControl(n, "Button", x, y, bw, min(len(ls), h))
}

func (r *renderer) inputValue(n *Node) string {
	k := n.Key()
	if v, ok := r.c.Values[k]; ok {
		return v
	}
	return n.Str("value")
}

func (r *renderer) inputRows(n *Node) int {
	rows, _ := n.Num("rows")
	if rows >= 2 {
		return int(rows)
	}
	return 1
}

// drawInput is a field: `label: ` then the value (or the placeholder in
// grey) and the submit label in grey at the row's end
// (`Note: Type a note and press Enter ⏎ add`); the focused field shows
// the caret as a reversed cell.
func (r *renderer) drawInput(n *Node, c *Canvas, x, y, w, h int, in theme.Spec) {
	th := r.c.Theme
	sub := theme.Spec{FG: th.Spec(theme.Subtle).FG, BG: in.BG}
	focused := r.c.Focus != "" && n.Key() == r.c.Focus
	cx := x
	if l := clean(n.Str("label")); l != "" {
		cx += c.put(cx, y, l+": ", theme.Spec{Bold: true, BG: in.BG}, "")
	}
	submit := clean(n.Str("submitLabel"))
	sw := 0
	if submit != "" {
		sw = term.Width(submit) + 1
	}
	room := max(x+w-cx-sw, 1)
	val := r.inputValue(n)
	rows := r.inputRows(n)
	var lines []line
	if val == "" {
		ph := clean(n.Str("placeholder"))
		lines = layoutText([]span{{text: ph, sp: sub}}, room, "truncate-end", 0)
	} else if rows > 1 {
		lines = layoutText([]span{{text: clean(val), sp: theme.Spec{BG: in.BG}}}, room, "wrap", 0)
	} else {
		v := []glyph(glyphs([]span{{text: clean(val), sp: theme.Spec{BG: in.BG}}}))
		// Keep the caret in view.
		cur := min(max(r.c.Cursor, 0), len(v))
		start := 0
		for width(v[start:cur]) >= room && start < cur {
			start++
		}
		lines = []line{fromGlyphs(cut(v[start:], room))}
		if focused {
			r.c.Cursor = cur - start
		}
	}
	r.paintLines(c, cx, y, room, min(h, rows), lines)
	if focused {
		// The caret: a reversed cell at the cursor (end of the value
		// when the value is shown whole).
		px, py := cx, y
		if val == "" {
			px = cx
		} else if rows > 1 {
			last := len(lines) - 1
			py = y + min(last, h-1)
			px = cx + lines[last].width()
		} else {
			px = cx + width(glyphs([]span{{text: clean(val)}})[:min(max(r.c.Cursor, 0), len(glyphs([]span{{text: clean(val)}})))])
		}
		if px < x+w && py < y+h && c.clip.contains(px, py) {
			cl := c.rows[py][px]
			g := cl.g
			if !cl.set || cl.w != 1 {
				g = " "
			}
			c.rows[py][px] = cell{g: g, w: 1, sp: cl.sp.Merge(theme.Spec{Reverse: true}), set: true}
		}
	}
	if submit != "" {
		c.put(x+w-sw+1, y, submit, sub, "")
	}
	r.addControl(n, "Input", x, y, w, min(h, rows))
}

// selectOption is one option of a Select.
type selectOption struct{ value, label string }

func options(n *Node) []selectOption {
	raw, _ := n.Props["options"].([]any)
	var out []selectOption
	for _, o := range raw {
		m, ok := o.(map[string]any)
		if !ok {
			continue
		}
		v, _ := m["value"].(string)
		l, _ := m["label"].(string)
		if l == "" {
			l = v
		}
		out = append(out, selectOption{v, clean(l)})
	}
	return out
}

// selectRow is a Select's closed face: `label: ‹chosen› ▾`.
func (r *renderer) selectRow(n *Node) string {
	cur := n.Str("value")
	if v, ok := r.c.Values[n.Key()]; ok {
		cur = v
	}
	label := ""
	for _, o := range options(n) {
		if o.value == cur {
			label = o.label
		}
	}
	if label == "" && len(options(n)) > 0 && cur == "" {
		label = options(n)[0].label
	}
	face := label + " ▾"
	if l := clean(n.Str("label")); l != "" {
		face = l + ": " + face
	}
	return face
}

func (r *renderer) drawSelect(n *Node, c *Canvas, x, y, w, h int, in theme.Spec) {
	th := r.c.Theme
	focused := r.c.Focus != "" && n.Key() == r.c.Focus
	sp := theme.Spec{BG: in.BG}
	if focused {
		sp = sp.Merge(theme.Spec{Reverse: true})
	}
	r.paintLines(c, x, y, w, 1, layoutText([]span{{text: r.selectRow(n), sp: sp}}, w, "truncate-end", 0))
	if focused && r.c.SelectOpen {
		cur := n.Str("value")
		if v, ok := r.c.Values[n.Key()]; ok {
			cur = v
		}
		for i, o := range options(n) {
			if 1+i >= h {
				break
			}
			lead, lsp := "  ", theme.Spec{BG: in.BG}
			if i == r.c.Highlight {
				lead, lsp = r.c.Glyphs.Prompt+" ", theme.Spec{FG: th.Spec(theme.Suggestion).FG, BG: in.BG}
			}
			mark := ""
			if o.value == cur {
				mark = " " + r.c.Glyphs.Check
			}
			r.paintLines(c, x, y+1+i, w, 1, layoutText([]span{{text: lead + o.label + mark, sp: lsp}}, w, "truncate-end", 0))
		}
	}
	r.addControl(n, "Select", x, y, w, h)
}

func gutterWidth(n *Node) int {
	if _, ok := n.Num("startLine"); !ok || n.Str("format") == "diff" {
		if n.Str("format") == "diff" {
			return 2
		}
		return 0
	}
	start, _ := n.Num("startLine")
	last := int(start) + strings.Count(n.Str("source"), "\n")
	return len(strconv.Itoa(last)) + 1
}

// codeLines draws Code: highlighted source with a gutter when startLine
// is set, or unified-diff hunks with + and - coloured.
func (r *renderer) codeLines(n *Node, w int) []line {
	th := r.c.Theme
	src := strings.TrimRight(clean(n.Str("source")), "\n")
	rows := strings.Split(src, "\n")
	mode := n.Str("wrap")
	if mode != "truncate-end" {
		mode = "wrap"
	}
	var out []line
	if n.Str("format") == "diff" {
		for _, l := range rows {
			if strings.HasPrefix(l, "---") || strings.HasPrefix(l, "+++") || strings.HasPrefix(l, `\ No newline`) {
				continue
			}
			sp := theme.Spec{}
			switch {
			case strings.HasPrefix(l, "@@"):
				sp = th.Spec(theme.Subtle)
			case strings.HasPrefix(l, "+"):
				sp = th.Spec(theme.DiffAddedBg)
			case strings.HasPrefix(l, "-"):
				sp = th.Spec(theme.DiffRemovedBg)
			}
			out = append(out, layoutText([]span{{text: l, sp: sp}}, w, mode, 0)...)
		}
		return out
	}
	start, numbered := n.Num("startLine")
	gw := gutterWidth(n)
	file := n.Str("path")
	if file == "" && n.Str("language") != "" {
		file = "x." + n.Str("language")
	}
	for i, l := range rows {
		var spans []span
		if numbered {
			spans = append(spans, span{text: fmt.Sprintf("%*d ", gw-1, int(start)+i), sp: th.Spec(theme.Subtle)})
		}
		for _, s := range highlight(l, file, th) {
			spans = append(spans, s)
		}
		out = append(out, layoutText(spans, w, mode, 0)...)
	}
	return out
}

// drawProgress is `label ████░░░░ 40%`; with no value a spinner glyph
// stands before the label.
func (r *renderer) drawProgress(n *Node, c *Canvas, x, y, w int, in theme.Spec) {
	th := r.c.Theme
	label := clean(n.Str("label"))
	val, hasVal := n.Num("value")
	cx := x
	if !hasVal {
		frames := []string{"·", "✢", "✳", "✶", "✻", "✽"}
		cx += c.put(cx, y, frames[r.c.Frame%len(frames)]+" ", theme.Spec{FG: th.Spec(theme.Accent).FG, BG: in.BG}, "")
		c.put(cx, y, label, theme.Spec{BG: in.BG}, "")
		return
	}
	mx, ok := n.Num("max")
	if !ok || mx <= 0 {
		mx = 1
	}
	frac := min(max(val/mx, 0), 1)
	text := clean(n.Str("valueText"))
	if text == "" {
		text = strconv.Itoa(int(frac*100+0.5)) + "%"
	}
	if label != "" {
		cx += c.put(cx, y, label+" ", theme.Spec{BG: in.BG}, "")
	}
	bar := x + w - cx - term.Width(text) - 1
	if bar > 0 {
		filled := int(frac*float64(bar) + 0.5)
		fill := theme.Spec{FG: th.Spec(theme.Accent).FG, BG: in.BG}
		if col, ok := Color(th, n.Str("color"), false); ok {
			fill.FG = col
		}
		cx += c.put(cx, y, strings.Repeat("█", filled), fill, "")
		cx += c.put(cx, y, strings.Repeat("░", bar-filled), theme.Spec{FG: th.Spec(theme.RateEmpty).FG, BG: in.BG}, "")
		cx += c.put(cx, y, " ", theme.Spec{BG: in.BG}, "")
	}
	c.put(cx, y, text, theme.Spec{FG: th.Spec(theme.Subtle).FG, BG: in.BG}, "")
}

// drawRaster paints a packed cell grid: base64 of little-endian uint32
// triples (codepoint, foreground 0xRRGGBB, background), 0x01000000 the
// default colour; colours rounded to the 256-colour palette.
func (r *renderer) drawRaster(n *Node, c *Canvas, x, y, w, h int) {
	cols, _ := n.Num("columns")
	rows, _ := n.Num("rows")
	raw, err := base64.StdEncoding.DecodeString(n.Str("cells"))
	if err != nil {
		return
	}
	paintCells(c, x, y, min(w, int(cols)), min(h, int(rows)), int(cols), raw)
}

// paintCells draws Raster cells (also $.ui.blit's).
func paintCells(c *Canvas, x, y, w, h, cols int, raw []byte) {
	const def = 0x01000000
	for i := 0; i+12 <= len(raw); i += 12 {
		k := i / 12
		cx, cy := k%max(cols, 1), k/max(cols, 1)
		if cx >= w || cy >= h {
			continue
		}
		cp := binary.LittleEndian.Uint32(raw[i:])
		fg := binary.LittleEndian.Uint32(raw[i+4:])
		bg := binary.LittleEndian.Uint32(raw[i+8:])
		sp := theme.Spec{}
		if fg != def && fg <= 0xFFFFFF {
			sp.FG = rgb(uint8(fg>>16), uint8(fg>>8), uint8(fg))
		}
		if bg != def && bg <= 0xFFFFFF {
			sp.BG = rgb(uint8(bg>>16), uint8(bg>>8), uint8(bg))
		}
		g := " "
		if cp >= 0x20 && cp != 0x7f && cp < 0x110000 {
			g = string(rune(cp))
		}
		if term.Width(g) != 1 {
			g = " "
		}
		c.put(x+cx, y+cy, g, sp, "")
	}
}

// drawImage shows the image's alt text in its cells: sxh draws no inline
// pictures yet, which is what Claude Code shows on a terminal without an
// image protocol.
func (r *renderer) drawImage(n *Node, c *Canvas, x, y, w, h int, in theme.Spec) {
	alt := clean(n.Str("alt"))
	sp := theme.Spec{FG: r.c.Theme.Spec(theme.Subtle).FG, BG: in.BG}
	r.paintLines(c, x, y, w, h, layoutText([]span{{text: alt, sp: sp}}, w, "wrap", 0))
}

func (r *renderer) client(n *Node, w int) (*Node, error) {
	if r.c.Client == nil {
		return nil, nil
	}
	return r.c.Client(n, w)
}

// clientError is what stands in a Client's place when its module
// failed: `my-mod: Client client/spinner.js: boom`.
func (r *renderer) clientError(n *Node, err error) string {
	mod := strings.TrimPrefix(n.Str("module"), "./")
	return fmt.Sprintf("%s: Client %s: %s", r.c.Plugin, mod, err.Error())
}

func (r *renderer) drawClient(n *Node, c *Canvas, x, y, w, h int, in theme.Spec) {
	t, err := r.client(n, w)
	if err != nil {
		sp := theme.Spec{FG: r.c.Theme.Spec(theme.Error).FG, BG: in.BG}
		r.paintLines(c, x, y, w, h, layoutText([]span{{text: r.clientError(n, err), sp: sp}}, w, "wrap", 0))
		return
	}
	if t == nil {
		return
	}
	r.draw(t, c, x, y, w, h, in)
	r.addControl(n, "Client", x, y, w, h)
}

// highlight colours one line of code with the transcript's highlighter.
func highlight(l, file string, th *theme.Theme) []span {
	var out []span
	for _, s := range transcript.HighlightLine(l, file, th) {
		out = append(out, span{text: s.Text, sp: s.Spec})
	}
	return out
}

// drawFill draws what the fill Box holds whole, on a canvas of its own,
// and shows rows FillScroll.. of it in the fill's place; its controls
// move with it.
func (r *renderer) drawFill(c *Canvas, x, y, w, h int, in theme.Spec) {
	inner := r.fillInner
	fill := r.fill
	r.fill, r.fillInner = nil, nil // the content lays out as a plain Box
	defer func() { r.fill, r.fillInner = fill, inner }()
	r.fillContent = r.height(inner, w)
	// While it holds more than shows, its last row counts the rest:
	// `↑ N more · ↓ N more` in grey (2.1.341, captures 67, 68).
	shown := h
	if r.fillContent > h && h >= 2 {
		shown = h - 1
	}
	r.fillOff = min(max(r.c.FillScroll, 0), max(r.fillContent-shown, 0))
	sub := NewCanvas(w, r.fillContent)
	first := len(r.controls)
	r.draw(inner, sub, 0, 0, w, r.fillContent, in)
	for i := first; i < len(r.controls); i++ {
		r.controls[i].X += x
		r.controls[i].Y += y - r.fillOff
	}
	c.blit(sub, x, y, r.fillOff, shown)
	if shown < h {
		c.put(x, y+shown, FillCount(r.fillOff, r.fillContent-r.fillOff-shown), theme.Spec{FG: r.c.Theme.Spec(theme.Subtle).FG, BG: in.BG}, "")
	}
}

// FillCount is the row under a fill that holds more than it shows:
// `↑ 3 more · ↓ 26 more`, each side only when rows are hidden there.
func FillCount(above, below int) string {
	var parts []string
	if above > 0 {
		parts = append(parts, fmt.Sprintf("↑ %d more", above))
	}
	if below > 0 {
		parts = append(parts, fmt.Sprintf("↓ %d more", below))
	}
	return strings.Join(parts, " · ")
}
