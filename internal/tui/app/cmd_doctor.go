package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs/doctor"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// /doctor as Claude Code 2.1.337 (CMD-43, CONF-135, CONF-136): a
// checkup turn. The model health-checks the setup from local data and
// proposes fixes before it changes anything; sxh hands it the local
// report it gathers first (the daemon connection and health, versions,
// the terminal, the settings files with Claude Code's "Invalid settings"
// lines, keybindings, theme, status line, files of older versions). As
// in Claude Code the line "/status checks your setup if the model can't
// be reached" goes first. When no turn can run (no connection, or this
// client may not submit), the report is shown as a pane instead.

func init() {
	commands.Register(&commands.Command{
		Name: "doctor", ArgHint: "[focus]",
		Description: "Health-check your setup and fix issues: the daemon, settings files, extensions, memory files, hooks, permissions",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runDoctor(args)
		},
	})
}

// doctorNotice is Claude Code's first line of a /doctor run.
const doctorNotice = "/status checks your setup if the model can't be reached"

// doctorPrompt asks for the checkup; the local report follows it.
const doctorPrompt = `Health-check the user's sxh setup and fix issues. Start with read-only checks from local data: the sxh-daemon connection and version, settings files that fail validation (they are skipped entirely), unused skills, MCP servers and plugins against their context cost, duplicated or bloated AGENTS.md / CLAUDE.md memory files, slow hooks, the default permission mode, and read-only commands that are often denied and could be pre-approved. Report the findings before proposing any change; do not read secret-bearing fields of configuration files and do not edit anything until the user agrees.

The local report sxh gathered:

`

// colourName names a colour profile.
func colourName(p colorprofile.Profile) string {
	switch p {
	case colorprofile.TrueColor:
		return "truecolor"
	case colorprofile.ANSI256:
		return "256 colours"
	case colorprofile.ANSI:
		return "16 colours"
	case colorprofile.ASCII, colorprofile.NoTTY:
		return "none"
	}
	return "unknown"
}

// doctorFacts gathers everything but the daemon's health.
func (m *Model) doctorFacts() doctor.Facts {
	home := m.o.Term.Home
	f := doctor.Facts{
		TUIVersion: m.o.Version, Socket: m.o.Socket,
		Connection: m.s.Conn().State.String(), Connected: m.s.Conn().State == state.ConnConnected,
		DaemonVersion: m.o.Caps.Version, Protocol: m.o.Caps.ProtocolVersion, Features: len(m.o.Caps.FeatureList()),
		RuntimeDir: m.o.Caps.Runtime.Dir, RuntimeSource: m.o.Caps.Runtime.Source,
		Term: doctor.TermFacts{
			Colors: colourName(m.o.Term.Profile), NoColor: m.o.Term.NoColor,
			ASCII: m.g != nil && m.g.ASCII, Mouse: m.o.Term.Mouse,
			InTmux: m.o.Term.InTmux, KittyKeys: m.o.Term.KittyKeys,
		},
		ConfigDir: m.o.ConfigDir,
		ThemeName: m.themeName(),
	}
	for _, r := range m.o.Caps.Runtime.Refused {
		f.RuntimeRefused = append(f.RuntimeRefused, r.Reason)
	}
	f.SettingsRead = m.prefs.Loaded
	for _, sc := range m.prefs.Scopes {
		if sc.Exists {
			f.SettingsFiles++
		}
	}
	f.InvalidSettings = invalidSettings(m.prefs.Diagnostics, home)
	f.Former = m.o.FormerFiles
	if raw, ok := m.prefs.Raw(prefs.StatusLine); ok {
		if cfg, err := statusline.ParseCommandConfig(raw); err != nil {
			f.StatusLineErr = err.Error()
		} else if cfg.Enabled() {
			f.StatusLine = cfg.Command
			if last := m.cfg.sl.last; last != nil && last.Err != "" {
				f.StatusLineErr = last.Err
			}
		}
	}
	if m.o.ConfigDir == "" {
		f.Keys.Path = "keybindings.json"
		return f
	}
	f.ThemesDir = term.HomeRel(m.themesDir(), home)

	kpath := filepath.Join(m.o.ConfigDir, "keybindings.json")
	_, diags := keymap.LoadFile(kpath)
	_, statErr := os.Stat(kpath)
	f.Keys = doctor.FileFacts{Path: term.HomeRel(kpath, home), Exists: statErr == nil}
	for _, d := range diags {
		if d.Kind == keymap.DiagFile {
			f.Keys.Err = d.String()
			continue
		}
		f.Keys.Problems = append(f.Keys.Problems, d.String())
	}

	// The theme setting, as the next start will resolve it.
	if name := m.savedTheme(); name != "" && m.cfg.themeName == "" {
		f.ThemeName = name
	}
	if _, err := m.resolveTheme(f.ThemeName); err != nil {
		f.ThemeErr = m.themeProblem(err)
	}
	return f
}

// invalidSettings words settings.get's diagnostics as Claude Code's
// "Invalid settings" lines: "<file> › <key>: <message>", or "<file>:
// <message>" for a file that does not parse.
func invalidSettings(diags []prefs.Diagnostic, home string) []string {
	var out []string
	for _, d := range diags {
		if d.Severity == "info" {
			continue
		}
		file := term.HomeRel(d.File, home)
		if file == "" {
			file = d.Scope + " settings"
		}
		msg := term.Sanitize(d.Message, term.Inline)
		if d.Key != "" {
			out = append(out, file+" › "+d.Key+": "+msg)
		} else {
			out = append(out, file+": "+msg)
		}
	}
	return out
}

// runDoctor reads the settings and the daemon's health again, then
// starts the checkup turn with the report (or shows the report).
func (m *Model) runDoctor(args string) tea.Cmd {
	link, ctx, store, sid := m.o.Link, m.ctx, m.o.Prefs, m.sid()
	return func() tea.Msg {
		var pv *prefs.Values
		if store != nil {
			store.SetSession(sid)
			if v, err := store.Load(ctx); err == nil || v.Loaded {
				pv = v
			}
		}
		hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		h, herr := link.Health(hctx)
		return later(func(m *Model) tea.Cmd {
			if pv != nil {
				m.prefs = pv.Carry(m.prefs, prefSt(m).pending)
			}
			facts := m.doctorFacts()
			if herr != nil {
				facts.HealthErr = herr.Error()
			} else {
				facts.HealthStatus, facts.UptimeMs = h.Status, h.UptimeMs
				if h.Version != "" {
					facts.DaemonVersion = h.Version
				}
			}
			report := doctor.Build(facts)
			if herr != nil || !facts.Connected || !m.o.Role.CanSubmit() || m.sid() == "" {
				return m.Push(doctor.New(report))
			}
			prompt := doctorPrompt + doctor.Text(report)
			if focus := strings.TrimSpace(args); focus != "" {
				prompt += "\nThe user asks to focus on: " + focus + "\n"
			}
			return tea.Batch(m.record("doctor", args, doctorNotice, recSystem, toastFallback(doctorNotice, 4*time.Second)),
				m.sendCommandTurn("doctor", args, prompt, ""))
		})
	}
}
