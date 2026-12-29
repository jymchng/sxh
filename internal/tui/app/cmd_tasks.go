package app

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Background tasks glue (TUI-5): seeding the background and subagent
// mirrors from sxh-daemon on attach, the /tasks pane, its stop and log intents,
// Ctrl+B promotion (tool.background), /stop and Ctrl+X Ctrl+K stop-all.

// GateBackgroundWork opens /tasks: any of processes, monitors, subagents.
const GateBackgroundWork daemonlink.Gate = "background_work"

func init() {
	daemonlink.RegisterGate(GateBackgroundWork, []string{"process.list", "monitor.list", "session.tree"},
		"processes", "monitors", "subagents")
}

// asyncMsg carries a function the UI goroutine applies after an RPC.
type asyncMsg struct{ apply func(m *Model) tea.Cmd }

// async runs work off the UI goroutine; its returned function runs on the
// UI goroutine with the model (work must not touch the model).
func async(work func() func(m *Model) tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		fn := work()
		if fn == nil {
			return nil
		}
		return asyncMsg{apply: fn}
	}
}

// freshAsync is async for a list request whose answer replaces state
// that events also change (state.LiveGen): an answer overtaken by an
// event of its area is dropped and the request made again (again), as
// mods.list (MOD-102).
func freshAsync(m *Model, area string, work func() func(*Model) tea.Cmd, again func(*Model) tea.Cmd) tea.Cmd {
	sid, seen := m.s.ID(), m.s.LiveGen(area)
	return async(func() func(*Model) tea.Cmd {
		apply := work()
		if apply == nil {
			return nil
		}
		return func(m *Model) tea.Cmd {
			if m.s.ID() != sid {
				return nil
			}
			if m.s.LiveGen(area) != seen {
				return again(m)
			}
			return apply(m)
		}
	})
}

// callInto calls a method and decodes the result into out.
func callInto(link daemonlink.Link, ctx context.Context, method string, params, out any) error {
	return link.Call(ctx, method, params, out)
}

// rpcErrText is the daemon's error text, without the method prefix.
func rpcErrText(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) && re.Message != "" {
		return re.Message
	}
	return err.Error()
}

// Actions of this area.
const (
	ActBackground keymap.Action = "task:background" // ctrl+b (twice inside tmux), ctrl+x ctrl+b
)

func init() {
	keymap.RegisterAction(keymap.ActionInfo{Name: ActBackground, Description: "Move the running shell command to the background"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Global, Keys: "ctrl+b", Action: ActBackground})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Global, Keys: "ctrl+x ctrl+b", Action: ActBackground})

	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(asyncMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return msg.(asyncMsg).apply(m) }
	})
	RegisterAttachHook(seedBackground)

	commands.Register(&commands.Command{
		Name: "tasks", Aliases: []string{"bashes"}, Description: "View and manage this session's background work",
		Gate: string(GateBackgroundWork),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			if m.pillText() == dialogs.SetupPillText {
				return m.openSetupScan(false)
			}
			d := m.newTasks()
			return tea.Batch(m.Push(d), d.OpenOnlyAgent(m.env()))
		},
	})
	commands.Register(&commands.Command{
		// /stop is already the alias of /interrupt (core); stopping every
		// subagent is /stop-agents and Ctrl+X Ctrl+K twice.
		Name: "stop-agents", Description: "Stop all running subagents",
		Gate: string(daemonlink.GateAgentCancel),
		Run: func(h commands.Host, args string) tea.Cmd {
			return h.(host).m.stopAllAgents()
		},
	})

	RegisterActionHandler(keymap.AgentsStopAll, func(m *Model, key string) tea.Cmd {
		// KEY-07: Claude Code's chat:killAgents. Two presses within 3 s
		// stop the running child agents; the turn keeps running.
		if m.panelSession().Agents().Running() == 0 {
			m.toasts.Show("Nothing to stop", m.now, 2*time.Second)
			return nil
		}
		st := bgUI(m)
		if !st.stopAllAt.IsZero() && m.now.Sub(st.stopAllAt) < stopAgentsWindow {
			st.stopAllAt = time.Time{}
			m.toasts.Clear()
			return m.stopAllAgents()
		}
		st.stopAllAt = m.now
		m.toasts.Show("Press "+keyFor(m, keymap.Global, keymap.AgentsStopAll, "ctrl+x ctrl+k")+" again to stop background agents", m.now, stopAgentsWindow)
		return nil
	})
	RegisterActionHandler(ActBackground, func(m *Model, key string) tea.Cmd { return m.promoteShell(key) })

	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.TaskStopIntent, dialogs.TaskLogsIntent, dialogs.TaskStopAllIntent:
		default:
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			switch r := msg.(type) {
			case dialogs.TaskStopIntent:
				return m.stopTask(r)
			case dialogs.TaskLogsIntent:
				return m.readLogs(r)
			case dialogs.TaskStopAllIntent:
				return m.stopAllAgents()
			}
			return nil
		}
	})
}

func keyFor(m *Model, ctx keymap.Context, a keymap.Action, def string) string {
	if ks := m.keys.KeysFor(ctx, a); len(ks) > 0 {
		return ks[0]
	}
	return def
}

// stopAgentsWindow is Claude Code's kill-agents confirmation window
// (binary: GZe=3000).
const stopAgentsWindow = 3 * time.Second

// bgState is per-model UI state of this area.
type bgState struct {
	stopAllAt time.Time
	ctrlBAt   time.Time
}

func bgUI(m *Model) *bgState { return feature[bgState](m, "tui5.bg") }

// seedBackground reads the background lists and the subagent tree of the
// attached session (events before the attach cursor are not replayed).
func seedBackground(m *Model) tea.Cmd {
	if m.s.ID() == "" {
		return nil
	}
	var cmds []tea.Cmd
	if m.gate(string(daemonlink.GateProcesses)) {
		cmds = append(cmds, seedProcesses(m))
	}
	if m.gate(string(daemonlink.GateMonitors)) {
		cmds = append(cmds, seedMonitors(m))
	}
	if m.gate(string(daemonlink.GateSchedules)) {
		cmds = append(cmds, seedSchedules(m))
	}
	if m.gate(string(daemonlink.GateGoals)) {
		cmds = append(cmds, seedGoal(m))
	}
	if m.gate(string(daemonlink.GateSessionTree)) {
		cmds = append(cmds, refreshTree(m))
	}
	return tea.Batch(cmds...)
}

// bgListed is the answer of process.list, monitor.list and schedule.list.
type bgListed struct {
	Processes []state.Process  `json:"processes"`
	Monitors  []state.Monitor  `json:"monitors"`
	Schedules []state.Schedule `json:"schedules"`
}

func seedProcesses(m *Model) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return freshAsync(m, state.LiveProcesses, func() func(*Model) tea.Cmd {
		var r bgListed
		if err := callInto(link, ctx, "process.list", map[string]any{"session_id": sid}, &r); err != nil {
			return nil
		}
		return func(m *Model) tea.Cmd { m.s.SeedProcesses(r.Processes); return nil }
	}, seedProcesses)
}

func seedMonitors(m *Model) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return freshAsync(m, state.LiveMonitors, func() func(*Model) tea.Cmd {
		var r bgListed
		if err := callInto(link, ctx, "monitor.list", map[string]any{"session_id": sid}, &r); err != nil {
			return nil
		}
		return func(m *Model) tea.Cmd { m.s.SeedMonitors(r.Monitors); return nil }
	}, seedMonitors)
}

func seedSchedules(m *Model) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return freshAsync(m, state.LiveSchedules, func() func(*Model) tea.Cmd {
		var r bgListed
		if err := callInto(link, ctx, "schedule.list", map[string]any{"session_id": sid}, &r); err != nil {
			return nil
		}
		return func(m *Model) tea.Cmd { m.s.SeedSchedules(r.Schedules); return nil }
	}, seedSchedules)
}

func seedGoal(m *Model) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return freshAsync(m, state.LiveGoal, func() func(*Model) tea.Cmd {
		var r struct {
			Goal *state.Goal `json:"goal"`
		}
		if err := callInto(link, ctx, "session.goal.get", map[string]any{"session_id": sid}, &r); err != nil {
			return nil
		}
		return func(m *Model) tea.Cmd { m.s.SeedGoal(r.Goal); return nil }
	}, seedGoal)
}

// refreshTree reads session.tree for the viewed session.
func refreshTree(m *Model) tea.Cmd {
	if childView(m) != nil {
		return m.pollRootTree() // the panel lists the root's children
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return freshAsync(m, state.LiveTree, func() func(*Model) tea.Cmd {
		var r struct {
			Root state.TreeNode `json:"root"`
		}
		if err := callInto(link, ctx, "session.tree", map[string]any{"session_id": sid}, &r); err != nil {
			return nil
		}
		return func(m *Model) tea.Cmd { m.s.SeedTree(r.Root); return nil }
	}, refreshTree)
}

// stopTask stops a process, a monitor or a subagent.
func (m *Model) stopTask(r dialogs.TaskStopIntent) tea.Cmd {
	if !m.o.Role.CanSubmit() {
		m.toasts.Show("stopping tasks needs a controller role", m.now, 3*time.Second)
		return nil
	}
	method, params := "", map[string]any{}
	switch r.Kind {
	case dialogs.TaskSetup:
		return m.setupStop()
	case dialogs.TaskShell:
		method, params["process_id"] = "process.stop", r.ID
	case dialogs.TaskMonitor:
		method, params["monitor_id"] = "monitor.stop", r.ID
	case dialogs.TaskAgent:
		if !m.gate(string(daemonlink.GateAgentCancel)) {
			return m.unavailable("stopping agents", string(daemonlink.GateAgentCancel))
		}
		if cmd, asked := m.askDirtyWorktree(r); asked {
			return cmd
		}
		if r.FromDetail {
			// Claude Code 2.1.358 (live): stopping an agent from its
			// detail closes the dialog.
			r.FromDetail, r.Confirmed = false, true
			return tea.Batch(dialogs.Close(dialogs.TasksID, ""), m.stopTask(r))
		}
		method, params["session_id"] = "agent.cancel", r.ID
	case dialogs.TaskScheduled:
		method, params["schedule_id"] = "schedule.delete", r.ID
	case dialogs.TaskGoal:
		method, params["session_id"] = "session.goal.clear", m.s.ID()
	case dialogs.TaskScript:
		id, _ := strconv.Atoi(r.ID)
		method, params["session_id"], params["id"] = "session.code_mode.stop", m.s.ID(), id
	default:
		return nil
	}
	if r.Kind == dialogs.TaskScheduled || r.Kind == dialogs.TaskGoal {
		// Confirmed in the dialog; the transcript says "Goal cleared:
		// <condition>" when goal.cleared arrives (BG-27).
		link, ctx := m.o.Link, m.ctx
		return async(func() func(*Model) tea.Cmd {
			err := link.Call(ctx, method, params, nil)
			return func(m *Model) tea.Cmd {
				if err != nil {
					m.toasts.Show("stop failed: "+rpcErrText(err), m.now, 5*time.Second)
				}
				return nil
			}
		})
	}
	m.s.Background().NoteUserStop(r.ID)
	link, ctx := m.o.Link, m.ctx
	label := r.Label
	own, scope := m.agentScope(r.Kind == dialogs.TaskAgent)
	if r.Session != "" {
		// A subagent's shell: as controller on the child (agents.md
		// §3.3). Its foreground command is moved to the background
		// first (tool.background), then stopped.
		scope = r.Session
	}
	call, child := r.Call, r.Session
	return async(func() func(*Model) tea.Cmd {
		err := asAttached(ctx, link, own, scope, daemonlink.RoleController, func() error {
			if call != "" {
				var p struct {
					ID string `json:"id"`
				}
				if err := callInto(link, ctx, "tool.background", map[string]any{"session_id": child, "call_id": call}, &p); err != nil {
					return err
				}
				params["process_id"] = p.ID
			}
			return callInto(link, ctx, method, params, nil)
		})
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.toasts.Show("stop failed: "+rpcErrText(err), m.now, 5*time.Second)
				return nil
			}
			m.toasts.Show("Stopped "+clip(label, 40), m.now, 3*time.Second)
			if r.Kind == dialogs.TaskAgent {
				return refreshTree(m)
			}
			return nil
		}
	})
}

func clip(s string, n int) string {
	rs := []rune(strings.TrimSpace(s))
	if len(rs) > n {
		return string(rs[:n-1]) + "…"
	}
	return string(rs)
}

// readLogs reads a log page for the tasks pane.
func (m *Model) readLogs(r dialogs.TaskLogsIntent) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	params := map[string]any{"process_id": r.ProcessID}
	if r.TailLines > 0 {
		params["tail_lines"] = r.TailLines
	} else {
		params["offset"] = r.Offset
		if r.MaxBytes > 0 {
			params["max_bytes"] = r.MaxBytes
		}
	}
	return async(func() func(*Model) tea.Cmd {
		var res struct {
			Chunk      string `json:"chunk"`
			Offset     int64  `json:"offset"`
			NextOffset int64  `json:"next_offset"`
			End        int64  `json:"end"`
			EOF        bool   `json:"eof"`
		}
		err := callInto(link, ctx, "process.logs", params, &res)
		return func(m *Model) tea.Cmd {
			d, ok := m.dlg.Get(dialogs.TasksID).(*dialogs.Tasks)
			if !ok {
				return nil
			}
			msg := ""
			if err != nil {
				msg = rpcErrText(err)
			}
			d.SetLogs(r.ProcessID, res.Chunk, res.Offset, res.NextOffset, res.End, res.EOF, msg)
			return nil
		}
	})
}

// GateAgentCancelAll: agent.cancel_all (one grouped stop notice).
const GateAgentCancelAll daemonlink.Gate = "agent_cancel_all"

func init() { daemonlink.RegisterGate(GateAgentCancelAll, []string{"agent.cancel_all"}) }

// AgentsStoppedText is Claude Code's `agents_killed` row.
const AgentsStoppedText = "Background agents stopped"

// stopAllAgents cancels every running subagent of the viewed session.
func (m *Model) stopAllAgents() tea.Cmd { return m.stopAgents(false) }

// stopBackgroundAgents is Ctrl+C on the idle session (Claude Code's
// stop-background-work): the running agents stop, the session's agent
// hears of it at its next turn (passive) and the transcript gets the
// `∷ Background agents stopped` row. Nil when none runs or this client
// may not stop them.
func (m *Model) stopBackgroundAgents() tea.Cmd {
	if !m.gate(string(daemonlink.GateAgentCancel)) || !m.o.Role.CanSubmit() {
		return nil
	}
	for _, c := range m.panelSession().Agents().All() {
		if c.Live() {
			return m.stopAgents(true)
		}
	}
	return nil
}

// stopAgents stops the running subagents. byCtrlC is the Ctrl+C form:
// a passive notice for the model, the transcript row and no toast.
func (m *Model) stopAgents(byCtrlC bool) tea.Cmd {
	if !m.gate(string(daemonlink.GateAgentCancel)) {
		return m.unavailable("stopping agents", string(daemonlink.GateAgentCancel))
	}
	if !m.o.Role.CanSubmit() {
		m.toasts.Show("stopping agents needs a controller role", m.now, 3*time.Second)
		return nil
	}
	var ids []string
	for _, c := range m.panelSession().Agents().All() {
		if c.Live() {
			ids = append(ids, c.ChildID)
		}
	}
	if len(ids) == 0 {
		m.toasts.Show("No agents are running", m.now, 3*time.Second)
		return nil
	}
	for _, id := range ids {
		m.s.Background().NoteUserStop(id)
	}
	link, ctx := m.o.Link, m.ctx
	own, scope := m.agentScope(true)
	all, parent := m.gate(string(GateAgentCancelAll)), m.panelSession().ID()
	return async(func() func(*Model) tea.Cmd {
		failed := 0
		var last error
		var res struct {
			Row bool `json:"row"`
		}
		if all {
			// Claude Code's chat:killAgents: one request stops them all
			// and the session's agent is told once ("N background
			// agents were stopped by the user: …").
			if err := asAttached(ctx, link, own, scope, daemonlink.RoleController, func() error {
				return callInto(link, ctx, "agent.cancel_all", map[string]any{"session_id": parent, "passive": byCtrlC}, &res)
			}); err != nil {
				failed, last = len(ids), err
			}
		}
		for _, id := range ids {
			if all {
				break
			}
			if err := asAttached(ctx, link, own, scope, daemonlink.RoleController, func() error {
				return callInto(link, ctx, "agent.cancel", map[string]any{"session_id": id}, nil)
			}); err != nil {
				failed++
				last = err
			}
		}
		return func(m *Model) tea.Cmd {
			if failed > 0 {
				m.toasts.Show("could not stop "+itoaApp(failed)+" agent(s): "+rpcErrText(last), m.now, 5*time.Second)
			} else if !byCtrlC {
				m.toasts.Show("Stopped "+itoaApp(len(ids))+" agent(s)", m.now, 3*time.Second)
			}
			if failed < len(ids) && !res.Row {
				// A daemon that does not store the row: this client's own.
				m.addNoticeLevel(AgentsStoppedText, transcript.LevelGlyphError)
				m.tr.Bottom()
			}
			return refreshTree(m)
		}
	})
}

// agentScope is where agent.cancel is authorised: our own attachment,
// except in a child's view, where the siblings are stopped as controller
// on their root (agents.md §3: controller on the child or an ancestor).
func (m *Model) agentScope(agent bool) (own, scope string) {
	own = m.s.ID()
	if cv := childView(m); agent && cv != nil {
		return own, cv.parentID
	}
	return own, own
}

func itoaApp(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// promoteShell moves the running foreground Bash call to the
// background (BG-06, KEY-06). Inside tmux the key must be pressed twice
// (Ctrl+B is tmux's prefix).
func (m *Model) promoteShell(key string) tea.Cmd {
	// A running "!" command of this client first (Claude Code: Ctrl+B
	// moves it to the background; shell.go).
	bang := m.runningBang()
	call, child := "", ""
	if bang == nil {
		call = m.runningShellCall()
	}
	if bang == nil && call == "" {
		child = m.foregroundChild()
	}
	if bang != nil && !m.gate(string(GateShellBackground)) {
		return m.unavailable("Backgrounding a ! command", string(GateShellBackground))
	}
	if bang == nil && call == "" && child == "" {
		m.toasts.Show("No shell command or agent is running in the foreground", m.now, 2*time.Second)
		return nil
	}
	if child != "" && !m.gate(string(daemonlink.GateAgentBackground)) {
		return m.unavailable("Backgrounding an agent", string(daemonlink.GateAgentBackground))
	}
	if bang == nil && child == "" && !m.gate(string(daemonlink.GateToolBackground)) {
		return m.unavailable("Backgrounding", string(daemonlink.GateToolBackground))
	}
	if !m.o.Role.CanSubmit() {
		m.toasts.Show("backgrounding needs a controller role", m.now, 3*time.Second)
		return nil
	}
	st := bgUI(m)
	if m.o.Term.InTmux && key == "ctrl+b" {
		if st.ctrlBAt.IsZero() || m.now.Sub(st.ctrlBAt) > doublePress {
			st.ctrlBAt = m.now
			m.toasts.Show("ctrl+b again to run in the background", m.now, doublePress)
			return nil
		}
	}
	st.ctrlBAt = time.Time{}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	if bang != nil {
		// No toast: Claude Code shows the command's report in its rows
		// (the pending session.shell call returns with it).
		key := bang.key
		return async(func() func(*Model) tea.Cmd {
			err := callInto(link, ctx, "session.shell_background", map[string]any{"session_id": sid, "idempotency_key": key}, nil)
			return func(m *Model) tea.Cmd {
				if err != nil {
					m.toasts.Show("could not move to the background: "+rpcErrText(err), m.now, 5*time.Second)
				}
				return nil
			}
		})
	}
	if child != "" {
		// A foreground subagent (AGENT-02): the parent's task call
		// returns and the parent is notified when the child finishes.
		return async(func() func(*Model) tea.Cmd {
			var r struct {
				Moved bool `json:"moved"`
			}
			err := callInto(link, ctx, "agent.background", map[string]any{"session_id": child}, &r)
			return func(m *Model) tea.Cmd {
				if err != nil {
					m.toasts.Show("could not move the agent to the background: "+rpcErrText(err), m.now, 5*time.Second)
					return nil
				}
				m.toasts.Show("Agent moved to the background · ↓ to manage", m.now, 3*time.Second)
				return nil
			}
		})
	}
	return async(func() func(*Model) tea.Cmd {
		var p state.Process
		err := callInto(link, ctx, "tool.background", map[string]any{"session_id": sid, "call_id": call}, &p)
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.toasts.Show("could not move to the background: "+rpcErrText(err), m.now, 5*time.Second)
				return nil
			}
			m.toasts.Show("Moved to the background · ↓ to manage", m.now, 3*time.Second)
			return nil
		}
	})
}

// foregroundChild returns the running foreground subagent the active turn
// waits on ("" when none).
func (m *Model) foregroundChild() string {
	t := m.s.ActiveTurn()
	if t == nil {
		return ""
	}
	for _, a := range m.s.Agents().All() {
		if a.Live() && !a.Background && a.TurnID == t.ID {
			return a.ChildID
		}
	}
	return ""
}

// runningShellCall returns the call id of the running Bash call
// of the active turn.
func (m *Model) runningShellCall() string {
	t := m.s.ActiveTurn()
	if t == nil {
		return ""
	}
	items := m.s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.TurnID != t.ID || it.Type != state.ItemToolCall {
			continue
		}
		cid, name, _ := it.ToolCall()
		if name != "Bash" || m.s.ToolResult(cid) != nil {
			continue
		}
		if ts := m.s.Tool(cid); ts != nil && ts.Running {
			return cid
		}
	}
	return ""
}

const agentStopConfirmID = "agent-stop-confirm"

// askDirtyWorktree asks before stopping an agent isolated in a worktree
// that holds work (AGENT-07: uncommitted files or commits of its own;
// sxh addition, Claude Code shows no branch and does not ask). asked is
// false when there is nothing to ask and the stop goes on.
func (m *Model) askDirtyWorktree(r dialogs.TaskStopIntent) (tea.Cmd, bool) {
	a := m.panelSession().Agents().Get(r.ID)
	if r.Confirmed || a == nil || a.WorktreeBranch == "" || !a.Live() || !m.gate(string(daemonlink.GateAgentWorktree)) {
		return nil, false
	}
	link, ctx := m.o.Link, m.ctx
	branch := a.WorktreeBranch
	return async(func() func(*Model) tea.Cmd {
		var wt struct {
			Files   int `json:"files"`
			Commits int `json:"commits"`
		}
		err := callInto(link, ctx, "agent.worktree", map[string]any{"session_id": r.ID}, &wt)
		return func(m *Model) tea.Cmd {
			r.Confirmed = true
			if err != nil || (wt.Files == 0 && wt.Commits == 0) {
				return m.stopTask(r)
			}
			var parts []string
			if wt.Files > 0 {
				parts = append(parts, countNoun(wt.Files, "uncommitted file"))
			}
			if wt.Commits > 0 {
				parts = append(parts, countNoun(wt.Commits, "commit"))
			}
			env := m.env()
			sel := dialogs.NewSelect([]dialogs.Option{
				{Label: "No, keep running", Value: "no"},
				{Label: "Yes, stop", Value: "yes"},
			})
			sel.HideIndexes = true
			closeIt := func() tea.Cmd { return dialogs.Close(agentStopConfirmID, "") }
			return m.Push(&kit.Menu{
				PaneID: agentStopConfirmID, Heading: "Stop this agent?",
				Subtitle: []string{
					"  " + env.Theme.Render(theme.Subtle, term.TruncateWith(term.Sanitize(r.Label, term.Inline), max(m.w-4, 10), env.Glyphs.Ellipsis)),
					"  " + env.Theme.Render(theme.Subtle, term.TruncateWith("Its worktree holds "+strings.Join(parts, " and ")+" on "+term.Sanitize(branch, term.Inline)+"; the worktree is kept.", max(m.w-4, 10), env.Glyphs.Ellipsis)),
					"",
				},
				Sel: sel, Hint: "enter to confirm · esc to cancel",
				Choose: func(o dialogs.Option) tea.Cmd {
					if o.Value != "yes" {
						return closeIt()
					}
					return tea.Batch(closeIt(), m.stopTask(r))
				},
				Cancel: closeIt,
			})
		}
	}), true
}

func countNoun(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}
