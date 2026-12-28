package dialogs

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The edit/create subject of a permission prompt (captures tui/13, tui/14,
// tui/43): a numbered line diff between the dashed rules. With the
// daemon's edit hunks (tool.preview, feature edit_hunks) the numbers are
// the file's and each change has three lines of context; without them the
// diff is the tool input's old text against its new text, numbered from 1.

// paneDiffRow is one rendered diff line: kind ' ', '-' or '+'; kind 0 is
// the "..." row between two regions of the file.
type paneDiffRow struct {
	kind byte
	n    int // 1-based line number on its side (the old side for '-')
	text string
}

// paneHunk is a region of the file before and after the edit; the starts
// are 1-based line numbers.
type paneHunk struct {
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	OldLines []string `json:"old_lines"`
	NewLines []string `json:"new_lines"`
}

// maxPaneDiffCells bounds the LCS table; larger inputs show all removed
// lines then all added lines.
const maxPaneDiffCells = 1_000_000

// paneDiffContext is the unchanged lines shown on each side of a change.
const paneDiffContext = 3

// previewHunks returns the edit hunks the daemon sent for approval a's
// call (tool.preview), or nil.
func previewHunks(env Env, a *state.Approval) []paneHunk {
	if env.Session == nil || a == nil || a.CallID == "" {
		return nil
	}
	ts := env.Session.Tool(a.CallID)
	if ts == nil || len(ts.Preview) == 0 {
		return nil
	}
	var p struct {
		Edit struct {
			Hunks []paneHunk `json:"hunks"`
		} `json:"edit"`
	}
	if json.Unmarshal(ts.Preview, &p) != nil {
		return nil
	}
	return p.Edit.Hunks
}

// paneLineDiff diffs old against new line by line (common prefix and
// suffix as context, LCS in between). oldStart and newStart are the
// 1-based numbers of the first lines. A changed run lists its removed
// lines before its added lines, as Claude Code does.
func paneLineDiff(old, nw []string, oldStart, newStart int) []paneDiffRow {
	oldStart, newStart = max(oldStart, 1), max(newStart, 1)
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
		rows = append(rows, paneDiffRow{kind: ' ', n: newStart + i, text: nw[i]})
	}
	a, b := old[pre:len(old)-suf], nw[pre:len(nw)-suf]
	n, m := len(a), len(b)
	if n == 0 || m == 0 || n*m > maxPaneDiffCells {
		for i, l := range a {
			rows = append(rows, paneDiffRow{kind: '-', n: oldStart + pre + i, text: l})
		}
		for j, l := range b {
			rows = append(rows, paneDiffRow{kind: '+', n: newStart + pre + j, text: l})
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
		// A changed run collects its removals and additions apart, so
		// the removed lines always come first.
		var del, add []paneDiffRow
		flush := func() {
			rows = append(append(rows, del...), add...)
			del, add = nil, nil
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && a[i] == b[j]:
				flush()
				rows = append(rows, paneDiffRow{kind: ' ', n: newStart + pre + j, text: b[j]})
				i++
				j++
			case j < m && (i == n || lcs[i][j+1] > lcs[i+1][j]):
				add = append(add, paneDiffRow{kind: '+', n: newStart + pre + j, text: b[j]})
				j++
			default:
				del = append(del, paneDiffRow{kind: '-', n: oldStart + pre + i, text: a[i]})
				i++
			}
		}
		flush()
	}
	for k := 0; k < suf; k++ {
		ni := len(nw) - suf + k
		rows = append(rows, paneDiffRow{kind: ' ', n: newStart + ni, text: nw[ni]})
	}
	return rows
}

// paneContext keeps the changed rows and up to n unchanged rows on each
// side of them; a gap inside the rows becomes a "..." row. Rows without a
// change are returned whole.
func paneContext(rows []paneDiffRow, n int) []paneDiffRow {
	keep := make([]bool, len(rows))
	changed := false
	for i, r := range rows {
		if r.kind == ' ' {
			continue
		}
		changed = true
		for j := max(i-n, 0); j <= min(i+n, len(rows)-1); j++ {
			keep[j] = true
		}
	}
	if !changed {
		return rows
	}
	var out []paneDiffRow
	gap := false
	for i, r := range rows {
		if !keep[i] {
			gap = len(out) > 0
			continue
		}
		if gap {
			out = append(out, paneDiffRow{})
			gap = false
		}
		out = append(out, r)
	}
	return out
}

// maxPaneDiffRows is how many diff rows the pane shows before "… +N lines".
const maxPaneDiffRows = 16

// diffRows are the rows of an edit: one region per daemon hunk, or the
// tool input's old text against its new text.
func (sp spec) diffRows(hunks []paneHunk) []paneDiffRow {
	if len(hunks) == 0 {
		return paneContext(paneLineDiff(splitKeep(sp.old), splitKeep(sp.new), 1, 1), paneDiffContext)
	}
	var rows []paneDiffRow
	for i, h := range hunks {
		if i > 0 {
			rows = append(rows, paneDiffRow{})
		}
		rows = append(rows, paneContext(paneLineDiff(h.OldLines, h.NewLines, h.OldStart, h.NewStart), paneDiffContext)...)
	}
	return rows
}

// render draws the file subject: numbered lines with diff backgrounds (`-`
// removed, `+` added), or the new file's numbered content for a create.
// hunks are the daemon's edit hunks for the call (nil without them).
func (sp spec) render(th *theme.Theme, w int, hunks []paneHunk) []string {
	var out []string
	var rows []paneDiffRow
	// A Write over an existing file is the diff against it (Claude Code
	// 2.1.358, live: "Overwrite file", the diff one column in, "Do you
	// want to overwrite a.txt?"); the daemon sends the hunks.
	over := sp.create && len(hunks) > 0
	if sp.create && !over {
		for i, l := range splitKeep(sp.new) {
			rows = append(rows, paneDiffRow{kind: ' ', n: i + 1, text: l})
		}
	} else {
		rows = sp.diffRows(hunks)
	}
	maxN := 1
	for _, r := range rows {
		maxN = max(maxN, r.n)
	}
	digits := len(fmt.Sprint(maxN))
	// The rows as the conversation draws a diff (Claude Code 2.1.358,
	// live): the same gutter, bands, syntax colours and word emphasis;
	// a new file's lines one column in, without a marker.
	drawn := make([]transcript.DiffRow, len(rows))
	for i, r := range rows {
		kind := r.kind
		if sp.create && !over {
			kind = 0
		}
		drawn[i] = transcript.DiffRow{Kind: kind, N: r.n, Text: term.Sanitize(transcript.LeadingTabs(r.text), term.ToolOutput)}
	}
	indent := 0
	if sp.create {
		indent = 1
	}
	lines := transcript.DiffRowLines(th, sp.path, drawn, digits, indent, max1(w-indent))
	for i, r := range rows {
		if i == maxPaneDiffRows {
			out = append(out, " "+th.Render(theme.Subtle, fmt.Sprintf("… +%d lines", len(rows)-maxPaneDiffRows)))
			break
		}
		if r.kind == 0 {
			out = append(out, " "+th.Render(theme.Subtle, strings.Repeat(" ", max(digits-3, 0))+"..."))
			continue
		}
		out = append(out, lines[i]...)
	}
	return out
}

func splitKeep(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
