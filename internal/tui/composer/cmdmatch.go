package composer

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

// The "/" menu's matching and order, ported from Claude Code 2.1.337
// (docs/cc-parity/commands-audit.md §2). With nothing typed after the
// slash the menu lists the local commands, then the user's, the
// project's and the managed prompt commands, then every other prompt
// command (bundled and built-in prompts, plugin and MCP commands), each
// group by name. With a query, a bitap index (Claude Code's own port of
// Fuse.js: threshold 0.3, keys name ×3, display name ×2, name parts ×2,
// aliases ×2) finds the candidates, descriptions add the commands with a
// word starting with the query, and the rows are ranked by: exact name,
// exact alias, shortest name the query starts, shortest alias the query
// starts, tenth of the index score, description hits.

const descBucket = 10 // Claude Code's bucket for description-only hits

// matchThreshold is a variable so that threshold*100 is computed in
// floating point, as in JavaScript (30.000000000000004, whose ceiling is
// 31), not as an exact constant.
var matchThreshold = 0.3

// menuGroup is an item's group in the unfiltered menu.
func menuGroup(it MenuItem) int {
	if it.Source == "" && !it.Prompt {
		return 0 // local and local-jsx commands
	}
	switch it.Scope {
	case "user":
		return 1
	case "project", "local":
		return 2
	case "managed", "policy":
		return 3
	}
	return 4
}

// unfilteredOrder sorts the items as Claude Code lists them for "/".
func unfilteredOrder(items []MenuItem) []MenuItem {
	out := append([]MenuItem(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		gi, gj := menuGroup(out[i]), menuGroup(out[j])
		if gi != gj {
			return gi < gj
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// slashMatch is a ranked item and the alias the query matched ("" when
// it matched the name), shown as "/name (alias)".
type slashMatch struct {
	item  MenuItem
	alias string
}

var (
	nameSeps   = regexp.MustCompile(`[:_-]`)
	punctWords = regexp.MustCompile(`(?:^|[^a-z0-9])[a-z0-9]+(?:[^a-z0-9\s]+[a-z0-9]+)+`)
	notAlnum   = regexp.MustCompile(`[^a-z0-9]`)
)

func isAlnum(b byte) bool { return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' }

// rankSlash ranks the items for a non-empty query. items must be in the
// index order (Claude Code: prompt commands and skills first, then the
// built-ins in its own order); ties keep it.
func rankSlash(q string, items []MenuItem) []slashMatch {
	q = strings.ToLower(strings.TrimSpace(q))
	type row struct {
		idx    int
		score  float64
		bucket int
		hits   int
	}
	pat := newBitap(q)
	var rows []row
	matched := map[int]bool{}
	for i, it := range items {
		score, ok := indexScore(pat, it)
		if !ok {
			continue
		}
		matched[i] = true
		rows = append(rows, row{idx: i, score: score})
	}
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].score < rows[b].score })
	for k := range rows {
		rows[k].bucket = int(math.Floor(rows[k].score * 10))
	}
	if t := notAlnum.ReplaceAllString(q, ""); t != "" {
		for i, it := range items {
			if matched[i] {
				continue
			}
			if n := descriptionHits(t, it.Description); n > 0 {
				rows = append(rows, row{idx: i, bucket: descBucket, hits: n})
			}
		}
	}
	inf := math.MaxInt
	key := func(r row) [6]int {
		it := items[r.idx]
		name := strings.ToLower(it.Name)
		exact, aliasExact, prefix, aliasPrefix := 1, 1, inf, inf
		if name == q {
			exact = 0
		}
		if strings.HasPrefix(name, q) {
			prefix = len(name)
		}
		for _, a := range it.Aliases {
			a = strings.ToLower(a)
			if a == q {
				aliasExact = 0
			}
		}
		if a := aliasStarting(it, q); a != "" {
			aliasPrefix = len(a)
		}
		return [6]int{exact, aliasExact, prefix, aliasPrefix, r.bucket, -r.hits}
	}
	sort.SliceStable(rows, func(a, b int) bool {
		ka, kb := key(rows[a]), key(rows[b])
		for i := range ka {
			if ka[i] != kb[i] {
				return ka[i] < kb[i]
			}
		}
		return false
	})
	out := make([]slashMatch, len(rows))
	for k, r := range rows {
		it := items[r.idx]
		a := aliasStarting(it, q)
		if strings.EqualFold(a, it.Name) {
			a = ""
		}
		out[k] = slashMatch{item: it, alias: a}
	}
	return out
}

// aliasStarting is the first alias the query starts.
func aliasStarting(it MenuItem, q string) string {
	for _, a := range it.Aliases {
		if strings.HasPrefix(strings.ToLower(a), q) {
			return a
		}
	}
	return ""
}

// descriptionHits counts the distinct description words that start with
// t (Claude Code also indexes punctuated words without their punctuation,
// "auto-summarizing" as "autosummarizing").
func descriptionHits(t, desc string) int {
	d := strings.ToLower(desc)
	text := d
	for _, w := range punctWords.FindAllString(d, -1) {
		text += " " + notAlnum.ReplaceAllString(w, "")
	}
	words := map[string]bool{}
	for i := strings.Index(text, t); i >= 0; {
		end := i + len(t)
		for end < len(text) && isAlnum(text[end]) {
			end++
		}
		if i == 0 || !isAlnum(text[i-1]) {
			words[text[i:end]] = true
		}
		next := strings.Index(text[end:], t)
		if next < 0 {
			break
		}
		i = end + next
	}
	return len(words)
}

// selectsFirst reports whether the top row starts selected: the query
// (without separators) starts the name, an alias or a tail of their
// parts ("review" selects /code-review). Otherwise no row is selected
// until an arrow key moves into the list.
func selectsFirst(q string, it MenuItem) bool {
	q = strings.Join(nameSeps.Split(strings.ToLower(strings.TrimSpace(q)), -1), "")
	if q == "" {
		return false
	}
	for _, n := range append([]string{it.Name}, it.Aliases...) {
		var parts []string
		for _, p := range nameSeps.Split(strings.ToLower(n), -1) {
			if p != "" {
				parts = append(parts, p)
			}
		}
		for i := range parts {
			if strings.HasPrefix(strings.Join(parts[i:], ""), q) {
				return true
			}
		}
	}
	return false
}

// indexScore is the item's score in Claude Code's bitap index: the
// product over its matching texts of grade^(weight·norm), weights name 3,
// display name 2, each name part 2, each alias 2.
func indexScore(p *bitap, it MenuItem) (float64, bool) {
	type text struct {
		s string
		w float64
	}
	texts := []text{{it.Name, 3}, {it.Name, 2}}
	var parts []string
	for _, s := range nameSeps.Split(it.Name, -1) {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) > 1 {
		for i := len(parts) - 1; i >= 0; i-- {
			texts = append(texts, text{parts[i], 2})
		}
	}
	for i := len(it.Aliases) - 1; i >= 0; i-- {
		if strings.TrimSpace(it.Aliases[i]) != "" {
			texts = append(texts, text{it.Aliases[i], 2})
		}
	}
	score, ok := 1.0, false
	for _, t := range texts {
		d := p.grade(t.s)
		if d < 0 {
			continue
		}
		ok = true
		if d == 0 {
			d = 2.220446049250313e-16 // Number.EPSILON
		}
		score *= math.Pow(d, t.w*fieldNorm(t.s))
	}
	return score, ok
}

// fieldNorm is 1/√(words), rounded to three places.
func fieldNorm(s string) float64 {
	n := 0
	for _, w := range strings.Split(s, " ") {
		if w != "" {
			n++
		}
	}
	if n == 0 {
		return math.Inf(1)
	}
	return math.Round(1/math.Sqrt(float64(n))*1000) / 1000
}

// bitap is Claude Code's pattern (class D of its matcher module): the
// pattern in pieces of 32, each with its character masks.
type bitap struct {
	pattern string
	pieces  []bitapPiece
	row     []int32
}

type bitapPiece struct {
	text   string
	offset int
	masks  map[rune]int32
}

func newBitap(q string) *bitap {
	p := &bitap{pattern: strings.ToLower(q)}
	rs := []rune(p.pattern)
	p.row = make([]int32, len(rs)+int(math.Ceil(matchThreshold*100))+64)
	for e := 0; e < len(rs); e += 32 {
		n := max(0, min(e, len(rs)-32))
		piece := bitapPiece{text: string(rs[n:min(n+32, len(rs))]), offset: n, masks: map[rune]int32{}}
		for l, c := range []rune(piece.text) {
			piece.masks[c] |= int32(uint32(1) << uint(l))
		}
		p.pieces = append(p.pieces, piece)
	}
	return p
}

func (pc *bitapPiece) mask(c rune) int32 { return pc.masks[c] }

// grade is the text's score: 0 for the pattern itself, the mean of the
// pieces' scores when one matched, -1 when none did.
func (p *bitap) grade(s string) float64 {
	o := []rune(strings.ToLower(s))
	if string(o) == p.pattern {
		return 0
	}
	if len(p.pieces) == 0 {
		return -1
	}
	var r float64
	any := false
	for i := range p.pieces {
		n := p.locate(&p.pieces[i], o)
		any = any || n > 0
		r += math.Abs(n)
	}
	if !any {
		return -1
	}
	return r / float64(len(p.pieces))
}

// distance is the piece's smallest edit distance to a substring of
// o[from:to], over its length, stopping once it is not above stop.
func distance(pc *bitapPiece, o []rune, from, to, stop int) float64 {
	n := len([]rune(pc.text))
	g := uint(n - 1)
	var t int32 = -1
	var l int32
	a, u := n, n
	for d := from; d < to && u > stop; d++ {
		m := pc.mask(o[d])
		pp := ((m & t) + t) ^ t | m | l
		b := l | ^(pp | t)
		S := t & pp
		a += int(uint32(b)>>g&1) - int(uint32(S)>>g&1)
		if a < u {
			u = a
		}
		l = b << 1 & pp
		t = S<<1 | ^(b<<1 | pp)
	}
	return float64(u) / float64(n)
}

// locate is the piece's score in o near its expected place: errors over
// length plus a hundredth per column away; negative when it did not
// match within the threshold.
func (p *bitap) locate(pc *bitapPiece, o []rune) float64 {
	e := len([]rune(pc.text))
	n := min(pc.offset, len(o))
	g := int(math.Ceil(matchThreshold*100)) + 1
	lo, hi := max(0, n-g), min(n+g+e, len(o))
	if distance(pc, o, lo, hi, 0) > matchThreshold {
		return -1
	}
	if need := len(o) + e + 64; len(p.row) < need {
		p.row = make([]int32, need)
	}
	row := p.row
	var a int32 = int32(uint32(1) << uint(e-1))
	u := matchThreshold
	d := 1.0
	found := false
	for q := 0; q < e && float64(q)/float64(e) <= u; q++ {
		b := float64(q) / float64(e)
		S := int(math.Floor((u-b)*100)) + 1
		for b+float64(S)/100 > u {
			S--
		}
		var h int32
		if q != 0 {
			h = -1
		}
		C := max(0, n-S)
		c := min(n+S+e, len(o))
		y := row[c]
		f := int32(uint32((uint32(1)<<uint(q))-1) << uint(e-q))
		row[c] = f
		for c > C {
			c--
			x := row[c]
			f = int32((uint32(f)>>1|uint32(a))&uint32(pc.mask(o[c]))) | int32((uint32(x|y)>>1|uint32(a)|uint32(y))&uint32(h))
			row[c] = f
			y = x
			if f&1 != 0 {
				R := c - n
				if R < 0 {
					R = -R
				}
				d = b + float64(R)/100
				if R <= S {
					found = true
					u = d
					S = R
					C = max(0, n-R-1)
				}
				if c <= n {
					break
				}
			}
		}
	}
	d = math.Max(0.001, d)
	if found {
		return d
	}
	return -d
}
