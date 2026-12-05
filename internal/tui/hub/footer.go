package hub

import (
	"strconv"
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
// HUB-14). The app publishes the UI facts these read as footer values
// (app.RegisterStatusValue, read with statusline.Ctx.Val) under the names
// below.

// Footer value names shared with the app.
const (
	ValFocus     = "tui5.focus"     // the focused pill: PillAgents, PillTasks or ""
	ValFocusRow  = "tui5.focus.row" // the selected panel row; "-1" = the pill itself
	ValNeedYou   = "tui5.needyou"   // other sessions waiting for the user (HUB-14)
	ValForAgents = "tui5.foragents" // "1" while `← for agents` shows
	ValAgents    = "tui5.agents"    // running agents of the panel's session ("" = the viewed session's)
	ValDone      = "tui5.done"      // other sessions that just finished (HUB-14: `← N done`)
	ValNeedCue   = "tui5.needcue"   // "awaiting" or "done" while the need-you count is coloured (HUB-14)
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

// Footer order (Claude Code 2.1.336): the mode, the background-tasks
// pill, then the key hints (`esc to interrupt`, `ctrl+t to hide tasks`,
// agents), with the pill's `↓ to manage` last:
// `⏵⏵ auto mode on · 33 background tasks · esc to interrupt · ↓ to manage`.
// The pill is state, like the mode (Claude Code never shrinks it); at
// narrow widths the hints go first.
func init() {
	statusline.RegisterSegment(statusline.Segment{Name: "agents", Priority: 30, Render: agentsSegment})
	statusline.RegisterSegment(statusline.Segment{Name: "tasks", Priority: TasksPriority, Render: tasksSegment})
	statusline.RegisterSegment(statusline.Segment{Name: "tasks.hint", Priority: 55, Render: tasksHint})
}

// TasksPriority places the background-tasks pill right after the mode,
// before the hints, as a state segment (statusline.StatePriority).
const TasksPriority = 14

// focusOf reads the footer focus (nil: the composer has it).
func focusOf(c statusline.Ctx) *Focus {
	p := c.Val(ValFocus)
	if p == "" {
		return nil
	}
	row, err := strconv.Atoi(c.Val(ValFocusRow))
	if err != nil {
		row = -1
	}
	return &Focus{Pill: p, Row: row}
}

func pill(c statusline.Ctx, text string, focused bool) string {
	if focused {
		sp := c.Theme.Spec(theme.Suggestion)
		sp.Reverse = true
		return sp.Render(" " + text + " ")
	}
	return c.Theme.Render(theme.Subtle, text)
}

// agentsSegment is `← N agents` (running subagents, with `· N awaiting
// input` when hub sessions wait), `← N agents` for hub sessions awaiting
// input (Claude Code's words: `← 2 agents`, `← 1 agent`), `← N done` or
// `← for agents`.
func agentsSegment(c statusline.Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	f := focusOf(c)
	focused := f != nil && f.Pill == PillAgents && f.Row < 0
	left := c.Glyphs.Left + " "
	n := c.S.Agents().Running()
	if v := c.Val(ValAgents); v != "" {
		n, _ = strconv.Atoi(v) // the root's agents while a child is viewed
	}
	needYou, _ := strconv.Atoi(c.Val(ValNeedYou))
	done, _ := strconv.Atoi(c.Val(ValDone))
	switch {
	case n > 0:
		txt := left + plural(n, "agent")
		if needYou > 0 {
			txt += " · " + needCount(c, needYou) + " awaiting input"
		}
		if done > 0 {
			txt += " · " + c.Theme.Render(theme.Success, capped(done)+" done")
		}
		detail := ""
		switch {
		case focused:
			detail = c.Theme.Render(theme.Subtle, "enter to select · ↓ to manage")
		case f == nil && c.ComposerEmpty && tasksText(c) == "":
			// With the tasks pill, its `↓ to manage` (tasksHint) ends
			// the row once for both, as in Claude Code.
			// Claude Code: `← 3 agents · ↓ to manage` (↓ from an empty
			// composer enters the panel), in main and in a child's view.
			detail = c.Theme.Render(theme.Subtle, c.Glyphs.Sep+" "+c.Glyphs.Down+" to manage")
		}
		return pill(c, txt, focused), detail
	case needYou > 0:
		// Claude Code: the count is coloured for 2.5 s when it changes
		// (warning) or a session finishes (success), then dim.
		// The words are Claude Code's: `← 2 agents`, `← 1 agent`.
		word := " agents"
		if needYou == 1 {
			word = " agent"
		}
		return c.Theme.Render(theme.Subtle, left) + needCount(c, needYou) + c.Theme.Render(theme.Subtle, word), ""
	case done > 0:
		return c.Theme.Render(theme.Subtle, left) + c.Theme.Render(theme.Success, capped(done)) + c.Theme.Render(theme.Subtle, " done"), ""
	case c.Val(ValForAgents) == "1" && c.ComposerEmpty:
		return c.Theme.Render(theme.Subtle, left+"for agents"), ""
	}
	return "", ""
}

// needCount is the need-you count in its cue colour (dim when none).
func needCount(c statusline.Ctx, n int) string {
	tok := theme.Subtle
	switch c.Val(ValNeedCue) {
	case "awaiting":
		tok = theme.Warning
	case "done":
		tok = theme.Success
	}
	return c.Theme.Render(tok, capped(n))
}

// capped writes n, or 99+ above 99 (`← 99+ agents`).
func capped(n int) string {
	if n > 99 {
		return "99+"
	}
	return itoa(n)
}

// tasksText is the pill's text: `1 shell`, `2 monitors`, `N background
// tasks` ("" when nothing runs in the background).
func tasksText(c statusline.Ctx) string {
	if c.S == nil {
		return ""
	}
	b := c.S.Background()
	return dialogs.TasksSummary(b.RunningShells(), b.ActiveMonitors(), 0)
}

// tasksSegment is the background-tasks pill (reverse video while
// focused).
func tasksSegment(c statusline.Ctx) (string, string) {
	txt := tasksText(c)
	if txt == "" {
		return "", ""
	}
	f := focusOf(c)
	return pill(c, txt, f != nil && f.Pill == PillTasks), ""
}

// tasksHint is the pill's key hint at the end of the row: `↓ to manage`,
// or `enter to view tasks` while the pill is focused.
func tasksHint(c statusline.Ctx) (string, string) {
	if tasksText(c) == "" {
		return "", ""
	}
	if f := focusOf(c); f != nil && f.Pill == PillTasks {
		return c.Theme.Render(theme.Subtle, "enter to view tasks"), ""
	}
	if f := focusOf(c); f != nil {
		return "", "" // the agent panel has the focus: its own hints show
	}
	return c.Theme.Render(theme.Subtle, c.Glyphs.Down+" to manage"), ""
}

// Pills returns the footer pills that are shown, in order: agents when
// the panel lists any (agents is len(PanelRows) of the panel's session,
// which is the root while a child is viewed), tasks from s.
func Pills(s *state.Session, agents int) []string {
	var out []string
	if agents > 0 {
		out = append(out, PillAgents)
	}
	b := s.Background()
	if b.RunningShells()+b.ActiveMonitors() > 0 {
		out = append(out, PillTasks)
	}
	return out
}

// PanelRows returns the agents listed in the panel: the live children of
// s, the ones waiting for input first (stable within each group). keep
// is a child that stays listed after it finished (the one being viewed,
// AGENT-08); "" keeps none.
func PanelRows(s *state.Session, keep string) []*state.Subagent {
	return PanelRowsAt(s, keep, time.Time{})
}

// Linger times of finished rows in the panel (AGENT-06): a successful
// child stays DoneLinger with ✔ (CC removes it at once), a failed,
// cancelled or interrupted one FailedLinger. Both count from the
// server's end time (session.tree ended_at, subagent.completed).
const (
	DoneLinger   = 5 * time.Second
	FailedLinger = 30 * time.Second
)

// lingerUntil is when a finished child leaves the panel (zero: live, or
// end unknown).
func lingerUntil(a *state.Subagent) time.Time {
	if a.Live() || a.EndedAt.IsZero() {
		return time.Time{}
	}
	if a.Status == state.AgentCompleted {
		return a.EndedAt.Add(DoneLinger)
	}
	return a.EndedAt.Add(FailedLinger)
}

// NextLinger is the next time a finished row leaves the panel at now
// (zero when none lingers), for the repaint deadline.
func NextLinger(s *state.Session, now time.Time) time.Time {
	var next time.Time
	for _, a := range s.Agents().All() {
		if u := lingerUntil(a); !u.IsZero() && now.Before(u) && (next.IsZero() || u.Before(next)) {
			next = u
		}
	}
	return next
}

// PanelRowsAt is PanelRows at now: finished children also stay their
// linger time (a zero now keeps live children only).
func PanelRowsAt(s *state.Session, keep string, now time.Time) []*state.Subagent {
	var need, rest []*state.Subagent
	for _, a := range s.Agents().All() {
		lingers := !now.IsZero() && now.Before(lingerUntil(a))
		if !a.Live() && !lingers && (keep == "" || a.ChildID != keep) {
			continue
		}
		if a.Live() && len(a.Attention) > 0 {
			need = append(need, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(need, rest...)
}

// Panel hints (AGENT-07): the row above the panel while it has focus.
const (
	HintChild     = "enter to view · x to stop · ctrl+x ctrl+k to stop all agents"
	HintMain      = "↑/↓ to select · enter to view"
	HintViewed    = "↑/↓ to select · ctrl+x ctrl+k to stop all agents"
	HintMainShown = "↑/↓ to select"
)

// PanelView renders the agent panel under the footer (AGENT-06/07/08):
// `main` then one row per child of s (rows from PanelRows), at most
// maxRows children then `↓ N more`. viewing is the child shown in the
// conversation ("" = main): its row is `●` and bold, the others `◯` and
// dim. sel is the focused row: 0 = main, i = rows[i-1], -1 = the panel
// has no focus. A focused panel starts with the hint row for the
// selection, and the selected row has `❯` in column 0 and the suggestion
// colour.
func PanelView(env dialogs.Env, s *state.Session, w, maxRows int, viewing, mainLabel string, sel int) []string {
	rows := PanelRowsAt(s, viewing, env.Now)
	if len(rows) == 0 && viewing == "" {
		return nil
	}
	th, g := env.Theme, env.Glyphs
	var out []string
	if sel >= 0 {
		hint := HintChild
		switch {
		case sel == 0 && viewing == "":
			hint = HintMainShown
		case sel == 0:
			hint = HintMain
		case sel-1 < len(rows) && rows[sel-1].ChildID == viewing:
			hint = HintViewed
		}
		out = append(out, "  "+th.Render(theme.Subtle, term.TruncateWith(arrows(g, hint), w-2, g.Ellipsis)))
	}
	// row draws one line: the marker column, the state glyph, then text
	// styled by its role (selected: suggestion colour; viewed: bold;
	// otherwise dim).
	row := func(selected, viewed bool, name, mid, right string, midTok theme.Token) string {
		pre := "  "
		if selected {
			pre = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		glyph := g.RadioOff
		if viewed {
			glyph = g.Bullet
		}
		tok := theme.Subtle
		switch {
		case selected:
			tok = theme.Suggestion
		case viewed:
			tok = theme.TextStrong
		}
		style := func(t theme.Token, s string) string {
			sp := th.Spec(t)
			if viewed {
				sp.Bold = true
			}
			return sp.Render(s)
		}
		if midTok == theme.Warning && !selected {
			midTok = theme.Warning
		} else {
			midTok = tok
		}
		left := pre + style(tok, glyph+" "+name)
		if mid == "" && right == "" {
			return left
		}
		left += "  "
		avail := w - term.Width(left) - term.Width(right) - 2
		midS := ""
		if avail > 4 {
			midS = style(midTok, term.TruncateWith(mid, avail, g.Ellipsis))
		}
		pad := max(w-term.Width(left)-term.Width(midS)-term.Width(right), 1)
		return term.Truncate(left+midS+strings.Repeat(" ", pad)+style(tok, right), w)
	}
	out = append(out, row(sel == 0, viewing == "", term.Sanitize(nonEmpty(mainLabel, "main"), term.Inline), "", "", theme.Subtle))
	if maxRows < 1 {
		maxRows = 1
	}
	csel := sel - 1
	start := 0
	if csel >= maxRows {
		start = csel - maxRows + 1
	}
	end := min(len(rows), start+maxRows)
	for i := start; i < end; i++ {
		a := rows[i]
		typ := a.TypeName()
		if a.Descendants > 0 {
			typ += " (+" + itoa(a.Descendants) + ")"
		}
		// The middle text: the live activity once the agent works, its
		// description before that (AGENT-06, cc live capture 12).
		act := a.Activity
		midTok := theme.Subtle
		if len(a.Attention) > 0 {
			at := a.Attention[0]
			switch {
			case at.Kind != "interaction" && at.Tool != "" && !at.At.IsZero():
				// Structured blocked text (AGENT-06, cc B7):
				// `▲ approval: <tool> · waiting 40s`.
				act = "▲ approval: " + at.Tool + " " + g.Sep + " waiting " + ElapsedSince(at.At, env.Now)
			default:
				act = "waiting for " + map[bool]string{true: "an answer", false: "approval"}[at.Kind == "interaction"]
				if at.Tool != "" {
					act += ": " + at.Tool
				}
			}
			midTok = theme.Warning
		}
		if !a.Live() {
			// A lingering finished row (DoneLinger, FailedLinger).
			switch a.Status {
			case state.AgentCompleted:
				act = g.Check + " done"
			case state.AgentFailed:
				act, midTok = g.Cross+" failed", theme.Warning
			default:
				act, midTok = g.Cross+" stopped", theme.Warning
			}
		}
		act = nonEmpty(act, a.Label())
		stats := statsLine(a, env.Now)
		if !a.WaitingSince.IsZero() && a.Live() && len(a.Attention) == 0 {
			// Blocked on its own background work: structured text, no
			// counters (AGENT-06, cc B7).
			act += " " + g.Sep + " since " + a.WaitingSince.Local().Format("3:04 PM")
			stats = ""
		}
		out = append(out, row(i == csel, a.ChildID == viewing, term.Sanitize(typ, term.Inline), term.Sanitize(act, term.Inline), stats, midTok))
	}
	if more := len(rows) - end; more > 0 {
		out = append(out, "    "+th.Render(theme.Subtle, g.Down+" "+itoa(more)+" more"))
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
