package app

import (
	"github.com/sxh-io/sxh/internal/codemode"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// host adapts the Model to commands.Host.
type host struct{ m *Model }

var _ commands.Host = host{}

func (h host) Session() *state.Session { return h.m.s }
func (h host) Gate(name string) bool   { return h.m.gate(name) }
func (h host) Toast(text string)       { h.m.toasts.Show(text, h.m.now, 4*time.Second) }
func (h host) Push(d dialogs.Dialog) tea.Cmd {
	return h.m.Push(d)
}
func (h host) Submit(text string) tea.Cmd { return h.m.sendCommandPrompt(text) }
func (h host) Interrupt() tea.Cmd {
	if h.m.s.ActiveTurn() == nil {
		h.Toast("No turn is running")
		return nil
	}
	return h.m.interrupt()
}
func (h host) Exit() tea.Cmd              { return quit }
func (h host) Commands() []commands.Entry { return h.m.commandEntries() }

// commandEntries is the registry as this client shows it: availability
// from the daemon's gates, descriptions from Describe.
func (m *Model) commandEntries() []commands.Entry {
	all := commands.Entries(m.gate)
	out := all[:0]
	for _, e := range all {
		if m.commandEnabled(e.Command) {
			out = append(out, e)
		}
	}
	for i, e := range out {
		if e.Describe != nil || e.Hint != nil {
			c := *e.Command
			if e.Describe != nil {
				c.Description = e.Describe(host{m})
			}
			if e.Hint != nil {
				c.ArgHint = e.Hint(host{m})
			}
			out[i].Command = &c
		}
	}
	return out
}

// commandEnabled is the command's state predicate (Claude Code's
// isEnabled): a command it turns off is neither listed nor run.
func (m *Model) commandEnabled(c *commands.Command) bool {
	return c.Enabled == nil || c.Enabled(host{m})
}

func (h host) NewSession() tea.Cmd      { return h.m.newSession() }
func (h host) StatusLines() [][2]string { return h.m.statusLines() }

// statusLines is the /status report from what the TUI already knows, in
// Claude Code 2.1.337's Status order and wording (VNs, qNs).
// statusReport adds the facts /status fetches (roots, base URL, setting
// sources, MCP servers).
func (m *Model) statusLines() [][2]string {
	return m.statusRows(&statusExtra{})
}

// statusRows are Claude Code's Status rows: Version, Session name,
// Session ID, Session kind, cwd (and sxh's additional directories), the
// base URL; after a gap Model, MCP servers, Setting sources and Auto mode
// server.
func (m *Model) statusRows(x *statusExtra) [][2]string {
	info := m.s.Info()
	name := kit.Clean(info.Name)
	if name == "" || daemonlink.IsDefaultSessionName(info.Name, info.WorkspacePath) {
		// Claude Code 2.1.341 (live) until the session is named; sxh's
		// "<folder>-MMDD-HHMM" is a placeholder nobody chose.
		name = "/rename to add a name"
	}
	rows := [][2]string{
		{"Version", m.o.Version},
		{"Session name", name},
		{"Session ID", info.ID},
		{"Session kind", "interactive"},
		{"cwd", info.WorkspacePath},
	}
	if len(x.roots) > 0 {
		rows = append(rows, [2]string{"Additional directories", strings.Join(x.roots, ", ")})
	}
	rows = append(rows, x.keys...)
	if x.baseURL != "" {
		rows = append(rows, [2]string{x.baseLabel, kit.Clean(x.baseURL)})
	}
	if p := statusProxy(); p != "" {
		// Claude Code 2.1.341 (live): "Proxy:  http://127.0.0.1:9" after
		// the base URL when a proxy variable is set.
		rows = append(rows, [2]string{"Proxy", kit.Clean(p)})
	}
	rows = append(rows, [2]string{"", ""})
	if name := m.currentModelLabel(); name != "" {
		rows = append(rows, [2]string{"Model", kit.Clean(name)})
	}
	rows = append(rows, statusExtraRows(x)...)
	if len(x.sources) > 0 {
		rows = append(rows, [2]string{"Setting sources", strings.Join(x.sources, ", ")})
	}
	auto := "Disabled"
	if m.gate(string(daemonlink.GateAutoMode)) {
		auto = "Enabled"
	}
	rows = append(rows, [2]string{"Auto mode server", auto})
	if st := info.Config["code_mode"]; st != "" || info.Config["code_mode_reason"] != "" {
		// Claude Code 2.1.346: "Code Mode:  off · <reason>" after Auto
		// mode server (CODEMODE-03).
		rows = append(rows, [2]string{"Code Mode", codemode.StatusValue(st, info.Config["code_mode_reason"])})
	}
	return rows
}

// permissionModeName is Claude Code's display name of a permission mode.
func permissionModeName(mode string) string {
	switch mode {
	case "default", "manual":
		return "Default"
	case "acceptEdits":
		return "Accept edits"
	case "plan":
		return "Plan mode"
	case "bypassPermissions":
		return "Bypass permissions"
	case "dontAsk":
		return "Don't ask"
	}
	return kit.Clean(mode)
}

// featureNames are the daemon features whose absence a person notices,
// in words (the Features row names the closed ones; Ctrl+O, verbose,
// lists every capability string).
var featureNames = []struct {
	gate daemonlink.Gate
	name string
}{
	{daemonlink.GateModelSwitch, "model switching"},
	{daemonlink.GatePermissionModes, "permission modes"},
	{daemonlink.GateProcesses, "background shells"},
	{daemonlink.GateShell, "shell commands"},
	{daemonlink.GateRewind, "checkpoints"},
	{daemonlink.GateCompaction, "compaction"},
	{daemonlink.GateContext, "context usage"},
	{daemonlink.GateUsage, "usage reports"},
	{daemonlink.GateFork, "session forks"},
	{daemonlink.GateExport, "export"},
	{daemonlink.GateSubAgents, "subagents"},
	{daemonlink.GateMCP, "MCP servers"},
	{daemonlink.GateHooks, "hooks"},
	{daemonlink.GateSkills, "skills"},
	{daemonlink.GatePlugins, "plugins"},
	{daemonlink.GateInstructions, "instruction files"},
	{daemonlink.GateMemory, "memory"},
	{daemonlink.GateSettings, "settings files"},
}

// unavailableFeatures is Claude Code's Features sentence: what this
// daemon cannot do, named in words; "" when everything is there.
func (m *Model) unavailableFeatures() string {
	var off []string
	for _, f := range featureNames {
		if !m.o.Caps.Gate(f.gate) {
			off = append(off, f.name)
		}
	}
	switch len(off) {
	case 0:
		return ""
	case 1:
		return off[0] + " isn't available on this daemon"
	}
	return strings.Join(off[:len(off)-1], ", ") + " and " + off[len(off)-1] + " aren't available on this daemon"
}

func nonEmpty(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// newSessionMsg carries a freshly created and attached session.
type newSessionMsg struct {
	snap state.Snapshot
	err  error
	// prompt is sent once the new session is attached (a plan
	// approved with "clear context").
	prompt string
	opts   newSessionOpts
}

// newSession creates a session in the same workspace, attaches with the
// same role and swaps the mirror (/clear). The old session keeps running
// in sxh-daemon and stays resumable.
func (m *Model) newSession() tea.Cmd { return m.newSessionWith("", "") }

// newSessionWith is newSession in permission mode mode ("" = the
// current one), sending prompt once attached ("" = none).
func (m *Model) newSessionWith(mode, prompt string) tea.Cmd {
	return m.newSessionReq(newSessionOpts{mode: mode, prompt: prompt})
}

// newSessionOpts says how newSessionReq starts the new session.
type newSessionOpts struct {
	mode, prompt string
	// name names the new session ("" = the default name).
	name string
	// clear is /clear (args: its arguments): the old session's loops
	// move to the new one and a failure is the command's record.
	clear     bool
	clearArgs string
}

// newSessionReq creates and attaches the new session.
func (m *Model) newSessionReq(o newSessionOpts) tea.Cmd {
	mode, prompt := o.mode, o.prompt
	carry := o.clear && m.gate(string(daemonlink.GateSchedules))
	link, ctx, role := m.o.Link, m.ctx, m.o.Role
	ws := m.s.Info().WorkspacePath
	old := m.s.ID()
	caps, environ := m.o.Caps, m.launchEnviron()
	// Claude Code's /clear keeps the permission mode (it is process
	// state): the new session starts in the mode the old one was in, so
	// --dangerously-skip-permissions or a shift+tab choice survives it.
	if mode == "" {
		mode = m.s.PermissionMode()
	}
	name := o.name
	if info := m.s.Info(); o.clear && name == "" && info.Metadata["name_source"] == "user" {
		// Claude Code's /clear keeps the session's title (a /rename, a
		// --name): the rule still shows it (2.1.341, live).
		name = info.Name
	}
	return func() tea.Msg {
		cctx := ctx
		if o.clear {
			cctx = daemonlink.ClearedFrom(ctx, old) // the mods move to the new session
			// /clear <name> titles the new session as /rename does.
			cctx = daemonlink.UserNamed(cctx, name != "")
		}
		info, err := link.CreateSession(cctx, name, ws, newIdemKey())
		if err != nil {
			return newSessionMsg{err: err, opts: o}
		}
		if environ != nil {
			// The launch environment (SHELL-1); a failure leaves the
			// daemon's environment, as for the launcher.
			_, _ = daemonlink.ApplyLaunchEnv(ctx, link, caps, info.ID, environ)
		}
		snap, err := daemonlink.AttachTail(daemonlink.LoadMods(ctx), link, info.ID, role, 0)
		if err != nil {
			return newSessionMsg{err: err, opts: o}
		}
		if mode != "" && mode != "default" && mode != snap.Session.Config["permission_mode"] && caps.Gate(daemonlink.GateSessionConfigure) {
			if si, err := link.Configure(ctx, info.ID, map[string]any{"permission_mode": mode}); err == nil && si.ID == info.ID {
				snap.Session.Config = si.Config
			}
		}
		if carry {
			carryLoops(ctx, link, old, info.ID, caps.Gate(daemonlink.GateScheduleMove))
		}
		_ = link.Detach(ctx, old)
		return newSessionMsg{snap: snap, prompt: prompt, opts: o}
	}
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(newSessionMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(newSessionMsg)
			if r.err != nil {
				if r.opts.clear {
					return m.record("clear", r.opts.clearArgs, "Not cleared · "+errText(r.err), recStderr,
						toastFallback("Not cleared · "+errText(r.err), 6*time.Second))
				}
				m.toasts.Show("new session failed: "+r.err.Error(), m.now, 6*time.Second)
				return nil
			}
			old := m.s.ID()
			cmd := m.swapSession(r.snap)
			if st := hubUI(m); r.opts.clear && st.held {
				// The agents view opened before this /clear: Claude Code
				// 2.1.341's background job keeps the old conversation's
				// row (live, cc-clear-hub k3).
				if st.clearedHeld == nil {
					st.clearedHeld = map[string]string{}
				}
				st.clearedHeld[m.s.ID()] = old
			}
			if r.opts.clear {
				// Claude Code records /clear in the new session: "❯ /clear"
				// heads it, and the model reads the command (2.1.341).
				// Its SessionStart hooks run first, at once (source
				// "clear"): their rows are above the "/clear" row
				// (Claude Code 2.1.351, captures/cc-2.1.351/
				// hooks-session-start).
				rec := m.record("clear", strings.TrimSpace(r.opts.clearArgs), "", recUser, nil)
				if start := m.sessionStartHooks(); start != nil {
					rec = tea.Sequence(start, rec)
				}
				cmd = tea.Batch(cmd, rec)
			} else {
				cmd = tea.Batch(cmd, m.sessionStartHooks())
			}
			if r.prompt != "" {
				cmd = tea.Batch(cmd, m.sendPrompt(r.prompt, false))
			}
			return cmd
		}
	})
}

// swapSession replaces the mirror with a new attached session and restarts
// the stream for it.
func (m *Model) swapSession(snap state.Snapshot) tea.Cmd {
	conn := m.s.Conn()
	m.s = state.New()
	ch := m.s.Load(snap)
	m.s.SetConn(conn)
	m.queue, m.pending = nil, nil
	for _, d := range m.dlg.All() {
		m.dlg.Remove(d.ID())
	}
	m.comp.SetSession(m.s.ID())
	m.tr = newTranscript()
	m.tr.SetAutoScroll(m.prefs.Bool(prefs.AutoScroll, true))
	m.autoRows = newAutoRows()
	m.tr.Sync(m.s, ch)
	// No notice: Claude Code's /clear shows nothing (its output is empty).
	if m.restream != nil {
		m.restream(m.s.ID(), m.s.Cursor())
	}
	return m.runAttachHooks()
}

// launchEnviron is the environment passed to sessions this TUI creates
// (nil: none; only an approver may set one).
func (m *Model) launchEnviron() []string {
	if m.o.LaunchEnviron == nil || m.o.Role != daemonlink.RoleApprover {
		return nil
	}
	return m.o.LaunchEnviron
}

// statusGetenv reads the proxy variables of the Status tab (tests stub it).
var statusGetenv = os.Getenv

// statusProxy is the proxy requests go through, from the variables
// Claude Code reads: HTTPS_PROXY, then HTTP_PROXY (either case).
func statusProxy() string {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if v := strings.TrimSpace(statusGetenv(k)); v != "" {
			return v
		}
	}
	return ""
}
