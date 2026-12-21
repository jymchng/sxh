package statusline

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The notifications row (Claude Code 2.1.336): the row right above the
// composer's top rule, blank when there is nothing to say. Notices
// (toasts such as `ctrl+y to paste deleted text`, `esc again to clear`,
// command results) sit right-aligned on it, followed by the goal
// indicator `◎ /goal active (<elapsed>)` after a dim ` · `. Claude Code
// draws them in one flex row aligned to the end: the notices shrink
// (truncated), the goal never does. The footer below the composer keeps
// the mode and the key hints.

// NoticeRows renders the notifications row for toast and the goal at
// width w: nil when there is nothing to show, else one row. A toast too
// long for the row is cut with "…" and keeps a 2-column left margin, as
// Claude Code 2.1.341 draws it (live at 120 columns: "  No MCP servers
// loaded. … run `claude …", 116 cells of text); only a terminal too
// narrow for a toast beside the goal puts the toast on a row of its own
// above it. Each row is at most w cells, right-aligned with a 2-column
// right margin.
func NoticeRows(c Ctx, toast string, w int) []string {
	const margin = 2
	avail := w - margin
	if avail < 1 {
		return nil
	}
	goal, _ := goalSegment(c)
	t := term.Sanitize(toast, term.Inline)
	warn := ""
	if t == "" {
		// The context warning is a lasting notice: a toast shows over
		// it (Claude Code queues it at medium priority).
		warn = ContextWarning(c)
		if warn == "" {
			warn = LargeWorkflowWarning(c)
		}
		// The auto-updater's line sits beside the warnings (Claude
		// Code draws it in the same right-aligned area).
		if u := UpdaterNotice(c); u != "" {
			if warn != "" {
				warn += c.Theme.Render(theme.Subtle, sep)
			}
			warn += u
		}
	}
	if t == "" && goal == "" && warn == "" {
		return nil
	}
	gw := term.Width(goal)
	if gw > avail {
		goal, gw = term.Truncate(goal, avail), min(gw, avail)
	}
	if t == "" {
		if warn == "" {
			return []string{right(goal, w)}
		}
		room := avail
		if goal != "" {
			room -= gw + term.Width(sep)
		}
		if room < 1 {
			return []string{right(goal, w)}
		}
		return []string{right(term.Truncate(warn, room)+withGoal(c, goal), w)}
	}
	sepw := 0
	if goal != "" {
		sepw = term.Width(sep)
	}
	room := avail - gw - sepw
	if room < minToast && goal != "" {
		// Too narrow for both on a row: the goal keeps the last row and
		// the toast takes the row above it.
		rows := toastRows(c, t, avail)
		return append(rows, right(goal, w))
	}
	if term.Width(t) > room-margin {
		t = term.TruncateWith(t, max(room-margin, 1), "…")
	}
	return []string{right(toned(c, t)+withGoal(c, goal), w)}
}

// toastRows wraps the toast to at most maxToastRows rows of room cells,
// the last one cut with "…"; each row is styled, not yet aligned.
func toastRows(c Ctx, t string, room int) []string {
	rows := wrapRows(t, room)
	if len(rows) > maxToastRows {
		last := strings.Join(rows[maxToastRows-1:], " ")
		rows = append(rows[:maxToastRows-1], term.TruncateWith(last, max(room, 1), "…"))
	}
	for i, r := range rows {
		if i == 0 {
			rows[i] = toned(c, r)
			continue
		}
		rows[i] = c.Theme.Render(theme.Subtle, r)
	}
	return rows
}

// toned styles a notice row: dim, with the notice's leading words in
// their own colour (Ctx.ToastLead) when the row starts with them.
func toned(c Ctx, row string) string {
	if lead := c.ToastLead; lead != "" && strings.HasPrefix(row, lead) {
		return c.Theme.Render(c.ToastTone, lead) + c.Theme.Render(theme.Subtle, row[len(lead):])
	}
	if lead := c.ToastLead; lead != "" && strings.HasSuffix(row, "…") && strings.HasPrefix(lead, strings.TrimSuffix(row, "…")) {
		// A coloured notice cut inside its coloured words (the hook
		// wake-limit notice is one long warning).
		return c.Theme.Render(c.ToastTone, row)
	}
	return c.Theme.Render(theme.Subtle, row)
}

func withGoal(c Ctx, goal string) string {
	if goal == "" {
		return ""
	}
	return c.Theme.Render(theme.Subtle, sep) + goal
}

// right aligns s to the right edge of w cells, leaving a 2-column margin.
func right(s string, w int) string {
	pad := w - 2 - term.Width(s)
	if pad < 0 {
		return term.Truncate(s, w)
	}
	return strings.Repeat(" ", pad) + s
}

// ValLargeWorkflow is "1" while a running dynamic workflow of the
// session is over a size cap (the app computes it).
const ValLargeWorkflow = "workflows.large"

// LargeWorkflowText is Claude Code 2.1.337's notice (`$Te`).
const LargeWorkflowText = "Large workflow · /workflows to stop"

// LargeWorkflowWarning is the lasting notice of a large workflow: a
// pinned warning of medium priority in Claude Code (key
// workflow-size-warning), so a toast and the context warning show over
// it. "" when no run is large.
func LargeWorkflowWarning(c Ctx) string {
	if c.Val(ValLargeWorkflow) != "1" {
		return ""
	}
	return c.Theme.Render(theme.Warning, LargeWorkflowText)
}
