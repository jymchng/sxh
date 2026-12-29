package hub

import (
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The agent panel under the footer, as Claude Code 2.1.337 draws it
// (docs/cc-parity/agent-panel.md; AGENT-06, AGENT-07, AGENT-08):
//
//	  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt · ↓ to manage
//
//	  ● main
//	  ◯ general-purpose  Smoke-testing the build       5m 57s · ↓ 109.4k tokens
//	  ◯ Explore          Reading the parser               12s · ↓ 5.5k tokens
//
// A `main` row, then one row per agent of the session: the glyph, the
// agent type in a column as wide as the widest type, the activity (the
// description until the agent reports one) cut with `…`, and the status
// (`<elapsed> · ↓ <tokens> tokens`) right-aligned in a column as wide as
// the widest status, two columns from the right edge.

// PanelRows returns the agents listed in the panel: the children of s
// that still run, in start order. keep is a child that stays listed
// after it finished (the one being viewed, AGENT-08); "" keeps none.
func PanelRows(s *state.Session, keep string) []*state.Subagent {
	return PanelRowsAt(s, keep, time.Time{})
}

// Linger times of finished rows in the panel (Claude Code 2.1.337): a
// child that completed leaves at once (DoneLinger is zero); a failed or
// stopped one stays FailedLinger (Claude Code's evictAfter, 30 s) with
// `failed` or `stopped` before its elapsed time, unless the user clears
// it with x. Both count from the server's end time (session.tree
// ended_at, subagent.completed).
const (
	DoneLinger   = 0 * time.Second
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
// linger time (a zero now keeps live children only). The rows keep the
// session's order (start time) and never reorder.
func PanelRowsAt(s *state.Session, keep string, now time.Time) []*state.Subagent {
	var out []*state.Subagent
	for _, a := range s.Agents().All() {
		if PanelListed(a, keep, now) {
			out = append(out, a)
		}
	}
	return out
}

// PanelListed reports that the panel lists a at now: it runs, lingers
// after it ended (a zero now: no linger), is an idle teammate, or is
// keep (the viewed agent or one of its ancestors).
func PanelListed(a *state.Subagent, keep string, now time.Time) bool {
	if a.Type == webFetchAgentType {
		// Claude Code 2.1.353 (D353-103): a web fetch is one tool call
		// in the transcript, with no agent panel row.
		return false
	}
	lingers := !now.IsZero() && now.Before(lingerUntil(a))
	return a.Live() || lingers || teamIdle(a) || (keep != "" && a.ChildID == keep)
}

// PanelNode places an agent row in the panel's tree.
type PanelNode struct {
	// Depth counts the row's listed ancestors (0: a child of main).
	Depth int
	// Parent is the listed parent's id ("" at depth 0).
	Parent string
	// Path marks the viewed agent and its ancestors: their rows carry
	// no `(+N)`.
	Path bool
}

// PanelTree maps the panel's rows (child id) to their place in the
// tree; nil lists every row at depth 0.
type PanelTree map[string]PanelNode

// PanelTreeRows orders the panel's rows as Claude Code 2.1.353 does
// while an agent is viewed (bPo, Kb, tlt; captures
// cc-2.1.353/agent-panel-tree, AGENT-37): the agents of the viewed
// one, those of its parent (its siblings and itself), and the chain of
// its ancestors, each under its parent in start order. top are main's
// children as listed (PanelRowsAt), path the agents from a child of
// main down to the viewed one (empty: main is viewed), kids the
// agents an agent started (all of them: the ones not listed are left
// out here, PanelListed). The tree has one node per row.
func PanelTreeRows(top []*state.Subagent, path []string, kids func(id string) []*state.Subagent, now time.Time) ([]*state.Subagent, PanelTree) {
	tree := PanelTree{}
	var rows []*state.Subagent
	onPath := map[string]int{}
	for i, id := range path {
		onPath[id] = i
	}
	viewed, parent := "", ""
	if n := len(path); n > 0 {
		viewed = path[n-1]
		if n > 1 {
			parent = path[n-2]
		}
	}
	var walk func(list []*state.Subagent, depth int, up string, all bool)
	walk = func(list []*state.Subagent, depth int, up string, all bool) {
		for _, a := range list {
			i, inPath := onPath[a.ChildID]
			// Only the path goes on where the viewed agent's parent is
			// not this level's parent.
			if !all && !inPath {
				continue
			}
			if !inPath && !PanelListed(a, "", now) {
				continue
			}
			rows = append(rows, a)
			tree[a.ChildID] = PanelNode{Depth: depth, Parent: up, Path: inPath}
			if !inPath || kids == nil {
				continue
			}
			next := kids(a.ChildID)
			// The viewed agent's own agents, and its parent's (the
			// viewed one and its siblings), all show.
			sub := a.ChildID == viewed || a.ChildID == parent
			if !sub && i+1 < len(path) {
				walk(pick(next, path[i+1]), depth+1, a.ChildID, false)
				continue
			}
			walk(next, depth+1, a.ChildID, sub)
		}
	}
	walk(top, 0, "", len(path) <= 1)
	return rows, tree
}

// pick is the one agent of list with the id (it stays listed as a
// member of the path).
func pick(list []*state.Subagent, id string) []*state.Subagent {
	for _, a := range list {
		if a.ChildID == id {
			return []*state.Subagent{a}
		}
	}
	return nil
}

// teamIdle reports a teammate between turns: Claude Code 2.1.339 keeps
// its row (`◯ mate  Look around   idle`) while it is on the team.
func teamIdle(a *state.Subagent) bool {
	return a.Teammate && !a.Live() && a.StoppedBy == "" && a.Status != state.AgentFailed && a.Status != state.AgentCancelled
}

// SubagentsHintFor is how long `/tasks to see subagents` shows after a
// subagent left the panel (Claude Code: 30 s).
const SubagentsHintFor = 30 * time.Second

// subagentsHinted reports a child whose end raises the hint: a
// background agent that completed (Claude Code: a failed or stopped one
// keeps its row instead).
func subagentsHinted(a *state.Subagent) bool {
	return a.Background && !a.Teammate && a.Status == state.AgentCompleted && !a.EndedAt.IsZero()
}

// SubagentsHintAt reports that a background child of s completed within
// SubagentsHintFor of now and is not listed in the panel (rows): the
// footer then points at /tasks, where finished agents stay.
func SubagentsHintAt(s *state.Session, rows []*state.Subagent, now time.Time) bool {
	listed := map[string]bool{}
	for _, a := range rows {
		listed[a.ChildID] = true
	}
	for _, a := range s.Agents().All() {
		if !subagentsHinted(a) || listed[a.ChildID] {
			continue
		}
		if !now.Before(a.EndedAt) && now.Sub(a.EndedAt) < SubagentsHintFor {
			return true
		}
	}
	return false
}

// NextSubagentsHint is when `/tasks to see subagents` leaves at now
// (zero when it does not show).
func NextSubagentsHint(s *state.Session, rows []*state.Subagent, now time.Time) time.Time {
	listed := map[string]bool{}
	for _, a := range rows {
		listed[a.ChildID] = true
	}
	var next time.Time
	for _, a := range s.Agents().All() {
		if !subagentsHinted(a) || listed[a.ChildID] {
			continue
		}
		if u := a.EndedAt.Add(SubagentsHintFor); now.Before(u) && !now.Before(a.EndedAt) && u.After(next) {
			next = u
		}
	}
	return next
}

// Panel hints (AGENT-07): the footer row while the panel has the focus
// (Claude Code replaces the mode and the key hints with them).
const (
	HintChild     = "enter to view · x to stop"
	HintChildDone = "enter to view · x to clear"
	HintMain      = "↑/↓ to select · enter to view"
	HintViewed    = "↑/↓ to select"
	HintMainShown = "↑/↓ to select"
	// HintStopAll follows the hint of an agent row while more than one
	// agent runs and the terminal is at least StopAllMinWidth wide.
	HintStopAll = "ctrl+x ctrl+k to stop all agents"
)

// StopAllMinWidth is the narrowest terminal that shows HintStopAll
// (Claude Code: 90 columns).
const StopAllMinWidth = 90

// PanelMaxRows is how many agent rows the panel shows at once (Claude
// Code's window of 5); the rest is announced by `↑ N more` on the main
// row and `↓ N more` under the last row.
const PanelMaxRows = 5

// PanelHint is the hint for the selected panel row: sel 0 is `main`, sel
// i the agent rows[i-1]; viewing is the child shown in the conversation
// ("" = main). stopAll is the bound stop-all chord ("" = unbound). ""
// when sel selects nothing.
func PanelHint(rows []*state.Subagent, sel int, viewing, stopAll string, w int) string {
	running := 0
	for _, r := range rows {
		if r.Live() {
			running++
		}
	}
	return PanelHintRunning(rows, sel, viewing, stopAll, w, running)
}

// PanelHintRunning is PanelHint with the number of running agents
// counted by the caller: Claude Code offers stop-all while more than one
// agent of the whole tree runs, listed or not (2.1.353: `ctrl+x ctrl+k
// to stop all agents` under one `general-purpose (+6)` row).
func PanelHintRunning(rows []*state.Subagent, sel int, viewing, stopAll string, w, running int) string {
	return PanelHintFold(rows, sel, viewing, stopAll, w, running, false)
}

// PanelHintFold is PanelHintRunning for a panel that folds its idle
// teammates: the fold row's hint is `enter to expand` alone, and
// collapsible (the panel is expanded and would fold) adds `esc to
// collapse` to an agent row's hint, before stop-all.
func PanelHintFold(rows []*state.Subagent, sel int, viewing, stopAll string, w, running int, collapsible bool) string {
	if sel < 0 || sel > len(rows) {
		return ""
	}
	if sel == 0 {
		if viewing == "" {
			return HintMainShown
		}
		return HintMain
	}
	a := rows[sel-1]
	if IsFold(a) {
		return HintFold
	}
	if IsWorkflowRow(a) {
		// `enter to view · x to stop`, `x to clear` once it is over.
		if a.Live() {
			return HintChild
		}
		return HintChildDone
	}
	hint := HintChild
	switch {
	case a.ChildID == viewing:
		hint = HintViewed
	case !a.Live() && !teamIdle(a):
		// An idle teammate is on the team: x stops it.
		hint = HintChildDone
	}
	if collapsible {
		hint += " · " + HintCollapse
	}
	if running > 1 && stopAll != "" && w >= StopAllMinWidth {
		hint += " · " + stopAll + " to stop all agents"
	}
	return hint
}

// panelStatus is the right column of an agent row: `<elapsed> · ↓
// <tokens> tokens`, with `failed` or `stopped` first for a row that
// lingers, and nothing for a child blocked on its own background work
// (its activity says since when).
func panelStatus(a *state.Subagent, now time.Time) string {
	if teamIdle(a) {
		word := "idle"
		if awaitingPlan(a) {
			word = "awaiting approval"
		}
		if a.Queued > 0 {
			word += " · " + itoa(a.Queued) + " queued"
		}
		return word
	}
	if !a.WaitingSince.IsZero() && a.Live() && len(a.Attention) == 0 {
		return ""
	}
	st := statsLine(a, now)
	word := ""
	switch {
	case a.Live() || a.Status == state.AgentCompleted:
	case a.Status == state.AgentFailed:
		word = "failed"
	default:
		word = "stopped"
	}
	switch {
	case word == "":
		return st
	case st == "":
		return word
	}
	return word + " · " + st
}

// panelActivity is the middle text of an agent row and its colour: the
// agent's progress label when it has one, else its description (Claude
// Code: progress.summary, else the description; 2.1.358, live: `◯
// general-purpose  Slow helper` while the agent waits for the model and
// after it was stopped, where sxh wrote `running`); a request that
// waits for the user in the warning colour (sxh: children are sessions
// with their own approvals); `<activity> · since 4:23 PM` for a child
// blocked on its own background work.
func panelActivity(env dialogs.Env, a *state.Subagent) (string, theme.Token) {
	g := env.Glyphs
	act, tok := "", theme.Subtle
	if a.Live() && a.Summary != "" {
		// Claude Code's row reads the progress label of a background
		// child.
		act = a.Summary
	}
	if a.Live() && len(a.Attention) > 0 {
		at := a.Attention[0]
		switch {
		case at.Kind != "interaction" && at.Tool != "" && !at.At.IsZero():
			act = "▲ approval: " + at.Tool + " " + g.Sep + " waiting " + ElapsedSince(at.At, env.Now)
		default:
			act = "waiting for " + map[bool]string{true: "an answer", false: "approval"}[at.Kind == "interaction"]
			if at.Tool != "" {
				act += ": " + at.Tool
			}
		}
		tok = theme.Warning
	}
	if teamIdle(a) {
		act = a.Description
	}
	act = nonEmpty(act, a.Label())
	if !a.WaitingSince.IsZero() && a.Live() && len(a.Attention) == 0 {
		// Claude Code's held row: the label, the agent's description and
		// since when (2.1.337 clt/Eat; live 2.1.353 `waiting on 4
		// subagents · Coordinate the kids · since 3:16 AM`).
		parts := []string{nonEmpty(a.Activity, "waiting")}
		if a.Description != "" {
			parts = append(parts, a.Description)
		}
		parts = append(parts, "since "+a.WaitingSince.Local().Format("3:04 PM"))
		act = strings.Join(parts, " "+g.Sep+" ")
	}
	return act, tok
}

// panelWindow is the slice of n rows shown when at most size fit and
// row at (0-based, -1 = none) must stay visible (Claude Code's h4i): the
// window ends on that row once it is past the first size rows.
func panelWindow(at, n, size int) (start, end int) {
	if size < 1 {
		size = 1
	}
	if n <= size {
		return 0, n
	}
	start = min(max(at-size+1, 0), n-size)
	return start, start + size
}

// PanelView renders the agent panel for the children of s (rows from
// PanelRowsAt); see PanelViewRows.
func PanelView(env dialogs.Env, s *state.Session, w, maxRows int, viewing, mainLabel string, sel int) []string {
	return PanelViewRows(env, FoldIdle(PanelRowsAt(s, viewing, env.Now), viewing, false), w, maxRows, viewing, mainLabel, sel)
}

// PanelViewRows renders the agent panel under the footer (AGENT-06/07/08):
// `main` then one row per agent, at most maxRows of them, the rest
// announced by `↑ N more` at the end of the main row and `↓ N more`
// under the last row (a panel with more agents than maxRows always ends
// with that row, blank when nothing is below). viewing is the child shown in the conversation
// ("" = main): its row is `●` and bold, the others `◯` and dim. sel is
// the focused row: 0 = main, i = rows[i-1], -1 = the panel has no focus;
// the selected row has `❯` in column 0 and the suggestion colour. nil
// when there is nothing to list.
func PanelViewRows(env dialogs.Env, rows []*state.Subagent, w, maxRows int, viewing, mainLabel string, sel int) []string {
	return PanelViewRowsDecorated(env, rows, w, maxRows, viewing, mainLabel, sel, nil)
}

// PanelViewRowsDecorated is PanelViewRows with rows whose text a
// subagentStatusLine command replaced (child id → content, SGR kept).
func PanelViewRowsDecorated(env dialogs.Env, rows []*state.Subagent, w, maxRows int, viewing, mainLabel string, sel int, deco map[string]string) []string {
	return PanelViewTree(env, rows, nil, w, maxRows, viewing, mainLabel, sel, deco)
}

// PanelViewTree is PanelViewRowsDecorated with the rows placed in a tree
// (PanelTreeRows), as Claude Code 2.1.353 draws the panel while an agent
// is viewed (AGENT-37):
//
//	  ◯ main
//	  ◯ general-purpose      Coordinate the kids              37s · ↓ 110 tokens
//	❯ ├ ● general-purpose    Building sxh binary              36s · ↓ 110 tokens
//	    ├ ◯ general-purpose  Grand alpha work                 34s · ↓ 110 tokens
//	    └ ◯ general-purpose  Grand beta work                  33s · ↓ 110 tokens
//	  ├ ◯ general-purpose    Searching auth code              35s · ↓ 110 tokens
//
// A row below its listed parent starts with two spaces per level past
// the first and `├ ` (another row of the same parent follows, anywhere
// in the list) or `└ ` (the last one); a row whose parent scrolled out
// of the window has no connector. The connector is taken from the name
// column, which counts two columns per level, so the activity and status
// columns stay aligned. The viewed agent and its ancestors carry no
// `(+N)`.
func PanelViewTree(env dialogs.Env, rows []*state.Subagent, tree PanelTree, w, maxRows int, viewing, mainLabel string, sel int, deco map[string]string) []string {
	if len(rows) == 0 && viewing == "" {
		return nil
	}
	th, g := env.Theme, env.Glyphs
	const rightPad = 2
	// style renders one piece of a row: the suggestion colour on the
	// selected row, bold on the viewed one, dim on the others.
	style := func(tok theme.Token, viewed bool, s string) string {
		if s == "" {
			return ""
		}
		sp := th.Spec(tok)
		if viewed {
			sp.Bold = true
		}
		return sp.Render(s)
	}
	role := func(selected, viewed bool) theme.Token {
		switch {
		case selected:
			return theme.Suggestion
		case viewed:
			return theme.Text
		}
		return theme.Subtle
	}
	prefix := func(selected bool) string {
		if selected {
			return th.Render(theme.Suggestion, g.Prompt) + " "
		}
		return "  "
	}
	glyphOf := func(viewed bool) string {
		if viewed {
			return g.Bullet
		}
		return g.RadioOff
	}
	glyphW := max(term.Width(g.Bullet), term.Width(g.RadioOff))
	padTo := func(s string, n int) string {
		if d := n - term.Width(s); d > 0 {
			return s + strings.Repeat(" ", d)
		}
		return s
	}
	// The window follows the selected row, or the viewed one while
	// nothing is selected.
	at := sel - 1
	if sel < 1 {
		at = -1
		for i, a := range rows {
			if a.ChildID == viewing && viewing != "" {
				at = i
			}
		}
	}
	start, end := panelWindow(at, len(rows), maxRows)

	// The main row, with `↑ N more` at its right end when rows scrolled
	// off above.
	var out []string
	mainSel, mainViewed := sel == 0, viewing == ""
	main := prefix(mainSel) + style(role(mainSel, mainViewed), mainViewed, glyphOf(mainViewed)+" "+term.Sanitize(nonEmpty(mainLabel, "main"), term.Inline))
	if start > 0 {
		more := th.Render(theme.Subtle, g.Up+" "+itoa(start)+" more")
		if pad := w - rightPad - 1 - term.Width(main) - term.Width(more); pad >= 1 {
			main += strings.Repeat(" ", pad) + more
		}
	}
	if !OnlyWorkflowRows(rows, viewing) {
		// Workflow rows alone have no `main` above them.
		out = append(out, term.Truncate(main, w))
	}

	// Column widths over every listed row, so the columns do not move
	// while the window scrolls.
	names := make([]string, len(rows))
	stats := make([]string, len(rows))
	suffixes := make([]string, len(rows))
	nameW, statW := 4, 0
	for i, a := range rows {
		if IsFold(a) {
			continue // the fold row has no columns
		}
		names[i] = term.Sanitize(a.TypeName(), term.Inline)
		if a.Teammate && a.Name != "" {
			names[i] = term.Sanitize(a.Name, term.Inline) // Claude Code lists a teammate by name
		}
		node := tree[a.ChildID]
		if a.Descendants > 0 && !node.Path {
			suffixes[i] = " (+" + itoa(a.Descendants) + ")"
		}
		nameW = max(nameW, 2*node.Depth+term.Width(names[i])+term.Width(suffixes[i]))
		if IsWorkflowRow(a) {
			continue // its count follows the bar
		}
		stats[i] = panelStatus(a, env.Now)
		statW = max(statW, term.Width(stats[i]))
	}
	nameW = min(nameW, 28)
	// connector is the tree's `├ ` / `└ ` of row i (Claude Code: only
	// while the parent's row is in the window).
	index := make(map[string]int, len(rows))
	for i, a := range rows {
		index[a.ChildID] = i
	}
	connector := func(i int) string {
		node := tree[rows[i].ChildID]
		if node.Depth == 0 || node.Parent == "" {
			return ""
		}
		if p, ok := index[node.Parent]; !ok || p < start {
			return ""
		}
		branch := g.BoxBL
		for _, b := range rows[i+1:] {
			if tree[b.ChildID].Parent == node.Parent {
				branch = g.BoxL
				break
			}
		}
		return strings.Repeat("  ", node.Depth-1) + branch + " "
	}
	lead := 2 + glyphW + 1 // the marker column, the glyph, a space
	for i := start; i < end; i++ {
		a := rows[i]
		selected, viewed := i == sel-1, a.ChildID == viewing
		tok := role(selected, viewed)
		if IsFold(a) {
			// `◯ 3 idle agents`: dim, the suggestion colour when selected.
			line := prefix(selected) + style(tok, false, padTo(glyphOf(false), glyphW)+" "+a.Name)
			out = append(out, term.Truncate(line, w-rightPad))
			continue
		}
		if IsWorkflowRow(a) {
			out = append(out, workflowRowLine(env, a, selected, nameW, w-rightPad))
			continue
		}
		// The glyph takes the outcome's colour on a finished row.
		glyphTok := tok
		switch {
		case a.Live(), teamIdle(a):
		case a.Status == state.AgentCompleted:
			glyphTok = theme.Success
		default:
			glyphTok = theme.Error
		}
		conn := connector(i)
		connW := term.Width(conn)
		if conn != "" {
			// The connector is dim unless the row is selected or viewed.
			ctok := theme.Subtle
			if selected || viewed {
				ctok = theme.Text
			}
			conn = th.Render(ctok, conn)
		}
		if c := deco[a.ChildID]; c != "" {
			line := prefix(selected) + conn + style(glyphTok, viewed, padTo(glyphOf(viewed), glyphW)+" ") + c
			out = append(out, term.Truncate(line, w-rightPad))
			continue
		}
		suffix := suffixes[i]
		boxW := max(nameW-connW, 1)
		name := term.TruncateWith(names[i], max(boxW-term.Width(suffix), 1), g.Ellipsis)
		label := style(tok, viewed, name) + th.Render(theme.Subtle, suffix)
		line := prefix(selected) + conn + style(glyphTok, viewed, padTo(glyphOf(viewed), glyphW)+" ") + label +
			strings.Repeat(" ", max(boxW-term.Width(name)-term.Width(suffix), 0))
		act, actTok := panelActivity(env, a)
		if actTok != theme.Warning || selected {
			actTok = tok
		}
		// The status never takes the selection colour.
		statTok := theme.Subtle
		if selected || viewed {
			statTok = theme.Text
		}
		stat := stats[i]
		col := statW // the status column; none for a row without status
		if stat == "" {
			col = 0
		}
		gap := 0
		if col > 0 {
			gap = 1
		}
		mid := w - rightPad - lead - nameW - 2 - gap - col
		switch {
		case mid >= 1:
			m := term.TruncateWith(term.Sanitize(act, term.Inline), mid, g.Ellipsis)
			line += "  " + style(actTok, viewed, m) + strings.Repeat(" ", mid-term.Width(m))
			if col > 0 {
				line += " " + strings.Repeat(" ", col-term.Width(stat)) + style(statTok, viewed, stat)
			}
		case col > 0:
			// No room for the activity: the status follows the type
			// after one space and is cut at the edge.
			line += " " + style(statTok, viewed, term.TruncateWith(stat, max(w-lead-nameW-1, 1), g.Ellipsis))
		}
		out = append(out, term.Truncate(line, w))
	}
	if len(rows) > max(maxRows, 1) {
		// A panel that scrolls keeps one row for `↓ N more`, blank while
		// the window is at the end, so the panel's height does not move.
		below := ""
		if more := len(rows) - end; more > 0 {
			below = "  " + th.Render(theme.Subtle, g.Down+" "+itoa(more)+" more")
		}
		out = append(out, below)
	}
	return out
}
