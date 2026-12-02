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

// The /goal pane (BG-25; cc capture 23; BE-E1 schedules.md "Goals"): the
// active goal with its progress, or the last goal that ended.

// GoalID is the pane id.
const GoalID = "goal"

// Goal is the /goal pane.
type Goal struct{}

// NewGoal builds the pane.
func NewGoal() *Goal { return &Goal{} }

func (d *Goal) ID() string                 { return GoalID }
func (d *Goal) Placement() Placement       { return Pane }
func (d *Goal) Modal() bool                { return true }
func (d *Goal) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *Goal) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectCancel, keymap.AppEscape, keymap.SelectAccept:
		return true, Close(GoalID, "")
	}
	return true, nil
}
func (d *Goal) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (d *Goal) Sync(env Env, ch state.Change) tea.Cmd                  { return nil }
func (d *Goal) Height(env Env, w int) int                              { return len(d.View(env, w, 1<<20)) }

// View implements Dialog.
func (d *Goal) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	b := env.Session.Background()
	body := []string{"  " + th.Render(theme.TextStrong, "Goal")}
	cond := func(c string) {
		for _, l := range term.Wrap(term.Sanitize(c, term.Prose), max(w-6, 10)) {
			body = append(body, "    "+l)
		}
	}
	hint := "/goal <condition> to set a goal · Esc to close"
	switch {
	case b.Goal() != nil:
		gl := b.Goal()
		meta := []string{anim.FormatElapsed(env.Now.Sub(gl.SetAt).Truncate(time.Second))}
		meta = append(meta, plural(gl.Iterations, "continuation"))
		if gl.MaxIterations > 0 {
			meta[len(meta)-1] += " of " + itoa(gl.MaxIterations)
		}
		meta = append(meta, plural(gl.Evaluations, "check"))
		body = append(body, "  "+th.Render(theme.Subtle, strings.Join(meta, " · ")))
		body = append(body, "  "+th.Render(theme.Accent, g.RadioOff)+" Working toward the goal")
		cond(gl.Condition)
		if gl.LastReason != "" {
			body = append(body, "  "+th.Render(theme.Subtle, term.TruncateWith("Last check: "+term.Sanitize(gl.LastReason, term.Inline), w-2, g.Ellipsis)))
		}
		hint = "/goal clear to stop · Esc to close"
	case b.LastGoal() != nil:
		gl := b.LastGoal()
		var meta []string
		if gl.DurationMs > 0 {
			meta = append(meta, anim.FormatElapsed(time.Duration(gl.DurationMs)*time.Millisecond))
		}
		if gl.Turns > 0 {
			meta = append(meta, plural(gl.Turns, "turn"))
		}
		if len(meta) > 0 {
			body = append(body, "  "+th.Render(theme.Subtle, strings.Join(meta, " · ")))
		}
		if gl.Achieved {
			body = append(body, "  "+th.Render(theme.Success, g.Check)+" Goal achieved")
		} else {
			body = append(body, "  "+th.Render(theme.Subtle, g.Cross)+" Goal cleared ("+strings.ReplaceAll(gl.Cleared, "_", " ")+")")
		}
		cond(gl.Condition)
		hint = "/goal <condition> to set another goal · Esc to close"
	default:
		body = append(body, "  "+th.Render(theme.Subtle, "No goal set"))
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(hint, w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}
