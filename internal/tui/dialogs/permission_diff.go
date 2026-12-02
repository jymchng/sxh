package dialogs

import (
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The edit/create subject of a permission prompt (captures tui/13, tui/14,
// tui/43): a numbered line diff of the tool input between the dashed
// rules. Line numbers are relative to the snippet: the daemon does not
// report file offsets.

// paneDiffRow is one rendered diff line: kind ' ', '-' or '+'.
type paneDiffRow struct {
	kind byte
	n    int // 1-based line number on its side
	text string
}

// maxPaneDiffCells bounds the LCS table; larger inputs show all removed
// lines then all added lines.
const maxPaneDiffCells = 1_000_000

// paneLineDiff diffs old against new line by line (common prefix and
// suffix as context, LCS in between).
func paneLineDiff(old, nw []string) []paneDiffRow {
	pre := 0
	for pre < len(old) && pre < len(nw) && old[pre] == nw[pre] {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(nw)-pre && old[len(old)-1-suf] == nw[len(nw)-1-suf] {
		suf++
	}
	var rows []paneDiffRow
	for i := 0; i < pre; i++ {
		rows = append(rows, paneDiffRow{kind: ' ', n: i + 1, text: nw[i]})
	}
	a, b := old[pre:len(old)-suf], nw[pre:len(nw)-suf]
	n, m := len(a), len(b)
	if n == 0 || m == 0 || n*m > maxPaneDiffCells {
		for i, l := range a {
			rows = append(rows, paneDiffRow{kind: '-', n: pre + i + 1, text: l})
		}
		for j, l := range b {
			rows = append(rows, paneDiffRow{kind: '+', n: pre + j + 1, text: l})
		}
	} else {
		// lcs[i][j] = LCS length of a[i:], b[j:].
		lcs := make([][]int, n+1)
		for i := range lcs {
			lcs[i] = make([]int, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if a[i] == b[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else {
					lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && a[i] == b[j]:
				rows = append(rows, paneDiffRow{kind: ' ', n: pre + j + 1, text: b[j]})
				i++
				j++
			case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
				rows = append(rows, paneDiffRow{kind: '+', n: pre + j + 1, text: b[j]})
				j++
			default:
				rows = append(rows, paneDiffRow{kind: '-', n: pre + i + 1, text: a[i]})
				i++
			}
		}
	}
	for k := 0; k < suf; k++ {
		ni := len(nw) - suf + k
		rows = append(rows, paneDiffRow{kind: ' ', n: ni + 1, text: nw[ni]})
	}
	return rows
}

// maxPaneDiffRows is how many diff rows the pane shows before "… +N lines".
const maxPaneDiffRows = 16

// render draws the file subject: numbered lines with diff backgrounds (`-` removed, `+` added), or the new file's
// numbered content for a create.
func (sp spec) render(th *theme.Theme, w int) []string {
	var out []string
	var rows []paneDiffRow
	if sp.create {
		for i, l := range splitKeep(sp.new) {
			rows = append(rows, paneDiffRow{kind: ' ', n: i + 1, text: l})
		}
	} else {
		rows = paneLineDiff(splitKeep(sp.old), splitKeep(sp.new))
	}
	maxN := 1
	for _, r := range rows {
		maxN = max(maxN, r.n)
	}
	digits := len(fmt.Sprint(maxN))
	for i, r := range rows {
		if i == maxPaneDiffRows {
			out = append(out, " "+th.Render(theme.Subtle, fmt.Sprintf("… +%d lines", len(rows)-maxPaneDiffRows)))
			break
		}
		var prefix string
		if sp.create {
			prefix = fmt.Sprintf("  %*d ", digits, r.n)
		} else {
			prefix = fmt.Sprintf(" %*d %c", digits, r.n, r.kind)
		}
		text := term.Sanitize(r.text, term.ToolOutput)
		avail := max1(w - term.Width(prefix))
		lines := term.Wrap(text, avail)
		if len(lines) == 0 {
			lines = []string{""}
		}
		for li, l := range lines {
			p := prefix
			if li > 0 {
				p = strings.Repeat(" ", term.Width(prefix))
			}
			row := p + l
			switch r.kind {
			case '-':
				out = append(out, th.RenderMerged(term.PadRight(row, w), theme.DiffRemovedBg))
			case '+':
				out = append(out, th.RenderMerged(term.PadRight(row, w), theme.DiffAddedBg))
			default:
				out = append(out, row)
			}
		}
	}
	return out
}

func splitKeep(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
