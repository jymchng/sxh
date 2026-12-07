package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/dialogs/doctor"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// /doctor: the daemon connection, versions, terminal capabilities and
// config validity, each problem with a proposed fix (CMD-43).

func init() {
	commands.Register(&commands.Command{
		Name:        "doctor",
		Description: "Check the daemon connection, the terminal and the configuration",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runDoctor()
		},
	})
}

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
	if m.o.ConfigDir == "" {
		f.TUIFile.Path, f.Keys.Path = cfgdlg.FileName, "keybindings.json"
		return f
	}
	f.ThemesDir = term.HomeRel(m.themesDir(), home)

	tf := m.loadSettings()
	f.TUIFile = doctor.FileFacts{Path: term.HomeRel(tf.Path, home), Exists: tf.Exists}
	if tf.Err != nil {
		f.TUIFile.Err = tf.Err.Error()
	}
	for _, p := range cfgdlg.Validate(tf) {
		f.TUIFile.Problems = append(f.TUIFile.Problems, fmt.Sprintf("key %q: %s", p.Key, p.Message))
	}
	if cfg, err := statusline.ParseCommandConfig(tf.Raw("statusLine")); err != nil {
		f.TUIFile.Problems = append(f.TUIFile.Problems, err.Error())
		f.StatusLineErr = err.Error()
	} else if cfg.Enabled() {
		f.StatusLine = cfg.Command
		if last := m.cfg.sl.last; last != nil && last.Err != "" {
			f.StatusLineErr = last.Err
		}
	}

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

	// The theme tui.json names, as the next start will resolve it.
	if name := tf.String("theme"); name != "" && m.cfg.themeName == "" {
		f.ThemeName = name
	}
	if _, err := m.resolveTheme(f.ThemeName); err != nil {
		f.ThemeErr = m.themeProblem(err)
	}
	return f
}

// runDoctor asks the daemon for its health, then shows the report.
func (m *Model) runDoctor() tea.Cmd {
	facts := m.doctorFacts()
	link, ctx := m.o.Link, m.ctx
	sid, settingsOK := m.sid(), m.gate(string(daemonlink.GateSettings))
	return func() tea.Msg {
		if settingsOK && sid != "" {
			facts.InvalidSettings, facts.FatalSettings = invalidSettings(ctx, link, sid)
		}
		hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		h, err := link.Health(hctx)
		if err != nil {
			facts.HealthErr = err.Error()
		} else {
			facts.HealthStatus, facts.UptimeMs = h.Status, h.UptimeMs
			if h.Version != "" {
				facts.DaemonVersion = h.Version
			}
		}
		return later(func(m *Model) tea.Cmd { return m.Push(doctor.New(doctor.Build(facts))) })
	}
}
