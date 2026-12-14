package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs/themepick"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /theme as Claude Code 2.1.337: the theme picker with a live preview
// (CMD-31, CFG-03, CFG-04); arguments are ignored. Moving the highlight
// shows the whole screen in that theme, Enter saves it as "theme" in the
// user settings, Esc restores the theme in use before.
//
// Records (docs/cc-parity/local-command-records.md): "Theme set to
// <value>", `Using custom theme "<name>"`, or (system) "Couldn't save
// Theme: <reason>". Esc gives Claude Code's "Theme picker dismissed",
// which its fullscreen presentation drops: nothing is kept. "New custom
// theme…" and ctrl+e open Claude Code's in-app editor (themepick.Editor),
// which ends with `Using custom theme "<name>"` or `Saved custom theme
// "<name>", not in use: <reason>`.

func init() {
	commands.Register(&commands.Command{
		Name:        "theme",
		Description: "Change the theme",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			// Plugin themes come from plugin.list (EXT-13).
			return m.fetchPluginThemes((*Model).openThemePicker)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case themepick.Preview, themepick.Chosen, themepick.Cancelled, themepick.NewCustom,
			themepick.EditCustom, themepick.Save, themepick.Done, themepick.Back:
			return (*Model).themeIntent
		case themepick.ToggleSyntax:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.toggleSyntax() }
		}
		return nil
	})
}

// customThemeFile is a custom theme file as the editor reads and writes
// it: Claude Code's {name, base, overrides}.
type customThemeFile struct {
	Name      string                     `json:"name,omitempty"`
	Base      string                     `json:"base"`
	Overrides map[string]json.RawMessage `json:"overrides,omitempty"`
}

func readCustomTheme(path string) (customThemeFile, error) {
	var f customThemeFile
	raw, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	err = json.Unmarshal(raw, &f)
	return f, err
}

// customThemeName is a custom theme's name: the file's "name", else its
// file name.
func (m *Model) customThemeName(slug string) string {
	if f, err := readCustomTheme(filepath.Join(m.themesDir(), slug+".json")); err == nil && f.Name != "" {
		return f.Name
	}
	return slug
}

func (m *Model) openThemePicker() tea.Cmd {
	var entries []themepick.Entry
	for _, b := range themepick.Builtins {
		t, _ := m.resolveTheme(b[0])
		entries = append(entries, themepick.Entry{Name: b[0], Label: b[1], Theme: t})
	}
	for _, name := range m.customThemes() {
		t, err := m.resolveTheme(name)
		e := themepick.Entry{Name: name, Label: m.customThemeName(name) + " (custom)", Theme: t, Custom: true}
		if err != nil {
			e.Problem = strings.TrimPrefix(m.themeProblem(err), "theme "+name+".json: ")
		}
		entries = append(entries, e)
	}
	for _, pt := range pluginThemes(m).list {
		t, err := m.loadPluginTheme(pt)
		e := themepick.Entry{Name: pt.Name, Label: pt.Label, Theme: t, Custom: m.themesDir() != ""}
		if err != nil {
			e.Problem = strings.TrimPrefix(err.Error(), "plugin theme "+pt.Name+": ")
		}
		entries = append(entries, e)
	}
	m.cfg.picker = m.th
	p := themepick.New(entries, m.themeName(), m.themesDir() != "")
	p.SetSyntax(!m.o.NoSyntax)
	p.SetSyntaxEnv(m.o.SyntaxEnv)
	p.SetSyntaxTheme(themepick.SyntaxThemeName(m.th))
	if m.safeMode() {
		p.SetSafeMode(m.safeModeExit())
	}
	return m.Push(p)
}

// toggleSyntax turns code highlighting on or off from the theme picker
// (Ctrl+T, REND-04) and saves syntaxHighlightingDisabled (user settings).
// When the environment turned highlighting off
// (CLAUDE_CODE_SYNTAX_HIGHLIGHT=0) the key does nothing and nothing is
// saved, as in Claude Code 2.1.341.
func (m *Model) toggleSyntax() tea.Cmd {
	if m.o.SyntaxEnv != "" && m.o.NoSyntax {
		return nil
	}
	m.o.NoSyntax = !m.o.NoSyntax
	if p, ok := m.dlg.Top().(*themepick.Picker); ok {
		p.SetSyntax(!m.o.NoSyntax)
	}
	return m.setPref(prefs.SyntaxOff, m.o.NoSyntax)
}

// restoreTheme undoes the picker's preview.
func (m *Model) restoreTheme() {
	if m.cfg.picker != nil {
		m.showTheme(m.cfg.picker)
		m.cfg.picker = nil
	}
}

func (m *Model) themeIntent(msg tea.Msg) tea.Cmd {
	switch c := msg.(type) {
	case themepick.Preview:
		p, ok := m.dlg.Get(themepick.ID).(*themepick.Picker)
		if !ok {
			return nil // the picker closed first
		}
		if e, ok := p.Highlighted(); ok && e.Theme != nil {
			m.showTheme(e.Theme)
		} else if m.cfg.picker != nil {
			m.showTheme(m.cfg.picker)
		}
	case themepick.Chosen:
		m.cfg.picker = nil
		return m.chooseTheme(c.Name, "")
	case themepick.Cancelled:
		m.restoreTheme()
		// Back to /config, or Claude Code's "Theme picker dismissed",
		// dropped in its fullscreen presentation: nothing is kept; while
		// a turn runs it shows on the notifications row (2.1.341).
		if !m.cfg.themeFromConfig {
			m.midTurnDismissed(themepick.ID, "Theme picker dismissed")
		}
		m.cfg.themeFromConfig = false
		return nil
	case themepick.NewCustom:
		m.restoreTheme()
		return m.openThemeEditor(nil, "")
	case themepick.EditCustom:
		m.restoreTheme()
		if p, ok := m.findPluginTheme(c.Name); ok {
			f, _ := readCustomTheme(p.Path)
			ct := m.toCustomTheme("", f)
			ct.Name = strings.TrimSuffix(p.Label, " plugin)")
			if i := strings.Index(ct.Name, " ("); i > 0 {
				ct.Name = ct.Name[:i]
			}
			return m.openThemeEditor(&ct, p.Label)
		}
		f, err := readCustomTheme(filepath.Join(m.themesDir(), c.Name+".json"))
		if err != nil {
			text := "Couldn't save Theme: " + err.Error()
			return m.record("theme", "", text, recSystem, toastFallback(text, 6*time.Second))
		}
		ct := m.toCustomTheme(c.Name, f)
		return m.openThemeEditor(&ct, "")
	case themepick.Save:
		if err := m.writeCustomTheme(c.Theme); err == nil {
			if t, _ := m.resolveTheme(c.Theme.Slug); t != nil {
				m.showTheme(t)
			}
		}
	case themepick.Back:
		m.restoreTheme()
		return m.fetchPluginThemes((*Model).openThemePicker)
	case themepick.Done:
		return m.finishCustomTheme(c.Theme)
	}
	return nil
}

// toCustomTheme turns a theme file into the editor's theme (colour
// string overrides only; the others are kept in the file).
func (m *Model) toCustomTheme(slug string, f customThemeFile) themepick.CustomTheme {
	ct := themepick.CustomTheme{Slug: slug, Name: f.Name, Base: f.Base, Overrides: map[string]string{}}
	if ct.Name == "" {
		ct.Name = slug
	}
	for k, raw := range f.Overrides {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			ct.Overrides[k] = s
		}
	}
	return ct
}

// openThemeEditor opens Claude Code's custom theme editor; initial is the
// theme to edit (nil: a new one), fork the plugin theme it starts from.
func (m *Model) openThemeEditor(initial *themepick.CustomTheme, fork string) tea.Cmd {
	dir := m.themesDir()
	if dir == "" {
		return nil
	}
	m.cfg.picker = m.th
	base := m.th.Name
	if _, ok := theme.Builtin(base); !ok || base == "ansi16" {
		base = "dark"
		if !m.th.Dark {
			base = "light"
		}
	}
	taken := func(slug string) bool {
		_, err := os.Stat(filepath.Join(dir, slug+".json"))
		return err == nil
	}
	return m.Push(themepick.NewEditor(initial, fork, base, term.HomeRel(dir, m.o.Term.Home), taken))
}

// writeCustomTheme writes the editor's theme to <themes>/<slug>.json,
// keeping the file's style overrides the editor does not show.
func (m *Model) writeCustomTheme(t themepick.CustomTheme) error {
	dir := m.themesDir()
	if dir == "" || t.Slug == "" {
		return errors.New("no config directory")
	}
	path := filepath.Join(dir, t.Slug+".json")
	f := customThemeFile{Name: t.Name, Base: t.Base, Overrides: map[string]json.RawMessage{}}
	if old, err := readCustomTheme(path); err == nil {
		for k, raw := range old.Overrides {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				f.Overrides[k] = raw // a style object
			}
		}
	}
	for k, v := range t.Overrides {
		raw, _ := json.Marshal(v)
		f.Overrides[k] = raw
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

// finishCustomTheme ends the editor as Claude Code does: the theme is
// saved and used (`Using custom theme "<name>"`), or, when it cannot be,
// `Saved custom theme "<name>", not in use: <reason>` (system).
func (m *Model) finishCustomTheme(t themepick.CustomTheme) tea.Cmd {
	m.restoreTheme()
	notInUse := `Saved custom theme "` + t.Name + `", not in use`
	if err := m.writeCustomTheme(t); err != nil {
		text := notInUse + ": " + err.Error()
		return m.record("theme", "", text, recSystem, toastFallback(text, 6*time.Second))
	}
	if m.o.Prefs == nil {
		text := notInUse + ": no settings store"
		return m.record("theme", "", text, recSystem, toastFallback(text, 6*time.Second))
	}
	t2, _ := m.resolveTheme(t.Slug)
	m.showTheme(t2)
	m.cfg.themeName = t.Slug
	return m.setPrefsThen(func(m *Model, err error) tea.Cmd {
		if err != nil {
			text := notInUse + ": " + prefError(err)
			return m.record("theme", "", text, recSystem, toastFallback(text, 6*time.Second))
		}
		text := `Using custom theme "` + t.Name + `"`
		return m.record("theme", "", text, recUser, toastFallback(text, 4*time.Second))
	}, prefs.Change{Pref: prefs.Theme, Value: t.Slug})
}

// chooseTheme applies and saves a theme by name; args are the /theme
// arguments ("" from the picker). Opened from the /config Theme row,
// the choice joins /config's record instead.
func (m *Model) chooseTheme(name, args string) tea.Cmd {
	if !m.themeAllowed(name) {
		text := "Unknown theme " + name + ": " + strings.Join(themeValues(m.themeChoices()), ", ")
		return m.record("theme", args, text, recSystem, toastFallback(text, 6*time.Second))
	}
	t, err := m.resolveTheme(name)
	m.showTheme(t)
	m.cfg.themeName = name
	note := ""
	if err != nil {
		note = m.themeProblem(err)
	}
	if m.cfg.themeFromConfig {
		m.cfg.themeFromConfig = false
		m.noteConfigChange("theme", "Set Theme to **"+themepick.Label(name)+"**")
		m.refreshSettings()
		if note != "" {
			m.toast(note, 6*time.Second)
		}
		return m.setPref(prefs.Theme, name)
	}
	// Claude Code: "Theme set to <value>", or `Using custom theme
	// "<name>"` for a custom theme; a failed save is "Couldn't save
	// Theme: <reason>" (system).
	text := "Theme set to " + name
	toast := "Theme set to " + themepick.Label(name) + " · saved to " + m.settingsSource()
	if m.isCustomTheme(name) {
		text = `Using custom theme "` + m.customThemeName(name) + `"`
		toast = text
	}
	if note != "" {
		text += "\n" + note
		toast = note
	}
	if m.o.Prefs == nil {
		fail := "Couldn't save Theme: no settings store"
		return m.record("theme", args, fail, recSystem, toastFallback(themepick.Label(name)+" applied for this session, not saved: no settings store", 6*time.Second))
	}
	return m.setPrefsThen(func(m *Model, err error) tea.Cmd {
		if err != nil {
			fail := "Couldn't save Theme: " + prefError(err)
			return m.record("theme", args, fail, recSystem, toastFallback(fail, 6*time.Second))
		}
		return m.record("theme", args, text, recUser, toastFallback(toast, 4*time.Second))
	}, prefs.Change{Pref: prefs.Theme, Value: name})
}

// isCustomTheme reports a custom theme file's name.
func (m *Model) isCustomTheme(name string) bool {
	for _, c := range m.customThemes() {
		if c == name {
			return true
		}
	}
	return false
}

// themeValues are the theme names /theme takes: the built-in ones, then
// the custom and plugin ones.
func themeValues(custom []string) []string {
	var out []string
	for _, b := range themepick.Builtins {
		out = append(out, b[0])
	}
	return append(out, custom...)
}

// themeAllowed says whether /theme knows the name (built-in names in
// both spellings: ansi16 is dark-ansi).
func (m *Model) themeAllowed(name string) bool {
	if _, ok := theme.Builtin(name); ok {
		return true
	}
	for _, v := range themeValues(m.themeChoices()) {
		if v == name {
			return true
		}
	}
	return false
}
