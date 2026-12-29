package hub

import (
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Footer pills and the agent panel (design §2.1, BG-02, AGENT-06,
// HUB-14). The app publishes the UI facts these read as footer values
// (app.RegisterStatusValue, read with statusline.Ctx.Val) under the names
// below.

// Footer value names shared with the app.
const (
	ValFocus     = "tui5.focus"     // the focused part: PillTasks (the pill), PillAgents (a panel row) or ""
	ValFocusRow  = "tui5.focus.row" // the selected panel row: "0" = main, "i" = the i-th agent
	ValNeedYou   = "tui5.needyou"   // other sessions waiting for the user (HUB-14)
	ValForAgents = "tui5.foragents" // "1" while `← for agents` shows
	// ValAgentsLead is "1" in a session that runs in the background (one
	// opened from the agents view, or with `sxh attach`): its agents hint
	// stands right after the mode.
	ValAgentsLead = "tui5.agentslead"
	ValDone       = "tui5.done"    // other sessions that just finished (HUB-14: `← N done`)
	ValNeedCue    = "tui5.needcue" // "awaiting" or "done" while the need-you count is coloured (HUB-14)
	// The agent panel of the panel's session (the root while a child is
	// viewed): how many agent rows it lists, and the hint for the
	// selected row ("" while no row is selected).
	ValPanel     = "tui5.panel"
	ValPanelHint = "tui5.panel.hint"
	// ValPanelResume is "1" while the panel lists one agent and the
	// user stopped it: the hint reads `↓ to resume subagent`.
	ValPanelResume = "tui5.panel.resume"
	// ValPill is the background-tasks pill's text ("" = none), counted
	// on the panel's session: its shells and monitors, the shells its
	// agents run, and its running background agents (PillText).
	ValPill = "tui5.pill"
	// ValSubagentsHint is "1" while `/tasks to see subagents` shows.
	ValSubagentsHint = "tui5.subagents.hint"
)

// Pills.
const (
	PillAgents = "agents"
	PillTasks  = "tasks"
)

// Focus is the footer focus: the background-tasks pill (PillTasks), or
// a row of the agent panel (PillAgents; Row 0 = main, i = the i-th
// agent). ↓ from the composer walks the pill, main, then the agents.
type Focus struct {
	Pill string
	Row  int
}

// Footer order (Claude Code 2.1.337): the mode, the background-tasks
// pill, then the key hints (`/tasks to see subagents`, `esc to
// interrupt`, `ctrl+t to hide tasks`, `← N agents`), with `↓ to manage`
// last:
// `⏵⏵ auto mode on · 6 background tasks · ← 3 agents · ↓ to manage`.
// The pill is state, like the mode (Claude Code never shrinks it); at
// narrow widths the hints are cut from the end with `…`. While a row of
// the agent panel is selected the panel's hint takes the whole row.
func init() {
	statusline.RegisterSegment(statusline.Segment{Name: "panel.hint", Priority: 0, Exclusive: true, Render: panelHintSegment})
	statusline.RegisterSegment(statusline.Segment{Name: "subagents.hint", Priority: SubagentsHintPriority, Render: subagentsHint})
	statusline.RegisterSegment(statusline.Segment{Name: statusline.AgentsLeadSegment, Priority: SubagentsHintPriority, Render: func(c statusline.Ctx) (string, string) {
		if c.Val(ValAgentsLead) != "1" {
			return "", ""
		}
		return agentsSegment(c)
	}})
	statusline.RegisterSegment(statusline.Segment{Name: "agents", Priority: 30, Render: func(c statusline.Ctx) (string, string) {
		if c.Val(ValAgentsLead) == "1" {
			return "", ""
		}
		return agentsSegment(c)
	}})
	statusline.RegisterSegment(statusline.Segment{Name: "tasks", Priority: TasksPriority, Render: tasksSegment})
	statusline.RegisterSegment(statusline.Segment{Name: "tasks.hint", Priority: 55, Render: tasksHint})
}

// SubagentsHintPriority places `/tasks to see subagents` before `esc to
// interrupt`; below statusline.HintPriority, so a draft does not hide it
// (Claude Code keeps it beside a draft).
const SubagentsHintPriority = statusline.HintPriority - 1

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

// pill renders the background-tasks pill in Claude Code's `background`
// colour (44 on the dark theme); focused, it is drawn in reverse video
// over its text alone (Claude Code 2.1.339: `1 shell` in 38;5;44, and
// 7;38;5;44 with the focus).
func pill(c statusline.Ctx, text string, focused bool) string {
	sp := c.Theme.Spec(theme.Background)
	sp.Reverse = focused
	return sp.Render(text)
}

// In a session that runs in the background the hint stands right after
// the mode, before `esc to interrupt`, and `? for shortcuts` is not
// shown beside it: Claude Code 2.1.358 (live, captures
// cc-2.1.358/session-marks) writes `⏸ manual mode on · ← for agents ·
// esc to interrupt` in a session opened from the agents view and
// `⏸ manual mode on · ← for agents` after `claude attach`, where a
// session started in the terminal has `⏸ manual mode on · ? for
// shortcuts · ← for agents` and `… · esc to interrupt · ← for agents`.
//
// agentsSegment is the hint for the other sessions (Claude Code's fleet
// hint; docs/cc-parity/agent-panel.md §2): `← N agents` while N other
// sessions wait for the user (`← 2 agents`, `← 1 agent`), `← N done`
// when some just finished, or `← for agents`. It does not count the
// session's own subagents: the panel under the footer lists them, and
// `↓ to manage` (tasksHint) leads there.
func agentsSegment(c statusline.Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	needYou, _ := strconv.Atoi(c.Val(ValNeedYou))
	done, _ := strconv.Atoi(c.Val(ValDone))
	forAgents := c.Val(ValForAgents) == "1" && c.ComposerEmpty
	out := ""
	for _, r := range AgentsRuns(c.Glyphs.Left, needYou, done, c.Val(ValNeedCue), forAgents) {
		out += c.Theme.Render(r.Tok, r.Text)
	}
	return out, ""
}

// Run is a piece of the agents hint in its colour.
type Run struct {
	Text string
	Tok  theme.Token
}

// AgentsRuns is Claude Code's agents hint (2.1.337 gW): `← N agents`
// while N other sessions wait for the user (the count coloured by cue:
// "awaiting" warning, "done" success, dim otherwise), `← N done` when
// some just finished, else `← for agents` when forAgents; nil when
// none applies. The footer and the /btw pane share it.
func AgentsRuns(left string, needYou, done int, cue string, forAgents bool) []Run {
	left += " "
	switch {
	case needYou > 0:
		// The words are Claude Code's: `← 2 agents`, `← 1 agent`.
		word := " agents"
		if needYou == 1 {
			word = " agent"
		}
		tok := theme.Subtle
		switch cue {
		case "awaiting":
			tok = theme.Warning
		case "done":
			tok = theme.Success
		}
		return []Run{{left, theme.Subtle}, {capped(needYou), tok}, {word, theme.Subtle}}
	case done > 0:
		return []Run{{left, theme.Subtle}, {capped(done), theme.Success}, {" done", theme.Subtle}}
	case forAgents:
		return []Run{{left + "for agents", theme.Subtle}}
	}
	return nil
}

// capped writes n, or 99+ above 99 (`← 99+ agents`).
func capped(n int) string {
	if n > 99 {
		return "99+"
	}
	return itoa(n)
}

// panelHintSegment is the hint for the selected panel row; it replaces
// the mode and the key hints while the panel has the focus.
func panelHintSegment(c statusline.Ctx) (string, string) {
	h := c.Val(ValPanelHint)
	if h == "" {
		return "", ""
	}
	return c.Theme.Render(theme.Subtle, arrows(c.Glyphs, h)), ""
}

// subagentsHint is `/tasks to see subagents`: Claude Code shows it,
// before `esc to interrupt`, for 30 s after a subagent left the panel.
func subagentsHint(c statusline.Ctx) (string, string) {
	if c.Val(ValSubagentsHint) != "1" {
		return "", ""
	}
	return c.Theme.Render(theme.Subtle, "/tasks to see subagents"), ""
}

// panelCount reads a panel value (0 when unset).
func panelCount(c statusline.Ctx, name string) int {
	n, _ := strconv.Atoi(c.Val(name))
	return n
}

// tasksText is the pill's text (ValPill), by Claude Code 2.1.337's
// rules (docs/cc-parity/agent-panel.md §3; PillText).
func tasksText(c statusline.Ctx) string {
	if c.S == nil {
		return ""
	}
	return c.Val(ValPill)
}

// PillText is the background-tasks pill for the running background
// shells, monitors and agents ("" = no pill). The pill needs a task
// without a panel row: a background shell (the session's, or one its
// agents run) or a monitor. Agents alone show no pill; the panel lists
// them. With only shells and monitors it names them: `1 shell`,
// `2 monitors`, `1 shell, 2 monitors`. With background agents running
// too the count takes them in: one shell and three agents read `4
// background tasks`.
//
// Dynamic workflows have no panel row: they alone read `1 background
// dynamic workflow`; with other tasks they count as background tasks.
func PillText(shells, monitors, agents int, workflows ...int) string {
	wf := 0
	for _, n := range workflows {
		wf += n
	}
	switch {
	case shells+monitors+wf == 0:
		return ""
	case wf > 0 && shells+monitors+agents == 0:
		return plural(wf, "background dynamic workflow")
	case agents > 0 || wf > 0:
		return plural(shells+monitors+agents+wf, "background task")
	}
	var parts []string
	if shells > 0 {
		parts = append(parts, plural(shells, "shell"))
	}
	if monitors > 0 {
		parts = append(parts, plural(monitors, "monitor"))
	}
	return strings.Join(parts, ", ")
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

// tasksHint is the key hint at the end of the row, shown with the pill
// or while the panel lists agents: `↓ to manage`, or `enter to view
// tasks` while the pill is focused. Neither shows while the composer
// holds a draft (Claude Code 2.1.339: `⏵⏵ auto mode on · 1 shell`, the
// pill focused or not).
func tasksHint(c statusline.Ctx) (string, string) {
	if tasksText(c) == "" && panelCount(c, ValPanel) == 0 || !c.ComposerEmpty {
		return "", ""
	}
	if f := focusOf(c); f != nil && f.Pill == PillTasks {
		return c.Theme.Render(theme.Subtle, "enter to view tasks"), ""
	}
	if f := focusOf(c); f != nil {
		return "", "" // the agent panel has the focus: its own hint shows
	}
	if tasksText(c) == "" && c.Val(ValPanelResume) == "1" {
		// Claude Code 2.1.358 (live): the panel's only agent was
		// stopped; a message to it starts it again.
		return c.Theme.Render(theme.Subtle, c.Glyphs.Down+" to resume subagent"), ""
	}
	return c.Theme.Render(theme.Subtle, c.Glyphs.Down+" to manage"), ""
}

// Pills returns the footer parts ↓ reaches, top to bottom: the
// background-tasks pill when it shows (pill, PillText), then the agent
// panel when it lists any (agents is len(PanelRows) of the panel's
// session, which is the root while a child is viewed).
func Pills(pill string, agents int) []string {
	var out []string
	if pill != "" {
		out = append(out, PillTasks)
	}
	if agents > 0 {
		out = append(out, PillAgents)
	}
	return out
}

// WaitingRow is `✻ Waiting for N background agents to finish`, shown
// while the session is idle and background agents still run.
func WaitingRow(env dialogs.Env, s *state.Session) string {
	if s.ActiveTurn() != nil {
		return ""
	}
	n, wf := s.Agents().RunningBackground(), s.RunningWorkflows()
	if n+wf == 0 {
		return ""
	}
	// Claude Code: "Waiting for N background agents and M dynamic
	// workflows to finish".
	var parts []string
	if n > 0 {
		parts = append(parts, plural(n, "background agent"))
	}
	if wf > 0 {
		parts = append(parts, plural(wf, "dynamic workflow"))
	}
	return env.Theme.Render(theme.Subtle, env.Glyphs.Summary+" Waiting for "+strings.Join(parts, " and ")+" to finish")
}

// ElapsedSince formats an elapsed duration for panel rows.
func ElapsedSince(from, now time.Time) string {
	return anim.FormatElapsed(now.Sub(from).Truncate(time.Second))
}
