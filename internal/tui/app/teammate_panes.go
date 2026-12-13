package app

import (
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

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
// iTerm2 panes are not supported: "iterm2" falls back to in-process with
// Claude Code's fallback notice, as does "tmux" outside tmux.

// teamPanes is the TUI state of the teammate panes.
type teamPanes struct {
	seen   bool              // a team.updated arrived: the session leads a team
	panes  map[string]string // teammate session id → tmux pane id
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

// teammateBackend resolves teammateMode (--teammate-mode first): "tmux"
// for panes, "" for in-process; fallback is true when a pane was asked
// for and is not possible.
func teammateBackend(m *Model) (backend string, fallback bool) {
	mode := m.prefs.String(prefs.TeammateMode)
	if o := teammateModeOverride(); o != "" {
		mode = o
	}
	if mode == "" {
		// Claude Code 2.1.339's default (its /config shows "in-process"
		// for an unset teammateMode; live 2026-12-10).
		mode = "in-process"
	}
	inTmux := os.Getenv("TMUX") != "" && os.Getenv("TMUX_PANE") != ""
	switch mode {
	case "in-process":
		return "", false
	case "tmux", "iterm2":
		if mode == "tmux" && inTmux {
			return "tmux", false
		}
		return "", true
	default: // auto
		if inTmux {
			return "tmux", false
		}
		return "", false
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
				return m.teammateFallbackNotice()
			}
			if _, still := st.panes[r.session]; still {
				st.panes[r.session] = r.pane
				return nil
			}
			pane := r.pane // the teammate left while its pane opened
			return func() tea.Msg { _, _ = tmuxRun("kill-pane", "-t", pane); return nil }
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
	backend, fallback := teammateBackend(m)
	for _, mem := range members {
		sid := mem.SessionID
		if sid == "" || sid == lead || sid == m.s.ID() {
			continue
		}
		current[sid] = true
		if _, open := st.panes[sid]; open {
			continue
		}
		if backend != "tmux" {
			if fallback {
				cmds = append(cmds, m.teammateFallbackNotice())
			}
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
			cmds = append(cmds, func() tea.Msg { _, _ = tmuxRun("kill-pane", "-t", pane); return nil })
		}
	}
	return tea.Batch(cmds...)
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
		args = append(args, "-P", "-F", "#{pane_id}", "--", selfExe(), "attach", sid)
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

// teammateFallbackNotice tells, once, that teammates run in this session.
func (m *Model) teammateFallbackNotice() tea.Cmd {
	st := teamPaneState(m)
	if st.warned {
		return nil
	}
	st.warned = true
	hint := `To use terminal panes, set teammateMode: "tmux" in settings.`
	if m.prefs.String(prefs.TeammateMode) == "tmux" {
		hint = "Start sxh inside tmux to give each teammate a pane."
	}
	m.toast(teammateFallback+hint, noticeDefaultFor) // teammate-auto-fallback: no timeoutMs
	return nil
}
