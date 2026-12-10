package mods

import (
	"strings"

	"github.com/rivo/uniseg"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// span is a run of text in one style.
type span struct {
	text string
	sp   theme.Spec
	link string
}

type line []span

func (l line) width() int {
	w := 0
	for _, s := range l {
		w += uniseg.StringWidth(s.text)
	}
	return w
}

// glyph is one grapheme of a span.
type glyph struct {
	g    string
	w    int
	sp   theme.Spec
	link string
}

func glyphs(spans []span) []glyph {
	var out []glyph
	for _, s := range spans {
		g := uniseg.NewGraphemes(s.text)
		for g.Next() {
			str := g.Str()
			w := g.Width()
			if str == "\t" {
				str, w = " ", 1
			}
			if str == "\n" || str == "\r\n" {
				out = append(out, glyph{g: "\n"})
				continue
			}
			if w == 0 {
				continue
			}
			out = append(out, glyph{g: str, w: w, sp: s.sp, link: s.link})
		}
	}
	return out
}

func fromGlyphs(gs []glyph) line {
	var l line
	for _, g := range gs {
		if n := len(l); n > 0 && l[n-1].sp == g.sp && l[n-1].link == g.link {
			l[n-1].text += g.g
			continue
		}
		l = append(l, span{text: g.g, sp: g.sp, link: g.link})
	}
	return l
}

func width(gs []glyph) int {
	w := 0
	for _, g := range gs {
		w += g.w
	}
	return w
}

// paragraphs splits glyphs at newlines.
func paragraphs(gs []glyph) [][]glyph {
	out := [][]glyph{nil}
	for _, g := range gs {
		if g.g == "\n" {
			out = append(out, nil)
			continue
		}
		out[len(out)-1] = append(out[len(out)-1], g)
	}
	return out
}

// naturalWidth is the widest paragraph.
func naturalWidth(spans []span) int {
	w := 0
	for _, p := range paragraphs(glyphs(spans)) {
		w = max(w, width(p))
	}
	return w
}

// layoutText lays spans out at width w by a Text's wrap mode, with at
// most maxLines rows (0: no limit; the last row then ends in "…").
func layoutText(spans []span, w int, mode string, maxLines int) []line {
	if w <= 0 {
		return nil
	}
	var out []line
	for _, p := range paragraphs(glyphs(spans)) {
		switch mode {
		case "truncate", "truncate-end", "end":
			out = append(out, fromGlyphs(truncEnd(p, w)))
		case "truncate-start":
			out = append(out, fromGlyphs(truncStart(p, w)))
		case "truncate-middle", "middle":
			out = append(out, fromGlyphs(truncMiddle(p, w)))
		case "clip":
			out = append(out, fromGlyphs(cut(p, w)))
		default:
			for _, r := range wrapGlyphs(p, w) {
				out = append(out, fromGlyphs(r))
			}
		}
	}
	if maxLines > 0 && len(out) > maxLines {
		last := glyphs(out[maxLines-1])
		out = out[:maxLines]
		ell := glyph{g: "…", w: 1}
		if len(last) > 0 {
			ell.sp = last[len(last)-1].sp
		}
		for width(last)+1 > w && len(last) > 0 {
			last = last[:len(last)-1]
		}
		out[maxLines-1] = fromGlyphs(append(last, ell))
	}
	return out
}

func cut(p []glyph, w int) []glyph {
	n, used := 0, 0
	for n < len(p) && used+p[n].w <= w {
		used += p[n].w
		n++
	}
	return p[:n]
}

func ellipsis(near []glyph) glyph {
	e := glyph{g: "…", w: 1}
	if len(near) > 0 {
		e.sp = near[0].sp
	}
	return e
}

func truncEnd(p []glyph, w int) []glyph {
	if width(p) <= w {
		return p
	}
	head := cut(p, w-1)
	return append(append([]glyph{}, head...), ellipsis(p[len(head):]))
}

func truncStart(p []glyph, w int) []glyph {
	if width(p) <= w {
		return p
	}
	i, used := len(p), 0
	for i > 0 && used+p[i-1].w <= w-1 {
		used += p[i-1].w
		i--
	}
	return append([]glyph{ellipsis(p)}, p[i:]...)
}

func truncMiddle(p []glyph, w int) []glyph {
	if width(p) <= w {
		return p
	}
	room := w - 1
	headW := (room + 1) / 2
	head := cut(p, headW)
	tailW := room - width(head)
	i, used := len(p), 0
	for i > len(head) && used+p[i-1].w <= tailW {
		used += p[i-1].w
		i--
	}
	out := append(append([]glyph{}, head...), ellipsis(p[len(head):]))
	return append(out, p[i:]...)
}

// wrapGlyphs word-wraps one paragraph at w: a break drops the space it
// falls on, and a word wider than the row is cut hard (Ink's wrap-ansi
// with hard: true; capture 54's JSON line breaks mid-word).
func wrapGlyphs(p []glyph, w int) [][]glyph {
	if len(p) == 0 {
		return [][]glyph{nil}
	}
	var rows [][]glyph
	var cur []glyph
	curW := 0
	i := 0
	for i < len(p) {
		if p[i].g == " " {
			// A run of spaces.
			j := i
			for j < len(p) && p[j].g == " " {
				j++
			}
			sp := p[i:j]
			if curW+width(sp) > w {
				// The break falls in the spaces: they are dropped.
				if len(cur) > 0 || len(rows) == 0 {
					rows = append(rows, cur)
				}
				cur, curW = nil, 0
				i = j
				continue
			}
			cur = append(cur, sp...)
			curW += width(sp)
			i = j
			continue
		}
		j := i
		for j < len(p) && p[j].g != " " {
			j++
		}
		word := p[i:j]
		ww := width(word)
		if curW+ww <= w {
			cur = append(cur, word...)
			curW += ww
			i = j
			continue
		}
		if curW > 0 && ww <= w {
			rows = append(rows, trimRight(cur))
			cur, curW = nil, 0
			continue
		}
		// Hard-cut the word across rows.
		for _, g := range word {
			if curW+g.w > w {
				rows = append(rows, cur)
				cur, curW = nil, 0
			}
			cur = append(cur, g)
			curW += g.w
		}
		i = j
	}
	rows = append(rows, cur)
	return rows
}

func trimRight(gs []glyph) []glyph {
	for len(gs) > 0 && gs[len(gs)-1].g == " " {
		gs = gs[:len(gs)-1]
	}
	return gs
}

// clean makes a mod's text safe for the terminal: control characters
// other than newline and tab are dropped (term.Sanitize).
func clean(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool {
		return r < 0x20 && r != '\n' && r != '\t' || r == 0x7f || r == 0x1b || term.IsBidiControl(r)
	}) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || term.IsBidiControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
