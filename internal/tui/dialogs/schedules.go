package dialogs

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The /loop pane (BG-22; BE-E1 schedules.md): the session's live
// schedules with their cadence, next run and run count. Space pauses or
// resumes (schedule.update), x deletes (schedule.delete). It reads the
// mirror (state.Background) and asks the app with ScheduleIntent.

// SchedulesID is the pane id.
const SchedulesID = "schedules"

// ScheduleIntent pauses/resumes (Op "pause"/"resume") or deletes ("delete").
type ScheduleIntent struct{ Op, ID string }

// Schedules is the /loop pane.
type Schedules struct{ sel int }

// NewSchedules builds the pane.
func NewSchedules() *Schedules { return &Schedules{} }

func (d *Schedules) ID() string                 { return SchedulesID }
func (d *Schedules) Placement() Placement       { return Pane }
func (d *Schedules) Modal() bool                { return true }
func (d *Schedules) Contexts() []keymap.Context { return []keymap.Context{keymap.Tasks, keymap.Select} }
func (d *Schedules) Sync(env Env, ch state.Change) tea.Cmd {
	return nil
}
func (d *Schedules) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

func (d *Schedules) rows(env Env) []*state.Schedule {
	var out []*state.Schedule
	for _, s := range env.Session.Background().Schedules() {
		if s.Live() {
			out = append(out, s)
		}
	}
	return out
}

func (d *Schedules) cur(env Env) *state.Schedule {
	rows := d.rows(env)
	if len(rows) == 0 {
		return nil
	}
	d.sel = min(max(d.sel, 0), len(rows)-1)
	return rows[d.sel]
}

// HandleAction implements Dialog.
func (d *Schedules) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectPrev:
		d.sel--
	case keymap.SelectNext:
		d.sel++
	case TaskClose, keymap.SelectAccept:
		if s := d.cur(env); s != nil {
			op := "pause"
			if !s.Enabled {
				op = "resume"
			}
			return true, emitMsg(ScheduleIntent{Op: op, ID: s.ID})
		}
	case TaskStop:
		if s := d.cur(env); s != nil {
			return true, emitMsg(ScheduleIntent{Op: "delete", ID: s.ID})
		}
	case keymap.SelectCancel, keymap.AppEscape:
		return true, Close(SchedulesID, "")
	}
	d.cur(env)
	return true, nil
}

// HandleKey implements Dialog.
func (d *Schedules) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }

// Cadence describes a schedule's timing: `every 5m`, `cron 0 9 * * 1-5`,
// `once`.
func Cadence(s *state.Schedule) string {
	switch {
	case s.IntervalMS > 0:
		return "every " + anim.FormatElapsed(time.Duration(s.IntervalMS)*time.Millisecond)
	case s.Cron != "":
		return "cron " + s.Cron
	}
	return "once"
}

// View implements Dialog.
func (d *Schedules) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	rows := d.rows(env)
	d.cur(env)
	body := []string{"  " + th.Render(theme.TextStrong, "Loops")}
	if len(rows) == 0 {
		body = append(body, "  "+th.Render(theme.Subtle, "No scheduled prompts · /loop [interval] <prompt> to start one"))
	} else {
		body = append(body, "  "+th.Render(theme.Subtle, plural(len(rows), "scheduled prompt")), "")
	}
	for i, s := range rows {
		marker := "  "
		if i == d.sel {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		meta := []string{Cadence(s)}
		if !s.Enabled {
			meta = append(meta, th.Render(theme.Warning, "paused"))
		} else if s.NextRunAt != nil {
			meta = append(meta, "next "+anim.FormatClock(s.NextRunAt.Local(), false))
		}
		meta = append(meta, plural(s.RunCount, "run"))
		if s.CreatedBy == "agent" {
			meta = append(meta, "set by the agent")
		}
		right := strings.Join(meta, " · ")
		avail := max(w-6-term.Width(right)-3, 8)
		prompt := term.PadRight(term.TruncateWith(term.Sanitize(s.Prompt, term.Inline), avail, g.Ellipsis), avail)
		body = append(body, "  "+marker+prompt+"   "+th.Render(theme.Subtle, right))
	}
	hint := "Esc to close"
	if len(rows) > 0 {
		hint = "↑/↓ to navigate · space to pause or resume · x to delete · Esc to close"
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(hint, w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}
