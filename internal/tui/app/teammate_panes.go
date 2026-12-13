package app

import (
	"errors"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/procwrap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Teammate display (teammateMode, the TUI side of agent teams): Claude
// Code 2.1.339 runs each teammate of a team lead either in the lead's
// process ("in-process") or in a terminal pane of its own ("tmux",
// "iterm2"); "auto" (the default) picks tmux panes inside tmux and
// in-process elsewhere. In sxh the daemon always runs a teammate (it is
// a subagent session of the lead, docs/protocol/agents.md "Agent
// teams"): the TUI only shows it. With tmux panes, the lead's TUI opens
// a tmux pane per teammate running `sxh attach <teammate session>`, as
// Claude Code splits its window:
//
//   - the first teammate splits the lead's pane horizontally, 70% wide;
//   - each next one splits the last teammate's pane vertically;
//   - a pane is titled with the teammate's name and its border takes the
//     teammate's colour;
//   - a pane closes when its teammate leaves the team.
//
// Inside iTerm2, "iterm2" and "auto" split iTerm2 panes with the it2
// command line tool instead (teammate_iterm.go, owner decision OWN-035):
// the first teammate to the right of the lead, the next ones stacked
// below it. A pane that cannot be opened falls back to in-process with
// Claude Code's notice, as does "tmux" outside tmux.

// teamPanes is the TUI state of the teammate panes.
type teamPanes struct {
	seen   bool              // a team.updated arrived: the session leads a team
	panes  map[string]string // teammate session id → tmux pane id, or "iterm2:<iTerm2 session id>"
	order  []string          // teammate sessions in pane order
	warned bool              // the fallback notice was shown
}

func teamPaneState(m *Model) *teamPanes { return feature[teamPanes](m, "team_panes") }

// tmuxRun runs tmux for the teammate panes (tests replace it).
var tmuxRun term.TmuxRunner = term.ExecTmux

// selfExe is the sxh binary the panes run (tests replace it).
var selfExe = func() string {
	if p, err := os.Executable(); err == nil {
		return p
	}
	return "sxh"
}

// teammateModes are teammateMode's values, in Claude Code's order.
var teammateModes = []string{"auto", "tmux", "iterm2", "in-process"}

// teammateFallback is Claude Code's notice when a teammate cannot have a
// pane of its own.
const teammateFallback = "couldn't open a teammate pane, so the teammate is running in this session instead. "

// agentTeamsOn reports whether the session has agent teams: the client
// asked for them (session config agent_teams), the environment turns
// them on, or the daemon published a team.
func agentTeamsOn(m *Model) bool {
	if teamPaneState(m).seen || m.s.Info().Config["agent_teams"] == "true" {
		return true
	}
	for _, k := range []string{"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS", "SXH_EXPERIMENTAL_AGENT_TEAMS"} {
		if v := strings.ToLower(os.Getenv(k)); v == "1" || v == "true" || v == "yes" || v == "on" {
			return true
		}
	}
	return false
}

// teammateModeArgs is the command line --teammate-mode is read from (a
// variable for the tests).
var teammateModeArgs = func() []string { return os.Args[1:] }

// teammateModeOverride is the --teammate-mode of the command line, ""
// without one. Claude Code 2.1.339 reads it from argv outside its option
// table, and it wins over the teammateMode setting for the process.
func teammateModeOverride() string {
	args := teammateModeArgs()
	for i, a := range args {
		if a == "--" {
			break
		}
		v, ok := "", false
		switch {
		case a == "--teammate-mode" && i+1 < len(args):
			v, ok = args[i+1], true
		case strings.HasPrefix(a, "--teammate-mode="):
			v, ok = strings.TrimPrefix(a, "--teammate-mode="), true
		}
		if ok && slices.Contains(teammateModes, v) {
			return v
		}
	}
	return ""
}

// teammateModeLabel is /config's row label: "Teammate mode
// [overridden: <mode>]" while --teammate-mode overrides the setting, as
// Claude Code 2.1.339 writes it.
func teammateModeLabel(*Model) string {
	if o := teammateModeOverride(); o != "" {
		return "Teammate mode [overridden: " + o + "]"
	}
	return "Teammate mode"
}

// effectiveTeammateMode is teammateMode with --teammate-mode first.
func effectiveTeammateMode(m *Model) string {
	mode := m.prefs.String(prefs.TeammateMode)
	if o := teammateModeOverride(); o != "" {
		mode = o
	}
	if mode == "" {
		// Claude Code 2.1.339's default (its /config shows "in-process"
		// for an unset teammateMode; live 2026-12-10).
		mode = "in-process"
	}
	return mode
}

// teammateBackend resolves teammateMode (--teammate-mode first) as
// Claude Code's BackendRegistry: "tmux" or "iterm2" for panes, "" for
// in-process; fallback is true when a pane was asked for and is not
// possible, with notice the text to show (""  = the general fallback
// notice). An "iterm2" answer still needs it2 to be reachable, which
// the pane's command checks (it runs a login shell).
func teammateBackend(m *Model) (backend string, fallback bool, notice string) {
	mode := effectiveTeammateMode(m)
	inTmux := os.Getenv("TMUX") != "" && os.Getenv("TMUX_PANE") != ""
	switch mode {
	case "in-process":
		return "", false, ""
	case "iterm2":
		// An explicit "iterm2" is not replaced by tmux, even inside
		// tmux.
		if !inITerm2() {
			return "", true, itermNotInITerm2
		}
		return "iterm2", false, ""
	case "tmux":
		if inTmux {
			return "tmux", false, ""
		}
		return "", true, ""
	default: // auto
		if inTmux {
			return "tmux", false, ""
		}
		if inITerm2() {
			return "iterm2", false, ""
		}
		return "", false, ""
	}
}

type teamMember struct {
	Name      string `json:"name"`
	Color     string `json:"color"`
	SessionID string `json:"session_id"`
}

// teamPaneMsg reports a pane opened for a teammate session.
type teamPaneMsg struct {
	session, pane string
	err           error
	notice        string // the fallback text to show ("" = the general one)
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "team.updated" {
			return nil
		}
		var p struct {
			Lead    string       `json:"lead_session_id"`
			Members []teamMember `json:"members"`
		}
		if ev.Decode(&p) != nil {
			return nil
		}
		return m.syncTeamPanes(p.Lead, p.Members)
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		r, ok := msg.(teamPaneMsg)
		if !ok {
			return nil
		}
		return func(m *Model, _ tea.Msg) tea.Cmd {
			st := teamPaneState(m)
			if r.err != nil || r.pane == "" {
				delete(st.panes, r.session)
				if i := slices.Index(st.order, r.session); i >= 0 {
					st.order = slices.Delete(st.order, i, i+1)
				}
				return m.teammateFallbackNotice(r.notice)
			}
			if _, still := st.panes[r.session]; still {
				st.panes[r.session] = r.pane
				return nil
			}
			return closeTeammatePane(r.pane) // the teammate left while its pane opened
		}
	})
}

// syncTeamPanes opens a pane for each new teammate and closes the panes
// of those that left.
func (m *Model) syncTeamPanes(lead string, members []teamMember) tea.Cmd {
	st := teamPaneState(m)
	st.seen = true
	if st.panes == nil {
		st.panes = map[string]string{}
	}
	current := map[string]bool{}
	var cmds []tea.Cmd
	backend, fallback, notice := teammateBackend(m)
	for _, mem := range members {
		sid := mem.SessionID
		if sid == "" || sid == lead || sid == m.s.ID() {
			continue
		}
		current[sid] = true
		if _, open := st.panes[sid]; open {
			continue
		}
		if backend == "" {
			if fallback {
				cmds = append(cmds, m.teammateFallbackNotice(notice))
			}
			continue
		}
		if backend == "iterm2" {
			st.panes[sid] = "pending"
			st.order = append(st.order, sid)
			cmds = append(cmds, openITermPane(sid, effectiveTeammateMode(m) == "iterm2"))
			continue
		}
		target, vertical := os.Getenv("TMUX_PANE"), false
		if n := len(st.order); n > 0 {
			if last := st.panes[st.order[n-1]]; last != "" && last != "pending" {
				target, vertical = last, true
			}
		}
		st.panes[sid] = "pending"
		st.order = append(st.order, sid)
		cmds = append(cmds, openTeammatePane(sid, mem, target, vertical))
	}
	for sid, pane := range st.panes {
		if current[sid] {
			continue
		}
		delete(st.panes, sid)
		for i, s := range st.order {
			if s == sid {
				st.order = append(st.order[:i], st.order[i+1:]...)
				break
			}
		}
		if pane != "" && pane != "pending" {
			cmds = append(cmds, closeTeammatePane(pane))
		}
	}
	return tea.Batch(cmds...)
}

// teammateCommand is the command of a teammate's pane: `sxh attach
// <session>`, under the corporate launcher when one is configured
// (internal/procwrap). As in Claude Code, a launcher that cannot be used
// is an error: the pane is not started unwrapped.
func teammateCommand(sid string) ([]string, error) {
	return procwrap.Wrap([]string{selfExe(), "attach", sid}, procwrap.ForTeammate)
}

// closeTeammatePane closes a tmux or iTerm2 pane.
func closeTeammatePane(pane string) tea.Cmd {
	return func() tea.Msg {
		if id, ok := strings.CutPrefix(pane, itermPanePrefix); ok {
			itermBackend.kill(id)
		} else {
			_, _ = tmuxRun("kill-pane", "-t", pane)
		}
		return nil
	}
}

// openITermPane splits an iTerm2 pane as Claude Code does and runs
// `sxh attach <session>` in it. explicit: teammateMode is "iterm2" (an
// unreachable it2 is then reported with Claude Code's error text).
func openITermPane(sid string, explicit bool) tea.Cmd {
	return func() tea.Msg {
		if !itermBackend.available() {
			notice := ""
			if explicit {
				notice = itermNoIt2
			}
			return teamPaneMsg{session: sid, err: errors.New("it2 is not reachable"), notice: notice}
		}
		self, err := teammateCommand(sid)
		if err != nil {
			return teamPaneMsg{session: sid, err: err, notice: err.Error()}
		}
		id, err := itermBackend.create()
		if err != nil {
			return teamPaneMsg{session: sid, err: err}
		}
		for i, a := range self {
			self[i] = shellQuote(a)
		}
		if err := itermBackend.send(id, strings.Join(self, " ")); err != nil {
			itermBackend.kill(id)
			return teamPaneMsg{session: sid, err: err}
		}
		return teamPaneMsg{session: sid, pane: itermPanePrefix + id}
	}
}

// openTeammatePane splits target as Claude Code does and runs
// `sxh attach <session>` in the new pane.
func openTeammatePane(sid string, mem teamMember, target string, vertical bool) tea.Cmd {
	return func() tea.Msg {
		args := []string{"split-window", "-d", "-t", target}
		if vertical {
			args = append(args, "-v")
		} else {
			args = append(args, "-h", "-l", "70%")
		}
		self, werr := teammateCommand(sid)
		if werr != nil {
			return teamPaneMsg{session: sid, err: werr, notice: werr.Error()}
		}
		args = append(append(args, "-P", "-F", "#{pane_id}", "--"), self...)
		pane, err := tmuxRun(args...)
		if err != nil || pane == "" {
			return teamPaneMsg{session: sid, err: err}
		}
		if mem.Name != "" {
			_, _ = tmuxRun("select-pane", "-t", pane, "-T", mem.Name)
		}
		if c := tmuxColour(mem.Color); c != "" {
			_, _ = tmuxRun("set-option", "-p", "-t", pane, "pane-border-style", "fg="+c)
			_, _ = tmuxRun("set-option", "-p", "-t", pane, "pane-active-border-style", "fg="+c)
		}
		return teamPaneMsg{session: sid, pane: pane}
	}
}

// tmuxColour maps a teammate colour name to a tmux colour.
func tmuxColour(c string) string {
	switch c {
	case "red", "blue", "green", "yellow", "magenta", "cyan":
		return c
	case "purple":
		return "magenta"
	case "orange":
		return "colour208"
	case "pink":
		return "colour205"
	}
	return ""
}

// teammateFallbackNotice tells, once, that teammates run in this
// session. text replaces the general notice (Claude Code's error of an
// explicit "iterm2" that cannot be used).
func (m *Model) teammateFallbackNotice(text string) tea.Cmd {
	st := teamPaneState(m)
	if st.warned {
		return nil
	}
	st.warned = true
	if text != "" {
		m.toast(text, noticeDefaultFor) // as the auto fallback: no timeoutMs
		return nil
	}
	hint := `To use terminal panes, set teammateMode: "tmux" in settings.`
	switch {
	case effectiveTeammateMode(m) == "tmux":
		hint = "Start sxh inside tmux to give each teammate a pane."
	case inITerm2():
		hint = itermForceHint
	}
	m.toast(teammateFallback+hint, noticeDefaultFor) // teammate-auto-fallback: no timeoutMs
	return nil
}
