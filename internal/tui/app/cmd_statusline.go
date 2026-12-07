package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /statusline and the status line command (CMD-33, CFG-07, CFG-08).
// the statusLine setting's {type: "command", command, padding,
// refreshInterval} names a shell command. It runs off the Update loop
// with the session as JSON on stdin: when a session is attached, 300 ms
// after the last session change, and every refreshInterval seconds. The
// first line of its output replaces the right side of the footer.

// statuslineRun is the runner state kept on the Model.
type statuslineRun struct {
	cfg    statusline.CommandConfig
	cfgErr string // why the statusLine setting is not usable
	// raw is the statusLine value last read (a reload with the same
	// value changes nothing).
	raw    string
	loaded bool
	// gen numbers the scheduled runs: a tick older than gen is dropped
	// (debounce).
	gen     int
	running bool
	dirty   bool // the session changed during a run: run again
	last    *statusline.CommandState
	runs    int
}

// statuslineTick asks for a run unless a newer one was scheduled.
type statuslineTick struct{ gen int }

// statuslineDelay delivers msg after d (tests replace it).
var statuslineDelay = func(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// statuslineTimeout bounds one run (tests shorten it).
var statuslineTimeout = statusline.DefaultTimeout

func init() {
	commands.Register(&commands.Command{
		Name: "statusline", ArgHint: "[command|off]",
		Description: "Show or set the status line command",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			args = strings.TrimSpace(args)
			switch strings.ToLower(args) {
			case "":
				return m.Push(m.statuslinePane())
			case "off", "none", "remove":
				return m.setStatusline("", args)
			}
			return m.setStatusline(args, args)
		},
	})
	RegisterAttachHook(func(m *Model) tea.Cmd {
		m.cfg.sl.loaded = false // a new attach runs the command again
		return m.statuslineReload()
	})
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		// Streaming deltas alone do not re-run the command.
		if ch.Session || ch.Turns || ch.Usage || ch.Approvals || ch.NewItems > 0 {
			return m.statuslineKick()
		}
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(statuslineTick); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			if msg.(statuslineTick).gen != m.cfg.sl.gen {
				return nil // a later change rescheduled the run
			}
			return m.statuslineExec()
		}
	})
}

// statuslineReload reads the statusLine setting's and runs the command once.
func (m *Model) statuslineReload() tea.Cmd {
	sl := &m.cfg.sl
	raw := m.statuslineSetting()
	if sl.loaded && string(raw) == sl.raw {
		return nil
	}
	sl.loaded, sl.raw = true, string(raw)
	cfg, err := statusline.ParseCommandConfig(raw)
	if cfg != sl.cfg {
		sl.last = nil
	}
	sl.cfg, sl.cfgErr = cfg, ""
	sl.gen++ // drop ticks scheduled for the old setup
	switch {
	case err != nil:
		sl.cfgErr = err.Error()
		sl.last = &statusline.CommandState{Err: sl.cfgErr}
		m.s.SetExt(statusline.ExtCommand, sl.last)
		return nil
	case !cfg.Enabled():
		sl.last = nil
		m.s.SetExt(statusline.ExtCommand, nil)
		return nil
	}
	m.s.SetExt(statusline.ExtCommand, sl.last)
	return m.statuslineExec()
}

// statuslineSetting is the statusLine value that may run, under the hook
// policy as Claude Code applies it: disableAllHooks in the managed
// settings turns every status line off; disableAllHooks from another
// file, or allowManagedHooksOnly in the managed settings, leaves only a
// statusLine of the managed settings.
func (m *Model) statuslineSetting() json.RawMessage { return m.hookCommandSetting(prefs.StatusLine) }

// hookCommandSetting is a command setting (statusLine,
// subagentStatusLine, fileSuggestion) under that hook policy.
func (m *Model) hookCommandSetting(p prefs.Pref) json.RawMessage {
	if b, ok := m.prefs.In(prefs.DisableAllHooks, "managed"); ok && string(b) == "true" {
		return nil
	}
	managedOnly := m.prefs.Bool(prefs.DisableAllHooks, false)
	if b, ok := m.prefs.In(prefs.AllowManagedHooksOnly, "managed"); ok && string(b) == "true" {
		managedOnly = true
	}
	if managedOnly {
		raw, _ := m.prefs.In(p, "managed")
		return raw
	}
	raw, _ := m.prefs.Raw(p)
	return raw
}

// statuslineKick schedules a run after the debounce period.
func (m *Model) statuslineKick() tea.Cmd {
	sl := &m.cfg.sl
	if !sl.cfg.Enabled() {
		return nil
	}
	sl.gen++
	return statuslineDelay(statusline.Debounce, statuslineTick{gen: sl.gen})
}

// statuslineInput is the JSON document for the command: real values
// only (CFG-08).
func (m *Model) statuslineInput() statusline.Input {
	info := m.s.Info()
	in := statusline.Input{
		SessionID: info.ID, SessionName: info.Name, Cwd: info.WorkspacePath, Version: m.o.Version,
	}
	if info.WorkspacePath != "" || m.o.Workspace != "" {
		in.Workspace = &statusline.InputWorkspace{CurrentDir: info.WorkspacePath, ProjectDir: m.o.Workspace}
	}
	provider, model := state.EffectiveModel(m.s)
	if model != "" {
		im := &statusline.InputModel{ID: model, Provider: provider}
		if mi, ok := state.FindModel(state.ModelCatalog(m.s), provider, model); ok {
			im.DisplayName = mi.Display
		}
		in.Model = im
	}
	if e := state.Effort(m.s); e != "" {
		in.Effort = &statusline.InputEffort{Level: e}
	}
	if t := state.SessionTotals(m.s); t != nil {
		c := &statusline.InputCost{TotalAPIDurationMS: t.APIMS}
		if t.CostMicroUSD != nil {
			usd := float64(*t.CostMicroUSD) / 1e6
			c.TotalCostUSD = &usd
		}
		if c.TotalCostUSD != nil || c.TotalAPIDurationMS > 0 {
			in.Cost = c
		}
	}
	if u := m.s.Usage(); u.Known {
		cw := &statusline.InputContext{TotalInputTokens: u.Input, TotalOutputTokens: u.Output}
		if win := state.ContextWindow(m.s); win > 0 {
			cw.ContextWindowSize = win
			if u.LastInput > 0 {
				pct := u.LastInput * 100 / win
				cw.UsedPercentage = &pct
			}
		}
		in.ContextWindow = cw
	}
	in.Sxh = &statusline.InputSxh{
		SessionState: info.Status, PermissionMode: m.s.PermissionMode(),
		PendingApprovals: len(m.s.PendingApprovals()),
		Connection:       m.s.Conn().State.String(), DaemonVersion: m.o.Caps.Version,
	}
	return in
}

// statuslineExec runs the command off the Update loop. One run at a
// time: a change during a run schedules another one after it.
func (m *Model) statuslineExec() tea.Cmd {
	sl := &m.cfg.sl
	if !sl.cfg.Enabled() {
		return nil
	}
	if sl.running {
		sl.dirty = true
		return nil
	}
	sl.running = true
	sl.runs++
	cfg, ctx, timeout := sl.cfg, m.ctx, statuslineTimeout
	input, _ := json.Marshal(m.statuslineInput())
	return func() tea.Msg {
		text, err := statusline.RunCommand(ctx, cfg.Command, input, timeout)
		return later(func(m *Model) tea.Cmd {
			sl := &m.cfg.sl
			sl.running = false
			if sl.cfg != cfg {
				// The setup changed during the run: its result is stale.
				sl.dirty = false
				return nil
			}
			st := &statusline.CommandState{Text: text, Padding: cfg.Padding}
			if err != nil {
				st = &statusline.CommandState{Err: err.Error(), Padding: cfg.Padding}
			}
			sl.last = st
			m.s.SetExt(statusline.ExtCommand, st)
			if sl.dirty {
				sl.dirty = false
				return m.statuslineKick()
			}
			if cfg.RefreshInterval > 0 {
				return statuslineDelay(time.Duration(cfg.RefreshInterval)*time.Second, statuslineTick{gen: sl.gen})
			}
			return nil
		})
	}
}

// setStatusline writes the command into the user settings' statusLine
// ("" removes it) and starts using it. Claude Code's /statusline is a
// prompt command (an agent edits settings.json), so it has no outcome
// text of its own: sxh keeps "/statusline <args>" and its outcome as a
// local command record, failures as stderr
// (docs/cc-parity/local-command-records.md).
func (m *Model) setStatusline(command, args string) tea.Cmd {
	if m.o.Prefs == nil {
		const text = "No settings store: the status line command cannot be saved"
		return m.record("statusline", args, text, recStderr, toastFallback(text, 5*time.Second))
	}
	var value any
	if command != "" {
		cfg := m.cfg.sl.cfg // keep padding and refreshInterval
		cfg.Type, cfg.Command = "command", command
		value = cfg
	}
	return m.setPrefsThen(func(m *Model, err error) tea.Cmd {
		if err != nil {
			text := "statusLine not saved: " + prefError(err)
			return m.record("statusline", args, text, recStderr, toastFallback(text, 6*time.Second))
		}
		text := "Status line command saved to " + m.settingsSource()
		if command == "" {
			text = "Status line command removed from " + m.settingsSource()
		}
		return tea.Batch(m.record("statusline", args, text, recUser, toastFallback(text, 4*time.Second)), m.statuslineReload())
	}, prefs.Change{Pref: prefs.StatusLine, Value: value})
}

// statuslinePane is `/statusline` without arguments: the current setup,
// how to change it and the JSON the command receives.
func (m *Model) statuslinePane() dialogs.Dialog {
	sl := m.cfg.sl
	input, _ := json.MarshalIndent(m.statuslineInput(), "", "  ")
	source := m.settingsSource()
	return &kit.TextPane{
		PaneID: "statusline", Heading: "Status line",
		Render: func(env dialogs.Env, w int) []string {
			th := env.Theme
			rows := [][2]string{{"Command", "none (the footer shows the model and context)"}}
			switch {
			case sl.cfgErr != "":
				rows[0][1] = "invalid: " + sl.cfgErr
			case sl.cfg.Enabled():
				rows[0][1] = kit.Clean(sl.cfg.Command)
				if sl.cfg.RefreshInterval > 0 {
					rows = append(rows, [2]string{"Refresh", "every " + kit.Duration(int64(sl.cfg.RefreshInterval)*1000) + " and on session changes"})
				} else {
					rows = append(rows, [2]string{"Refresh", "on session changes (300 ms debounce)"})
				}
				switch {
				case sl.last == nil:
					rows = append(rows, [2]string{"Last run", "not finished yet"})
				case sl.last.Err != "":
					rows = append(rows, [2]string{"Last run", "failed: " + kit.Clean(sl.last.Err)})
				default:
					rows = append(rows, [2]string{"Last output", term.Sanitize(sl.last.Text, term.Inline)})
				}
			}
			rows = append(rows, [2]string{"Stored in", source + ` "statusLine"`})
			out := kit.Columns(env, rows, w, 2)
			out = append(out, "")
			out = append(out, kit.Para(env, "/statusline <command> runs a shell command for the right side of the footer; /statusline off removes it. "+
				"The command gets this JSON on stdin and its first output line is shown:", w, 2, theme.Subtle)...)
			out = append(out, "")
			for _, l := range strings.Split(string(input), "\n") {
				out = append(out, "  "+th.Render(theme.Subtle, term.Truncate(term.Sanitize(l, term.Inline), max(w-3, 1))))
			}
			return out
		},
	}
}
