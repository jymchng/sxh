package app

import (
	"math"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// The ranking of Claude Code 2.1.339's "@" list (its function oit): the
// files the file index found score rank/count (×1.05 for a path that
// contains "test", at most 1); the MCP resources and agents are searched
// with Claude Code's Fuse-like scorer (ccSearch: threshold 0.6, keys
// displayText 2, name 3, server 1, description 1, agentType 3,
// uriTemplate 2, at most 15 results), an MCP resource adding 0.15 to its
// score; everything is sorted by score, lowest first, files first on a
// tie, and cut to 15.

// mentionLimit is Claude Code's eQ.
const mentionLimit = 15

// mentionSource is an agent or MCP resource with the fields Claude Code
// searches.
type mentionSource struct {
	kind        string // composer.MentionAgent or composer.MentionMCP
	displayText string
	description string // already cut to 60 columns
	name        string // MCP resources: name or uri
	server      string // MCP resources
	agentType   string // agents
}

// ccKeys are Claude Code's keys and weights (not normalised).
var ccKeys = []struct {
	weight float64
	get    func(*mentionSource) string
}{
	{2, func(s *mentionSource) string { return s.displayText }},
	{3, func(s *mentionSource) string { return s.name }},
	{1, func(s *mentionSource) string { return s.server }},
	{1, func(s *mentionSource) string { return s.description }},
	{3, func(s *mentionSource) string { return s.agentType }},
	{2, func(*mentionSource) string { return "" }}, // uriTemplate
}

type fuseResult struct {
	idx   int
	score float64
}

const (
	ccThreshold = 0.6
	ccEpsilon   = 2.220446049250313e-16 // Number.EPSILON
)

// fuseSearch is Claude Code's wen.search: every non-blank key text is
// graded (ccGrade); an item's score is the product of grade^(weight ×
// norm) over its matching texts, norm being 1/sqrt(words) to three
// decimals; best first, ties in item order, at most limit.
func fuseSearch(items []mentionSource, pattern string, limit int) []fuseResult {
	g := newCCPattern(pattern)
	var out []fuseResult
	for i := range items {
		matched, score := false, 1.0
		for _, k := range ccKeys {
			v := k.get(&items[i])
			if strings.TrimSpace(v) == "" {
				continue
			}
			d := g.grade(v)
			if d < 0 {
				continue
			}
			if !matched {
				matched = true
			}
			if d == 0 {
				d = ccEpsilon
			}
			score *= math.Pow(d, k.weight*ccNorm(v))
		}
		if matched {
			out = append(out, fuseResult{idx: i, score: score})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].score < out[b].score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func ccNorm(v string) float64 {
	h := 0
	for c := 0; c < len(v); {
		y := strings.IndexByte(v[c:], ' ')
		if y != 0 {
			h++
		}
		if y < 0 {
			break
		}
		c += y + 1
	}
	return math.Round(1/math.Sqrt(float64(h))*1000) / 1000
}

// ccPiece is a 32-character piece of the pattern with its letter masks
// (bit l for the character at l).
type ccPiece struct {
	text   []rune
	offset int
	masks  map[rune]uint32
}

type ccPattern struct {
	pattern string
	pieces  []ccPiece
}

func newCCPattern(p string) *ccPattern {
	lp := strings.ToLower(p)
	rs := []rune(lp)
	g := &ccPattern{pattern: lp}
	for e := 0; e < len(rs); e += 32 {
		n := max(0, min(e, len(rs)-32))
		end := min(n+32, len(rs))
		pc := ccPiece{text: rs[n:end], offset: n, masks: map[rune]uint32{}}
		for l, r := range pc.text {
			pc.masks[r] |= 1 << l
		}
		g.pieces = append(g.pieces, pc)
	}
	return g
}

// grade is Claude Code's D.grade: 0 for the pattern itself, else the
// mean of the pieces' match scores, -1 when no piece matches.
func (g *ccPattern) grade(s string) float64 {
	o := []rune(strings.ToLower(s))
	if string(o) == g.pattern {
		return 0
	}
	r, any := 0.0, false
	for _, pc := range g.pieces {
		n := ccLocate(&pc, o, ccThreshold)
		if n > 0 {
			any = true
		}
		r += math.Abs(n)
	}
	if !any {
		return -1
	}
	return r / float64(len(g.pieces))
}

// ccEdits is Claude Code's T: Myers' bit-parallel edit distance of the
// piece against o[r:i], the smallest over end positions, over the piece
// length (stops once it is at most e).
func ccEdits(pc *ccPiece, o []rune, r, i int, e float64) float64 {
	n := len(pc.text)
	g := uint(n - 1)
	t, l := ^uint32(0), uint32(0)
	a, u := n, n
	for d := r; d < i && float64(u) > e; d++ {
		m := pc.masks[o[d]]
		p := (((m & t) + t) ^ t) | m | l
		b := l | ^(p | t)
		S := t & p
		a += int((b>>g)&1) - int((S>>g)&1)
		if a < u {
			u = a
		}
		l = (b << 1) & p
		t = (S << 1) | ^((b << 1) | p)
	}
	return float64(u) / float64(n)
}

// ccLocate is Claude Code's I: the best match of the piece near its
// offset, errors/length + distance/100, negative when none is within
// the threshold.
func ccLocate(pc *ccPiece, o []rune, thr float64) float64 {
	e := len(pc.text)
	n := min(pc.offset, len(o))
	g := int(math.Ceil(thr*100)) + 1
	t := max(0, n-g)
	l := min(n+g+e, len(o))
	if ccEdits(pc, o, t, l, 0) > thr {
		return -1
	}
	row := make([]uint32, len(o)+e+g+2)
	a := uint32(1) << (e - 1)
	u, d, m := thr, 1.0, false
	for p := 0; p < e && float64(p)/float64(e) <= u; p++ {
		b := float64(p) / float64(e)
		S := int(math.Floor((u-b)*100)) + 1
		for b+float64(S)/100 > u {
			S--
		}
		var h uint32
		if p != 0 {
			h = ^uint32(0)
		}
		C := max(0, n-S)
		c := min(n+S+e, len(o))
		y := row[c]
		f := ((uint32(1) << p) - 1) << (e - p)
		row[c] = f
		for c > C {
			c--
			x := row[c]
			f = (((f >> 1) | a) & pc.masks[o[c]]) | ((((x | y) >> 1) | a | y) & h)
			row[c] = f
			y = x
			if f&1 != 0 {
				R := c - n
				if R < 0 {
					R = -R
				}
				d = b + float64(R)/100
				if R <= S {
					m, u, S = true, d, R
					C = max(0, n-R-1)
				}
				if c <= n {
					break
				}
			}
		}
	}
	d = math.Max(0.001, d)
	if m {
		return d
	}
	return -d
}

// ccTruncate is Claude Code's Nt: s cut to w columns with "…" as the
// last one.
func ccTruncate(s string, w int) string {
	if term.Width(s) <= w {
		return s
	}
	if w <= 1 {
		return "…"
	}
	return term.TruncateWith(s, w-1, "") + "…"
}
