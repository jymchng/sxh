package dialogs

import (
	"fmt"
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

// mostSignificant is Claude Code's duration with its largest unit only
// ("35s", "4m", "2h", "3d").
func mostSignificant(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

// View implements Dialog, as Claude Code 2.1.354's /goal panel (live,
// captures/cc-2.1.354/goal), its labels bold and its values in a column:
//
//	Goal active                       (Goal paused)
//	running 4m · 2 turns · 1.2k tokens
//
//	Goal:        <condition>
//	Reason:      <why it is paused>
//	Last check:  <the evaluator's reason>
//
//	/goal clear to stop this goal early
//
// after a goal that ended "Goal", its stats, "✔ Goal achieved" (or "⚠
// Goal ended by its own stop rule", with the reason under it), the
// condition and "/goal <condition> to set another goal"; otherwise "No
// goal set" and "/goal <condition> to set one". Numbers the mirror does
// not know (or that are zero) are left out, never estimated.
func (d *Goal) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	b := env.Session.Background()
	var body []string
	title := func(t string, sub []string) {
		body = append(body, "  "+th.Render(theme.TextStrong, t))
		if len(sub) > 0 {
			body = append(body, "  "+th.Render(theme.Subtle, term.TruncateWith(strings.Join(sub, " · "), w-2, g.Ellipsis)))
		}
		body = append(body, "")
	}
	// rows draws label/value pairs, the values aligned.
	rows := func(pairs ...[2]string) {
		col := 0
		for _, p := range pairs {
			if p[1] != "" {
				col = max(col, term.Width(p[0])+3)
			}
		}
		for _, p := range pairs {
			if p[1] == "" {
				continue
			}
			for i, l := range term.Wrap(term.Sanitize(p[1], term.Prose), max(w-4-col, 10)) {
				head := strings.Repeat(" ", col)
				if i == 0 {
					head = th.Render(theme.TextStrong, p[0]+":") + strings.Repeat(" ", col-term.Width(p[0])-1)
				}
				body = append(body, "  "+head+l)
			}
		}
	}
	tokens := func(gl *state.Goal) string {
		if gl.TokensKnown && gl.Tokens > 0 {
			return anim.FormatTokens(gl.Tokens) + " tokens"
		}
		return ""
	}
	nonEmpty := func(xs ...string) []string {
		var out []string
		for _, x := range xs {
			if x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	switch gl, last := b.Goal(), b.LastGoal(); {
	case gl != nil:
		running, turns := "", ""
		if el, ok := gl.Elapsed(env.Now); ok && !gl.Paused {
			running = "running " + mostSignificant(el)
		}
		if gl.Iterations > 0 {
			turns = plural(gl.Iterations, "turn")
		}
		t := "Goal active"
		if gl.Paused {
			t = "Goal paused"
		}
		title(t, nonEmpty(running, turns, tokens(gl)))
		byModel := gl.Paused && gl.PausedBy == "model"
		why := [2]string{"Reason", ""}
		switch {
		case byModel:
			// PauseGoal: the model's own words (Claude Code's "Claude's
			// reason").
			why = [2]string{"The model's reason", strings.TrimSpace(gl.PausedReason)}
		case gl.Paused:
			// The cause as the notice words it: "Goal paused · <cause> ·
			// send a message to continue".
			why[1] = strings.TrimSpace(gl.PausedReason)
			if p := strings.Split(gl.PausedNotice, " · "); len(p) > 1 {
				why[1] = p[1]
			}
		}
		rows([2]string{"Goal", gl.Condition}, why, [2]string{"Last check", strings.TrimSpace(gl.LastReason)})
		body = append(body, "")
		if byModel {
			body = append(body, "  Your next message continues the goal, and /goal clear ends it.")
		} else {
			body = append(body, "  "+th.Render(theme.Subtle, "/goal clear to stop this goal early"))
		}
	case last != nil && last.Achieved:
		dur, turns := "", ""
		if el, ok := last.Elapsed(env.Now); ok {
			dur = mostSignificant(el)
		}
		if n := last.TurnCount(); n > 0 {
			turns = plural(n, "turn")
		}
		title("Goal", nonEmpty(dur, turns, tokens(last)))
		mark, text, tok := g.Check, "Goal achieved", theme.Success
		if last.Unfinished {
			mark, text, tok = g.Warning, "Goal ended by its own stop rule", theme.Warning
		}
		body = append(body, "  "+th.Render(tok, mark)+" "+th.Render(tok, text))
		for _, l := range term.Wrap(term.Sanitize(last.Condition, term.Prose), max(w-6, 10)) {
			body = append(body, "    "+th.Render(theme.Subtle, l))
		}
		if last.Unfinished && last.AchievedMsg != "" {
			body = append(body, "")
			for _, l := range term.Wrap("Reason: "+term.Sanitize(last.AchievedMsg, term.Prose), max(w-4, 10)) {
				body = append(body, "  "+th.Render(theme.Subtle, l))
			}
		}
		body = append(body, "", "  "+th.Render(theme.Subtle, "/goal <condition> to set another goal"))
	default:
		title("Goal", nil)
		body = append(body, "  "+th.Render(theme.Subtle, "No goal set"), "  "+th.Render(theme.Subtle, "/goal <condition> to set one"))
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: "esc to close"}
	return f.Render(env, body, w, h)
}
