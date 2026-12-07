package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/dialogs/themepick"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /config (alias /settings): the tabbed settings dialog and direct
// `key=value` changes (CMD-30, CFG-01, CFG-02). The settings are the
// TUI's own (tui.json in the sxh config directory); session and agent
// behaviour is daemon state and is not edited here.

// tuiSettings is the client settings state kept on the Model.
type tuiSettings struct {
	// themeName is the theme chosen in this run ("" = the start-up one).
	themeName string
	// hideRight hides the built-in right side of the footer
	// (footerStatus off).
	hideRight bool
	// started is set once the start-up-only settings were applied.
	started bool
	// picker holds the theme to restore when /theme is cancelled.
	picker *theme.Theme
	sl     statuslineRun
}

// ConfigTabName is the settings tab of the /config dialog.
const ConfigTabName = "Config"

type configTab struct {
	name  string
	order int
	build func(m *Model) cfgdlg.TabView
}

var configTabs []configTab

// RegisterConfigTab adds a tab to the /config dialog (extension seam: the
// Status and Usage tabs). Tabs are shown in order; the Config tab has
// order 20. build runs each time the dialog opens. Call from init().
func RegisterConfigTab(name string, order int, build func(m *Model) cfgdlg.TabView) {
	configTabs = append(configTabs, configTab{name, order, build})
}

func init() {
	RegisterConfigTab(ConfigTabName, 20, func(m *Model) cfgdlg.TabView {
		f := m.loadSettings()
		s := cfgdlg.NewSettings(m.settingRows(), m.settingsSource())
		if f.Err != nil {
			s.Problem = f.Err.Error()
		}
		return s
	})
	commands.Register(&commands.Command{
		Name: "config", Aliases: []string{"settings"}, ArgHint: "[key=value …]",
		Description: "Open settings, or set sxh settings directly",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				m.openedBy(cfgdlg.ID, "config", "")
				return m.OpenConfig(ConfigTabName)
			}
			return m.setSettings(strings.Fields(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(cfgdlg.Changed); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			c := msg.(cfgdlg.Changed)
			note, err := m.applySetting(c.Key, c.Value)
			m.refreshSettings()
			if o := m.opener(cfgdlg.ID); o != nil && m.gate(string(GateLocalCommands)) {
				// Kept as one record when /config closes, as Claude Code
				// does ("Set Show tips to off"); the toast still says so
				// at once.
				switch {
				case err != nil:
					o.changes = append(o.changes, err.Error())
				default:
					o.changes = append(o.changes, "Set "+m.settingLabel(c.Key)+" to "+c.Value)
					if note != "" {
						o.changes = append(o.changes, note)
					}
				}
			}
			switch {
			case err != nil:
				m.toast(err.Error(), 6*time.Second)
			case note != "":
				m.toast(note, 4*time.Second)
			}
			return nil
		}
	})
	// Start-up settings the app reads from tui.json itself.
	RegisterAttachHook(func(m *Model) tea.Cmd {
		f := m.loadSettings()
		if !m.cfg.started {
			m.cfg.started = true
			if f.Bool("verbose", false) {
				m.verbose = true
			}
			m.cfg.hideRight = !f.Bool("footerStatus", true)
		}
		m.s.SetExt(statusline.ExtHideRight, m.cfg.hideRight)
		return nil
	})
}

// OpenConfig opens the /config dialog on the tab called tab.
func (m *Model) OpenConfig(tab string) tea.Cmd {
	var tabs []cfgdlg.Tab
	for _, t := range configTabs {
		if v := t.build(m); v != nil {
			tabs = append(tabs, cfgdlg.Tab{Name: t.name, Order: t.order, View: v})
		}
	}
	return m.Push(cfgdlg.New(tabs, tab))
}

// settingsPath is tui.json ("" without a config directory).
func (m *Model) settingsPath() string {
	if m.o.ConfigDir == "" {
		return ""
	}
	return filepath.Join(m.o.ConfigDir, cfgdlg.FileName)
}

// settingsSource is the path as shown to the user.
func (m *Model) settingsSource() string {
	if p := m.settingsPath(); p != "" {
		return term.HomeRel(p, m.o.Term.Home)
	}
	return "this session only (no config directory)"
}

// loadSettings reads tui.json (an empty File without a config directory).
func (m *Model) loadSettings() cfgdlg.File {
	if p := m.settingsPath(); p != "" {
		return cfgdlg.Load(p)
	}
	return cfgdlg.File{}
}

// themesDir holds the custom theme files.
func (m *Model) themesDir() string {
	if m.o.ConfigDir == "" {
		return ""
	}
	return filepath.Join(m.o.ConfigDir, "themes")
}

// customThemes lists the custom theme files (names without .json).
func (m *Model) customThemes() []string {
	dir := m.themesDir()
	if dir == "" {
		return nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		name = strings.TrimSuffix(name, ".json")
		if _, builtin := theme.Builtin(name); !builtin {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// themeName is the theme in use, by its tui.json name.
func (m *Model) themeName() string {
	if m.cfg.themeName != "" {
		return m.cfg.themeName
	}
	if n := m.loadSettings().String("theme"); n != "" {
		if t, _ := m.resolveTheme(n); t != nil && t.Name == m.th.Name {
			return n
		}
	}
	return m.th.Name
}

// resolveTheme maps a tui.json theme name to a theme. Auto follows the
// terminal: the 16-colour theme on 16-colour terminals, else dark (the
// terminal's background is not probed). The theme is always usable; the
// error is a diagnostic of a custom theme file.
func (m *Model) resolveTheme(name string) (*theme.Theme, error) {
	if p, ok := m.findPluginTheme(name); ok {
		return m.loadPluginTheme(p) // EXT-13 (plugin_themes.go)
	}
	if strings.EqualFold(strings.TrimSpace(name), "auto") && m.o.Term.Profile == colorprofile.ANSI {
		name = "ansi16"
	}
	return theme.Resolve(name, m.themesDir(), m.o.Term.NoColor)
}

// themeProblem words a theme file diagnostic without the directory.
func (m *Model) themeProblem(err error) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), m.themesDir()+string(filepath.Separator), "")
}

// showTheme switches the screen to t.
func (m *Model) showTheme(t *theme.Theme) {
	m.th = t
	m.comp.SetTheme(t)
}

func themeValues(custom []string) []string {
	var out []string
	for _, b := range themepick.Builtins {
		out = append(out, b[0])
	}
	return append(out, custom...)
}

// settingRows builds the Settings tab rows from the live state.
func (m *Model) settingRows() []cfgdlg.Setting {
	clock, verbs := "12h", "whimsical"
	if m.o.Clock24 {
		clock = "24h"
	}
	if m.o.PlainVerbs {
		verbs = "plain"
	}
	return []cfgdlg.Setting{
		{Key: "theme", Label: "Theme", Kind: cfgdlg.Enum, Values: themeValues(m.themeChoices()), Value: m.themeName(),
			Help: "/theme shows a preview"},
		{Key: "motion", Label: "Motion", Kind: cfgdlg.Enum, Values: []string{"full", "reduced", "off"}, Value: m.o.Motion.String(),
			Help: "spinner and shimmer animation"},
		{Key: "verbose", Label: "Verbose output", Kind: cfgdlg.Bool, Value: cfgdlg.OnOff(m.verbose),
			Help: "detailed transcript (ctrl+o)"},
		{Key: "clock", Label: "Time format", Kind: cfgdlg.Enum, Values: []string{"12h", "24h"}, Value: clock,
			Help: "timestamps in the transcript"},
		{Key: "spinnerVerbs", Label: "Spinner verbs", Kind: cfgdlg.Enum, Values: []string{"whimsical", "plain"}, Value: verbs,
			Help: "the word next to the spinner"},
		{Key: "showTurnDuration", Label: "Show turn duration", Kind: cfgdlg.Bool, Value: cfgdlg.OnOff(!display(m).hideTurnDuration),
			Help: "the line after each turn: how long it took and when it ended"},
		{Key: "mouse", Label: "Mouse", Kind: cfgdlg.Bool, Value: cfgdlg.OnOff(m.o.Term.Mouse),
			Help: "wheel scrolling; off leaves selection to the terminal"},
		{Key: "title", Label: "Terminal title", Kind: cfgdlg.Bool, Value: cfgdlg.OnOff(m.o.Title),
			Help: "set the window title to the session name"},
		{Key: "footerStatus", Label: "Footer status", Kind: cfgdlg.Bool, Value: cfgdlg.OnOff(!m.cfg.hideRight),
			Help: "model and context on the right of the footer"},
		{Key: "copyFullResponse", Label: "Skip the /copy picker", Kind: cfgdlg.Bool, Value: cfgdlg.OnOff(m.loadSettings().Bool("copyFullResponse", false)),
			Help: "/copy copies the whole reply, code blocks included"},
		{Key: SettingQuestionTimeout, Label: "Question auto-continue timeout", Kind: cfgdlg.Enum, Values: dialogs.AFKTimeoutValues, Value: m.questionTimeoutSetting(),
			Help: "idle time before a question continues with the answers selected so far"},
	}
}

// refreshSettings pushes the live values back into an open dialog.
func (m *Model) refreshSettings() {
	d, ok := m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog)
	if !ok {
		return
	}
	if s, ok := d.Tab(ConfigTabName).(*cfgdlg.Settings); ok {
		s.SetRows(m.settingRows())
		s.Problem = ""
		if f := m.loadSettings(); f.Err != nil {
			s.Problem = f.Err.Error()
		}
	}
}

// parseOnOff reads a boolean setting value.
func parseOnOff(v string) (bool, bool) {
	switch strings.ToLower(v) {
	case "on", "true", "yes", "1":
		return true, true
	case "off", "false", "no", "0":
		return false, true
	}
	return false, false
}

// applySetting validates value, applies it to the running TUI and saves
// it to tui.json. note is a remark for the user ("" = nothing to add);
// err means the value was rejected, or applied but not saved.
func (m *Model) applySetting(key, value string) (note string, err error) {
	var stored any = value
	enum := func(vals ...string) error {
		for _, v := range vals {
			if v == value {
				return nil
			}
		}
		return fmt.Errorf("%s: %q is not one of %s", key, value, strings.Join(vals, ", "))
	}
	boolean := func() (bool, error) {
		b, ok := parseOnOff(value)
		if !ok {
			return false, fmt.Errorf("%s: %q is not on or off", key, value)
		}
		stored = b
		return b, nil
	}
	switch key {
	case "theme":
		if err := enum(themeValues(m.themeChoices())...); err != nil {
			return "", err
		}
		t, terr := m.resolveTheme(value)
		m.showTheme(t)
		m.cfg.themeName = value
		if terr != nil {
			note = m.themeProblem(terr)
		}
	case "motion":
		if err := enum("full", "reduced", "off"); err != nil {
			return "", err
		}
		m.o.Motion, _ = anim.ParseMotion(value)
	case "clock":
		if err := enum("12h", "24h"); err != nil {
			return "", err
		}
		m.o.Clock24 = value == "24h"
	case "spinnerVerbs":
		if err := enum("whimsical", "plain"); err != nil {
			return "", err
		}
		m.o.PlainVerbs = value == "plain"
	case "showTurnDuration":
		b, err := boolean()
		if err != nil {
			return "", err
		}
		display(m).hideTurnDuration = !b
	case "verbose":
		b, err := boolean()
		if err != nil {
			return "", err
		}
		m.verbose = b
	case "mouse":
		b, err := boolean()
		if err != nil {
			return "", err
		}
		m.o.Term.Mouse = b
	case "title":
		b, err := boolean()
		if err != nil {
			return "", err
		}
		m.o.Title = b
	case "footerStatus":
		b, err := boolean()
		if err != nil {
			return "", err
		}
		m.cfg.hideRight = !b
		m.s.SetExt(statusline.ExtHideRight, m.cfg.hideRight)
	case "copyFullResponse":
		if _, err := boolean(); err != nil {
			return "", err
		}
	case SettingQuestionTimeout:
		// Read when a question opens (question_afk.go).
		if err := enum(dialogs.AFKTimeoutValues...); err != nil {
			return "", err
		}
	default:
		var keys []string
		for _, r := range m.settingRows() {
			keys = append(keys, r.Key)
		}
		return "", fmt.Errorf("unknown setting %q (settings: %s)", key, strings.Join(keys, ", "))
	}
	if err := m.saveSetting(key, stored); err != nil {
		return "", fmt.Errorf("%s applied for this session, not saved: %v", key, err)
	}
	return note, nil
}

// saveSetting writes one key to tui.json (nil removes it).
func (m *Model) saveSetting(key string, value any) error {
	p := m.settingsPath()
	if p == "" {
		return fmt.Errorf("no config directory")
	}
	return cfgdlg.Set(p, key, value)
}

// setSettings handles `/config key=value …`.
func (m *Model) setSettings(pairs []string) tea.Cmd {
	var done []string
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" || v == "" {
			m.refreshSettings()
			const usage = "Usage: /config key=value … (for example /config motion=reduced)"
			return m.record("config", strings.Join(pairs, " "), usage, recSystem, toastFallback(usage, 6*time.Second))
		}
		note, err := m.applySetting(k, v)
		if err != nil {
			m.refreshSettings()
			// Claude Code: "x isn't a /config setting…" as a system record.
			return m.record("config", strings.Join(pairs, " "), err.Error(), recSystem, toastFallback(err.Error(), 6*time.Second))
		}
		done = append(done, k+" to "+v)
		if note != "" {
			done = append(done, note)
		}
	}
	m.refreshSettings()
	text := "Set " + strings.Join(done, " · ")
	return m.record("config", strings.Join(pairs, " "), text, recUser, toastFallback(text, 4*time.Second))
}

// settingLabel is the Settings tab's name of a key.
func (m *Model) settingLabel(key string) string {
	for _, s := range m.settingRows() {
		if s.Key == key && s.Label != "" {
			return s.Label
		}
	}
	return key
}

// /config's dialog closes with the settings it changed as one user record
// (Claude Code 2.1.336); unchanged, it keeps nothing ("Config dialog
// dismissed" is dropped in Claude Code's fullscreen presentation).
func init() {
	recordOnClose(cfgdlg.ID, func(_ *Model, o *dialogOpener, _ string) (string, recOpts, bool) {
		return strings.Join(o.changes, "\n"), recUser, len(o.changes) > 0
	})
}
