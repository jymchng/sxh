package history

import (
	"fmt"
	"strings"
)

// Limits of UnifiedDiff. Beyond them the diff degrades to a whole-file
// replacement instead of an exact minimal edit script.
const (
	diffMaxLines = 20_000
	diffMaxEdits = 2_000
)

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

// UnifiedDiff renders a unified diff of two text versions of path with
// the given number of context lines. An empty result means the texts are
// equal. beforeExists/afterExists select /dev/null headers for created
// and deleted files.
func UnifiedDiff(path, before, after string, beforeExists, afterExists bool, context int) string {
	if before == after && beforeExists == afterExists {
		return ""
	}
	if context < 0 {
		context = 0
	}
	a, aNL := splitLines(before)
	b, bNL := splitLines(after)
	ops := diffLines(a, b)

	var out strings.Builder
	from, to := "a/"+path, "b/"+path
	if !beforeExists {
		from = "/dev/null"
	}
	if !afterExists {
		to = "/dev/null"
	}
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", from, to)

	// Positions of the last line of each side, for the no-newline marker.
	lastA, lastB := len(a), len(b)
	i := 0
	for i < len(ops) {
		// Find the next change.
		for i < len(ops) && ops[i].kind == ' ' {
			i++
		}
		if i >= len(ops) {
			break
		}
		start := i - context
		if start < 0 {
			start = 0
		}
		// Extend the hunk while changes are within 2*context of each other.
		end := i
		last := i
		for end < len(ops) {
			if ops[end].kind != ' ' {
				last = end
			} else if end-last > 2*context {
				break
			}
			end++
		}
		stop := last + context + 1
		if stop > len(ops) {
			stop = len(ops)
		}
		// Line numbers at the hunk start.
		aLine, bLine := 0, 0
		for _, op := range ops[:start] {
			if op.kind != '+' {
				aLine++
			}
			if op.kind != '-' {
				bLine++
			}
		}
		aCount, bCount := 0, 0
		for _, op := range ops[start:stop] {
			if op.kind != '+' {
				aCount++
			}
			if op.kind != '-' {
				bCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", hunkRange(aLine, aCount), hunkRange(bLine, bCount))
		ai, bi := aLine, bLine
		for _, op := range ops[start:stop] {
			out.WriteByte(op.kind)
			out.WriteString(op.line)
			out.WriteByte('\n')
			if op.kind != '+' {
				ai++
			}
			if op.kind != '-' {
				bi++
			}
			noNL := (op.kind == '-' && ai == lastA && !aNL) ||
				(op.kind == '+' && bi == lastB && !bNL) ||
				(op.kind == ' ' && ai == lastA && bi == lastB && !aNL && !bNL)
			if noNL {
				out.WriteString("\\ No newline at end of file\n")
			}
		}
		i = stop
	}
	return out.String()
}

func hunkRange(start, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", start)
	case 1:
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, count)
}

// splitLines splits s into lines without their terminators and reports
// whether the text ends with a newline (true for the empty text).
func splitLines(s string) ([]string, bool) {
	if s == "" {
		return nil, true
	}
	nl := strings.HasSuffix(s, "\n")
	if nl {
		s = s[:len(s)-1]
	}
	return strings.Split(s, "\n"), nl
}

// diffLines computes a line edit script (Myers O(ND)). Past the limits it
// returns "delete everything, insert everything".
func diffLines(a, b []string) []diffOp {
	// Trim the common prefix and suffix first: cheap and the usual case.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ops := make([]diffOp, 0, len(a)+len(b))
	for _, l := range a[:pre] {
		ops = append(ops, diffOp{' ', l})
	}
	ops = append(ops, myers(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, diffOp{' ', l})
	}
	return ops
}

func replaceAll(a, b []string) []diffOp {
	ops := make([]diffOp, 0, len(a)+len(b))
	for _, l := range a {
		ops = append(ops, diffOp{'-', l})
	}
	for _, l := range b {
		ops = append(ops, diffOp{'+', l})
	}
	return ops
}

func myers(a, b []string) []diffOp {
	n, m := len(a), len(b)
	if n == 0 || m == 0 || n+m > diffMaxLines {
		return replaceAll(a, b)
	}
	max := n + m
	off := max + 1
	v := make([]int, 2*max+3)
	// trace[d] holds v[-d-1 .. d+1] as it was before step d.
	var trace [][]int
	found := -1
	for d := 0; d <= max && d <= diffMaxEdits; d++ {
		win := make([]int, 2*d+3)
		copy(win, v[off-d-1:off+d+2])
		trace = append(trace, win)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = d
				break
			}
		}
		if found >= 0 {
			break
		}
	}
	if found < 0 {
		return replaceAll(a, b)
	}
	// Backtrack.
	rev := make([]diffOp, 0, n+m)
	x, y := n, m
	for d := found; d >= 0; d-- {
		win := trace[d]
		at := func(k int) int { return win[k+d+1] }
		k := x - y
		var prevK int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := at(prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, diffOp{' ', a[x]})
		}
		if d > 0 {
			if x == prevX {
				y--
				rev = append(rev, diffOp{'+', b[y]})
			} else {
				x--
				rev = append(rev, diffOp{'-', a[x]})
			}
		}
		x, y = prevX, prevY
	}
	ops := make([]diffOp, len(rev))
	for i, op := range rev {
		ops[len(rev)-1-i] = op
	}
	return ops
}
