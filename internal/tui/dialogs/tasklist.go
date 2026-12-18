package dialogs

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The task list panel of Claude Code 2.1.337 (TaskCreate/TaskUpdate;
// bundle tHs, ct, nHs). Under the spinner while a turn runs:
//
//	✶ Writing alpha file… (28s · ↓ 216 tokens)
//	  ⎿  ◼ Write alpha file
//	     ◻ Write beta file
//
// and on its own when idle:
//
//	  1/3 tasks done · 1 in progress
//	  ✔ Write alpha file
//	  ◼ Write beta file
//	  ◻ Write gamma file › blocked by #2

// TaskRecentlyDone is how long a completed task stays at the top of an
// overflowing panel (Claude Code's 30000 ms).
const TaskRecentlyDone = 30 * time.Second

// TaskPanelRows is how many tasks an overflowing panel shows for a
// terminal of the given height: none up to 10 rows, else rows-14
// clamped to 3..5.
func TaskPanelRows(rows int) int {
	if rows <= 10 {
		return 0
	}
	return min(5, max(3, rows-14))
}

func taskIDLess(a, b string) int {
	x, err1 := strconv.Atoi(a)
	y, err2 := strconv.Atoi(b)
	if err1 == nil && err2 == nil {
		return x - y
	}
	return strings.Compare(a, b)
}

// TaskLine renders one task: ✔ (success, struck through, dim), ◼
// (accent, bold) or ◻ (dim when blocked), then " › blocked by #2" for
// its open blockers. cols is the terminal width.
func TaskLine(th *theme.Theme, g *term.GlyphSet, t state.Task, open map[string]bool, cols int) string {
	var blockers []string
	for _, id := range t.BlockedBy {
		if open[id] {
			blockers = append(blockers, id)
		}
	}
	slices.SortFunc(blockers, taskIDLess)
	subject := term.Truncate(term.Sanitize(t.Subject, term.Inline), max(15, cols-15))
	dim := t.Status == state.TaskCompleted || len(blockers) > 0
	var icon, text string
	switch t.Status {
	case state.TaskCompleted:
		icon = th.Render(theme.Success, g.Check+" ")
	case state.TaskInProgress:
		icon = th.Render(theme.Accent, g.TodoActive+" ")
	default:
		icon = g.TodoPending + " "
	}
	sp := theme.Spec{Bold: t.Status == state.TaskInProgress, Strikeout: t.Status == state.TaskCompleted}
	if dim {
		sp = th.Spec(theme.Subtle).Merge(sp)
	}
	text = sp.Render(subject)
	if len(blockers) > 0 {
		for i := range blockers {
			blockers[i] = "#" + blockers[i]
		}
		text += th.Render(theme.Subtle, " "+g.Message+" blocked by "+strings.Join(blockers, ", "))
	}
	return icon + text
}

// TaskPanel renders the panel: under puts it under the spinner row
// (`  ⎿  ` gutter), else it is the idle panel with its header. rows and
// cols are the terminal's size; now orders recently completed tasks.
func TaskPanel(th *theme.Theme, g *term.GlyphSet, l state.TaskList, cols, rows int, under bool, now time.Time) []string {
	list := l.Visible()
	if len(list) == 0 {
		return nil
	}
	open := map[string]bool{}
	done, active := 0, 0
	for _, t := range list {
		switch t.Status {
		case state.TaskCompleted:
			done++
		case state.TaskInProgress:
			active++
		}
		if t.Status != state.TaskCompleted {
			open[t.ID] = true
		}
	}
	limit := TaskPanelRows(rows)
	byID := func(a, b state.Task) int { return taskIDLess(a.ID, b.ID) }
	var shown, rest []state.Task
	if len(list) > limit {
		var recent, older, running, pending []state.Task
		for _, t := range list {
			switch t.Status {
			case state.TaskCompleted:
				if at, ok := l.CompletedAt[t.ID]; ok && !at.IsZero() && now.Sub(at) < TaskRecentlyDone {
					recent = append(recent, t)
				} else {
					older = append(older, t)
				}
			case state.TaskInProgress:
				running = append(running, t)
			default:
				pending = append(pending, t)
			}
		}
		slices.SortFunc(recent, byID)
		slices.SortFunc(older, byID)
		slices.SortFunc(running, byID)
		blocked := func(t state.Task) bool {
			for _, id := range t.BlockedBy {
				if open[id] {
					return true
				}
			}
			return false
		}
		slices.SortFunc(pending, func(a, b state.Task) int {
			if x, y := blocked(a), blocked(b); x != y {
				if x {
					return 1
				}
				return -1
			}
			return byID(a, b)
		})
		all := slices.Concat(recent, running, pending, older)
		shown, rest = all[:limit], all[limit:]
	} else {
		shown = slices.Clone(list)
		slices.SortFunc(shown, byID)
	}
	var body []string
	for _, t := range shown {
		body = append(body, TaskLine(th, g, t, open, cols))
	}
	if len(rest) > 0 && limit > 0 {
		var parts []string
		var p, a, d int
		for _, t := range rest {
			switch t.Status {
			case state.TaskPending:
				p++
			case state.TaskInProgress:
				a++
			case state.TaskCompleted:
				d++
			}
		}
		if a > 0 {
			parts = append(parts, fmt.Sprintf("%d in progress", a))
		}
		if p > 0 {
			parts = append(parts, fmt.Sprintf("%d open", p))
		}
		if d > 0 {
			parts = append(parts, fmt.Sprintf("%d done", d))
		}
		what := strings.Join(parts, ", ")
		if len(parts) == 1 {
			_, what, _ = strings.Cut(parts[0], " ")
		}
		body = append(body, th.Render(theme.Subtle, fmt.Sprintf("%s +%d %s (%s)", g.Ellipsis, len(rest), taskWord(len(rest)), what)))
	}
	var out []string
	if under {
		for i, line := range body {
			lead := "     "
			if i == 0 {
				// "⎿ " and a no-break space (2.1.351, live:
				// captures/cc-2.1.351/screens/tasklist-running.ansi).
				lead = "  " + th.Render(theme.Subtle, g.Gutter) + " " + connectorGap(g)
			}
			out = append(out, lead+term.Truncate(line, max(1, cols-5)))
		}
		return out
	}
	head := th.Spec(theme.Subtle).Merge(theme.Spec{Bold: true}).Render(fmt.Sprintf("%d/%d", done, len(list))) +
		th.Render(theme.Subtle, " "+taskWord(len(list))+" done")
	if active > 0 {
		head += th.Render(theme.Subtle, fmt.Sprintf(" · %d in progress", active))
	}
	out = append(out, "  "+head)
	for _, line := range body {
		out = append(out, "  "+term.Truncate(line, max(1, cols-2)))
	}
	return out
}

func taskWord(n int) string {
	if n == 1 {
		return "task"
	}
	return "tasks"
}

// NextTask is the task Claude Code names in the spinner's "Next:" row:
// the first pending task without open blockers, else the first pending
// one.
func NextTask(l state.TaskList) (state.Task, bool) {
	list := l.Visible()
	open := map[string]bool{}
	var pending []state.Task
	for _, t := range list {
		if t.Status != state.TaskCompleted {
			open[t.ID] = true
		}
		if t.Status == state.TaskPending {
			pending = append(pending, t)
		}
	}
	if len(pending) == 0 {
		return state.Task{}, false
	}
	for _, t := range pending {
		free := true
		for _, id := range t.BlockedBy {
			if open[id] {
				free = false
			}
		}
		if free {
			return t, true
		}
	}
	return pending[0], true
}

// ActiveTask is the task whose activeForm (else subject) the spinner
// shows: the first that is neither pending nor completed.
func ActiveTask(l state.TaskList) (state.Task, bool) {
	for _, t := range l.Visible() {
		if t.Status != state.TaskPending && t.Status != state.TaskCompleted {
			return t, true
		}
	}
	return state.Task{}, false
}
