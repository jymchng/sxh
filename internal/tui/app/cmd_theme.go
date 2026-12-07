package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/themepick"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /theme: the theme picker with a live preview (CMD-31, CFG-03, CFG-04).
// Moving the highlight shows the whole screen in that theme, Enter saves
// it as "theme" in the user settings, Esc restores the theme in use before.
//
// Outcomes (Claude Code 2.1.336, docs/cc-parity/local-command-records.md):
// a theme set is recorded as "❯ /theme" "⎿  Theme set to <name>", and
// so is Esc (with the theme in use); a failure as a system record.

func init() {
	commands.Register(&commands.Command{
		Name: "theme", ArgHint: "[name]",
		Description: "Change the colour theme",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if name := strings.TrimSpace(args); name != "" {
				if theme.IsPluginName(name) {
					return m.fetchPluginThemes(func(m *Model) tea.Cmd { return m.chooseTheme(name, name) })
				}
				return m.chooseTheme(name, name)
			}
			// Plugin themes come from plugin.list (EXT-13).
			return m.fetchPluginThemes((*Model).openThemePicker)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case themepick.Preview, themepick.Chosen, themepick.Cancelled, themepick.NewCustom:
			return (*Model).themeIntent
		case themepick.ToggleSyntax:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.toggleSyntax() }
		}
		return nil
	})
}

func (m *Model) openThemePicker() tea.Cmd {
	var entries []themepick.Entry
	for _, b := range themepick.Builtins {
		t, _ := m.resolveTheme(b[0])
		entries = append(entries, themepick.Entry{Name: b[0], Label: b[1], Theme: t})
	}
	for _, name := range m.customThemes() {
		t, err := m.resolveTheme(name)
		e := themepick.Entry{Name: name, Label: name + " (custom)", Theme: t, Custom: true}
		if err != nil {
			e.Problem = strings.TrimPrefix(m.themeProblem(err), "theme "+name+".json: ")
		}
		entries = append(entries, e)
	}
	for _, pt := range pluginThemes(m).list {
		t, err := m.loadPluginTheme(pt)
		e := themepick.Entry{Name: pt.Name, Label: pt.Label, Theme: t}
		if err != nil {
			e.Problem = strings.TrimPrefix(err.Error(), "plugin theme "+pt.Name+": ")
		}
		entries = append(entries, e)
	}
	m.cfg.picker = m.th
	p := themepick.New(entries, m.themeName(), m.themesDir() != "")
	p.SetSyntax(!m.o.NoSyntax)
	return m.Push(p)
}

// toggleSyntax turns code highlighting on or off from the theme picker
// (Ctrl+T, REND-04) and saves syntaxHighlightingDisabled (user settings).
func (m *Model) toggleSyntax() tea.Cmd {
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
		if m.cfg.themeFromConfig {
			// Back to /config: nothing changed.
			m.cfg.themeFromConfig = false
			return nil
		}
		// Claude Code's picker answers Esc with "Theme set to <the theme
		// in use>", kept like a choice.
		name := m.themeName()
		return m.record("theme", "", "Theme set to "+name, recUser, toastFallback("Kept theme as "+themepick.Label(name), 4*time.Second))
	case themepick.NewCustom:
		m.restoreTheme()
		return m.newCustomTheme()
	}
	return nil
}

// chooseTheme applies and saves a theme by name; args are the /theme
// arguments ("" from the picker). Opened from the /config Theme row,
// the choice joins /config's record instead.
func (m *Model) chooseTheme(name, args string) tea.Cmd {
	if !m.themeAllowed(name) {
		text := "Unknown theme " + name + ": " + strings.Join(themeValues(m.themeChoices()), ", ")
		return m.record("theme", args, text, recSystem, toastFallback(text, 6*time.Second))
	}
	note, save := m.setTheme(name)
	if m.cfg.themeFromConfig {
		m.cfg.themeFromConfig = false
		m.noteConfigChange("theme", "Set Theme to "+themepick.Label(name))
		m.refreshSettings()
		if note != "" {
			m.toast(note, 6*time.Second)
		}
		return save
	}
	if note != "" {
		return tea.Batch(save, m.record("theme", args, "Theme set to "+name+"\n"+note, recUser, toastFallback(note, 6*time.Second)))
	}
	return tea.Batch(save, m.record("theme", args, "Theme set to "+name,
		recUser, toastFallback("Theme set to "+themepick.Label(name)+" · saved to "+m.settingsSource(), 4*time.Second)))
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

// newCustomTheme writes the template to themes/custom.json (custom-2.json
// … when taken) and tells the user where it is.
func (m *Model) newCustomTheme() tea.Cmd {
	dir := m.themesDir()
	if dir == "" {
		const text = "No config directory: custom themes cannot be saved"
		return m.record("theme", "", text, recSystem, toastFallback(text, 5*time.Second))
	}
	path, err := writeThemeTemplate(dir)
	if err != nil {
		text := "New custom theme failed: " + err.Error()
		return m.record("theme", "", text, recSystem, toastFallback(text, 6*time.Second))
	}
	name := strings.TrimSuffix(filepath.Base(path), ".json")
	lines := []string{"Created " + term.HomeRel(path, m.o.Term.Home),
		"Choose it with /theme " + name + ` after editing its "base" and "overrides" (token colours).`}
	return m.record("theme", "", strings.Join(lines, "\n"), recUser, func(m *Model) tea.Cmd {
		return m.Push(kit.NewNotice("theme-created", theme.Text, lines...))
	})
}

func writeThemeTemplate(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for i := 1; i < 100; i++ {
		name := "custom.json"
		if i > 1 {
			name = fmt.Sprintf("custom-%d.json", i)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.WriteString(themepick.Template)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		return path, werr
	}
	return "", errors.New("too many custom theme files")
}
