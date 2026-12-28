package transcript

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// A small line-level LCS diff (no external dependency), plus word-level
// emphasis for a removed line paired with its replacement.

// diffOp is one diff line: kind is ' ' (context), '-' or '+'. oldN and
// newN are 0-based indexes into the old and new line slices (-1 when the
// line does not exist on that side).
type diffOp struct {
	kind       byte
	text       string
	oldN, newN int
	// words marks emphasised byte ranges of text (changed words).
	words [][2]int
}

// maxDiffCells bounds the LCS table; bigger inputs (after trimming the
// common prefix and suffix) are shown as all removed then all added.
const maxDiffCells = 4_000_000

// lineDiff diffs a against b line by line.
func lineDiff(a, b []string) []diffOp {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var ops []diffOp
	for i := 0; i < pre; i++ {
		ops = append(ops, diffOp{kind: ' ', text: a[i], oldN: i, newN: i})
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	ops = append(ops, lcsOps(ma, mb, pre, pre)...)
	for i := 0; i < suf; i++ {
		oi, ni := len(a)-suf+i, len(b)-suf+i
		ops = append(ops, diffOp{kind: ' ', text: a[oi], oldN: oi, newN: ni})
	}
	markWords(ops)
	return ops
}

func lcsOps(a, b []string, oa, ob int) []diffOp {
	n, m := len(a), len(b)
	var ops []diffOp
	if n == 0 || m == 0 || n*m > maxDiffCells {
		for i, l := range a {
			ops = append(ops, diffOp{kind: '-', text: l, oldN: oa + i, newN: -1})
		}
		for j, l := range b {
			ops = append(ops, diffOp{kind: '+', text: l, oldN: -1, newN: ob + j})
		}
		return ops
	}
	// dp[i][j] = LCS length of a[i:] and b[j:].
	dp := make([][]int32, n+1)
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, diffOp{kind: ' ', text: a[i], oldN: oa + i, newN: ob + j})
			i++
			j++
		case j < m && (i == n || dp[i][j+1] > dp[i+1][j]):
			ops = append(ops, diffOp{kind: '+', text: b[j], oldN: -1, newN: ob + j})
			j++
		default:
			ops = append(ops, diffOp{kind: '-', text: a[i], oldN: oa + i, newN: -1})
			i++
		}
	}
	return normaliseRuns(ops)
}

// normaliseRuns orders each change run as removals then additions, so a
// replaced block reads "- - + +" and lines can be paired for word emphasis.
func normaliseRuns(ops []diffOp) []diffOp {
	out := make([]diffOp, 0, len(ops))
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			out = append(out, ops[i])
			i++
			continue
		}
		j := i
		for j < len(ops) && ops[j].kind != ' ' {
			j++
		}
		for _, op := range ops[i:j] {
			if op.kind == '-' {
				out = append(out, op)
			}
		}
		for _, op := range ops[i:j] {
			if op.kind == '+' {
				out = append(out, op)
			}
		}
		i = j
	}
	return out
}

// markWords pairs the k-th removed line of a change run with its k-th
// added line and marks the words that differ, when the two lines are
// similar enough for the emphasis to help.
func markWords(ops []diffOp) {
	for i := 0; i < len(ops); {
		if ops[i].kind != '-' {
			i++
			continue
		}
		j := i
		for j < len(ops) && ops[j].kind == '-' {
			j++
		}
		k := j
		for k < len(ops) && ops[k].kind == '+' {
			k++
		}
		for p := 0; p < j-i && p < k-j; p++ {
			o, n := &ops[i+p], &ops[j+p]
			o.words, n.words = wordDiff(o.text, n.text)
		}
		i = k
	}
}

// wordDiff returns the changed byte ranges of a and b, or nil when the
// lines share too little for word emphasis to be useful.
func wordDiff(a, b string) (ra, rb [][2]int) {
	ta, tb := tokens(a), tokens(b)
	if len(ta)*len(tb) > 250_000 {
		return nil, nil
	}
	n, m := len(ta), len(tb)
	dp := make([][]int32, n+1)
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[ta[i][0]:ta[i][1]] == b[tb[j][0]:tb[j][1]] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	keepA, keepB := make([]bool, n), make([]bool, m)
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[ta[i][0]:ta[i][1]] == b[tb[j][0]:tb[j][1]]:
			keepA[i], keepB[j] = true, true
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	// Claude Code's rule (2.1.337 bundle, the same live in 2.1.358): no
	// word emphasis when more than 0.4 of the two lines' characters
	// changed ("line two" to "line two with more words" has none).
	changedLen := 0
	for i, t := range ta {
		if !keepA[i] {
			changedLen += utf8.RuneCountInString(a[t[0]:t[1]])
		}
	}
	for j, t := range tb {
		if !keepB[j] {
			changedLen += utf8.RuneCountInString(b[t[0]:t[1]])
		}
	}
	if total := utf8.RuneCountInString(a) + utf8.RuneCountInString(b); total > 0 && float64(changedLen)/float64(total) > wordDiffMaxChange {
		return nil, nil
	}
	return changed(ta, keepA), changed(tb, keepB)
}

// wordDiffMaxChange is the share of changed characters past which a
// pair of lines gets no word emphasis.
const wordDiffMaxChange = 0.4

// changed merges the ranges of tokens not kept into contiguous ranges.
func changed(toks [][2]int, keep []bool) [][2]int {
	var out [][2]int
	for i, t := range toks {
		if keep[i] {
			continue
		}
		if len(out) > 0 && out[len(out)-1][1] == t[0] {
			out[len(out)-1][1] = t[1]
			continue
		}
		out = append(out, t)
	}
	return out
}

// tokens splits s into words (letters, digits, '_'), runs of spaces and
// single other characters, as byte ranges.
func tokens(s string) [][2]int {
	var out [][2]int
	class := func(r rune) int {
		switch {
		case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			return 1
		case unicode.IsSpace(r):
			return 2
		}
		return 0
	}
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		c := class(r)
		j := i + n
		if c != 0 {
			for j < len(s) {
				r2, n2 := utf8.DecodeRuneInString(s[j:])
				if class(r2) != c {
					break
				}
				j += n2
			}
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

// splitLines splits file text into lines; a final newline does not start
// an extra empty line, and empty text is no lines.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
