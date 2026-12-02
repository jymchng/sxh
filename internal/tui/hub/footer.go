package hub

import (
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Footer pills and the agent panel (design §2.1, BG-02, AGENT-06,
// HUB-14). The app keeps the UI facts these read in its extension map
// under the keys below (statusline.Ctx.Ext).

// Ext keys shared with the app.
const (
	ExtFocus    = "tui5.focus"    // *Focus: the focused footer pill
	ExtFootHint = "tui5.foothint" // *FootHint: hub hints for the footer
)

// Pills.
const (
	PillAgents = "agents"
	PillTasks  = "tasks"
)

// Focus is the footer focus: a pill, and for the agents pill the
// selected panel row (-1 = the pill itself).
type Focus struct {
	Pill string
	Row  int
}

// FootHint carries hub facts for the footer (HUB-14): sessions elsewhere
// waiting for the user, and until when to show `← for agents`.
type FootHint struct {
	NeedYou int
	// Others counts other sessions known from the overview; the
	// `← for agents` hint shows only when there are some.
	Others    int
	ShowUntil time.Time
	// ChildOf is set while viewing a subagent: the parent's title.
	ChildOf string
}

func init() {
	statusline.RegisterSegment(statusline.Segment{Name: "agents", Priority: 30, Render: agentsSegment})
	statusline.RegisterSegment(statusline.Segment{Name: "tasks", Priority: 35, Render: tasksSegment})
}

func focusOf(c statusline.Ctx) *Focus {
	f, _ := c.ExtValue(ExtFocus).(*Focus)
	return f
}

func pill(c statusline.Ctx, text string, focused bool) string {
	if focused {
		sp := c.Theme.Spec(theme.Suggestion)
		sp.Reverse = true
		return sp.Render(" " + text + " ")
	}
	return c.Theme.Render(theme.Subtle, text)
}

// agentsSegment is `← N agents`, `← N need you` or `← for agents`.
func agentsSegment(c statusline.Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	f := focusOf(c)
	focused := f != nil && f.Pill == PillAgents && f.Row < 0
	left := c.Glyphs.Left + " "
	n := c.S.Agents().Running()
	h, _ := c.ExtValue(ExtFootHint).(*FootHint)
	switch {
	case n > 0:
		txt := left + plural(n, "agent")
		if h != nil && h.NeedYou > 0 {
			txt += " · " + c.Theme.Render(theme.Warning, itoa(h.NeedYou)+" need you")
		}
		detail := ""
		if focused {
			detail = c.Theme.Render(theme.Subtle, "enter to select · ↓ to manage")
		}
		return pill(c, txt, focused), detail
	case h != nil && h.NeedYou > 0:
		return c.Theme.Render(theme.Warning, left+itoa(h.NeedYou)+" need you"), ""
	case h != nil && h.Others > 0 && c.Now.Before(h.ShowUntil) && c.ComposerEmpty:
		return c.Theme.Render(theme.Subtle, left+"for agents"), ""
	}
	return "", ""
}

// tasksSegment is `1 shell`, `2 monitors`, `N background tasks`.
func tasksSegment(c statusline.Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	b := c.S.Background()
	txt := dialogs.TasksSummary(b.RunningShells(), b.ActiveMonitors(), 0)
	if txt == "" {
		return "", ""
	}
	f := focusOf(c)
	focused := f != nil && f.Pill == PillTasks
	if focused {
		return pill(c, txt, true), c.Theme.Render(theme.Subtle, "enter to view tasks")
	}
	return pill(c, txt, false), c.Theme.Render(theme.Subtle, c.Glyphs.Down+" to manage")
}

// Pills returns the footer pills that are shown, in order.
func Pills(s *state.Session) []string {
	var out []string
	if s.Agents().Running() > 0 {
		out = append(out, PillAgents)
	}
	b := s.Background()
	if b.RunningShells()+b.ActiveMonitors() > 0 {
		out = append(out, PillTasks)
	}
	return out
}

// PanelRows returns the agents listed in the panel: live children, the
// ones waiting for input first (stable within each group).
func PanelRows(s *state.Session) []*state.Subagent {
	var need, rest []*state.Subagent
	for _, a := range s.Agents().All() {
		if !a.Live() {
			continue
		}
		if len(a.Attention) > 0 {
			need = append(need, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(need, rest...)
}

// PanelView renders the agent panel under the footer (AGENT-06): `● main`
// then one row per live child, at most max rows then `↓ N more`. viewing
// is the child being viewed ("" = main). sel is the selected row (-1 =
// none).
func PanelView(env dialogs.Env, s *state.Session, w, maxRows int, viewing, mainLabel string, sel int) []string {
	rows := PanelRows(s)
	if len(rows) == 0 && viewing == "" {
		return nil
	}
	th, g := env.Theme, env.Glyphs
	mark := func(on bool) string {
		if on {
			return th.Render(theme.Accent, g.Bullet)
		}
		return th.Render(theme.Subtle, g.RadioOff)
	}
	out := []string{"  " + mark(viewing == "") + " " + term.Sanitize(nonEmpty(mainLabel, "main"), term.Inline)}
	if maxRows < 1 {
		maxRows = 1
	}
	start := 0
	if sel >= maxRows {
		start = sel - maxRows + 1
	}
	end := min(len(rows), start+maxRows)
	for i := start; i < end; i++ {
		a := rows[i]
		pre := "  "
		if i == sel {
			pre = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		typ := a.TypeName()
		if a.Descendants > 0 {
			typ += " (+" + itoa(a.Descendants) + ")"
		}
		act := a.Activity
		if len(a.Attention) > 0 {
			at := a.Attention[0]
			act = "waiting for " + map[bool]string{true: "an answer", false: "approval"}[at.Kind == "interaction"]
			if at.Tool != "" {
				act += ": " + at.Tool
			}
		}
		act = nonEmpty(act, a.Label())
		right := statsLine(a, env.Now)
		left := pre + mark(a.ChildID == viewing) + " " + th.RenderMerged(term.Sanitize(typ, term.Inline), theme.TextStrong) + "  "
		avail := w - term.Width(left) - term.Width(right) - 2
		actS := ""
		if avail > 4 {
			tok := theme.Subtle
			if len(a.Attention) > 0 {
				tok = theme.Warning
			}
			actS = th.Render(tok, term.TruncateWith(term.Sanitize(act, term.Inline), avail, g.Ellipsis))
		}
		pad := max(w-term.Width(left)-term.Width(actS)-term.Width(right), 1)
		line := left + actS + strings.Repeat(" ", pad) + th.Render(theme.Subtle, right)
		if a.ChildID == viewing || i == sel {
			line = strings.Replace(line, th.RenderMerged(term.Sanitize(typ, term.Inline), theme.TextStrong), th.RenderMerged(term.Sanitize(typ, term.Inline), theme.Suggestion), 1)
		}
		out = append(out, term.Truncate(line, w))
	}
	if more := len(rows) - end; more > 0 {
		out = append(out, "    "+th.Render(theme.Subtle, g.Down+" "+itoa(more)+" more"))
	}
	if sel >= 0 {
		out = append(out, "  "+th.Render(theme.Subtle, term.TruncateWith("↑/↓ to select · enter to view · x to stop · esc to go back", w-2, g.Ellipsis)))
	}
	return out
}

// WaitingRow is `✻ Waiting for N background agents to finish`, shown
// while the session is idle and background agents still run.
func WaitingRow(env dialogs.Env, s *state.Session) string {
	if s.ActiveTurn() != nil {
		return ""
	}
	n := s.Agents().RunningBackground()
	if n == 0 {
		return ""
	}
	return env.Theme.Render(theme.Subtle, env.Glyphs.Summary+" Waiting for "+plural(n, "background agent")+" to finish")
}

// ElapsedSince formats an elapsed duration for panel rows.
func ElapsedSince(from, now time.Time) string {
	return anim.FormatElapsed(now.Sub(from).Truncate(time.Second))
}
