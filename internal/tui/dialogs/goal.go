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

// View implements Dialog. The layout follows cc capture 23:
//
//	Goal
//	1m · 1 turn · 1k tokens
//
//	✔ Goal achieved
//	  <condition>
//
//	/goal <condition> to set another goal
//
//	Esc to close
//
// Elapsed, turns and tokens come from the daemon (goal.* events,
// goal.get, usage.recorded); a number the mirror does not know is left
// out, never estimated.
func (d *Goal) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	b := env.Session.Background()
	body := []string{"  " + th.Render(theme.TextStrong, "Goal")}
	cond := func(c string) {
		for _, l := range term.Wrap(term.Sanitize(c, term.Prose), max(w-6, 10)) {
			body = append(body, "    "+l)
		}
	}
	stats := func(gl *state.Goal) {
		var meta []string
		if el, ok := gl.Elapsed(env.Now); ok {
			meta = append(meta, anim.FormatElapsed(el.Truncate(time.Second)))
		}
		meta = append(meta, plural(gl.TurnCount(), "turn"))
		if gl.TokensKnown {
			meta = append(meta, anim.FormatTokens(gl.Tokens)+" tokens")
		}
		body = append(body, "  "+th.Render(theme.Subtle, strings.Join(meta, " · ")), "")
	}
	next := "/goal <condition> to set another goal"
	switch {
	case b.Goal() != nil:
		gl := b.Goal()
		stats(gl)
		body = append(body, "  "+th.Render(theme.Accent, g.RadioOff)+" Working toward the goal")
		cond(gl.Condition)
		if gl.LastReason != "" {
			body = append(body, "  "+th.Render(theme.Subtle, term.TruncateWith("Last check: "+term.Sanitize(gl.LastReason, term.Inline), w-2, g.Ellipsis)))
		}
		next = "/goal clear to stop · /goal <condition> to replace it"
	case b.LastGoal() != nil:
		gl := b.LastGoal()
		stats(gl)
		if gl.Achieved {
			body = append(body, "  "+th.Render(theme.Success, g.Check)+" Goal achieved")
		} else {
			tok := theme.Error // ended by a failed or cancelled turn, the cap, …
			if gl.Cleared == "user" {
				tok = theme.Subtle
			}
			body = append(body, "  "+th.Render(tok, g.Cross)+" Goal cleared ("+strings.ReplaceAll(gl.Cleared, "_", " ")+")")
		}
		cond(gl.Condition)
	default:
		body = append(body, "  "+th.Render(theme.Subtle, "No goal set"))
		next = "/goal <condition> to set a goal"
	}
	body = append(body, "", "  "+th.Render(theme.Subtle, term.TruncateWith(next, w-2, g.Ellipsis)))
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: "Esc to close"}
	return f.Render(env, body, w, h)
}
