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
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /theme: the theme picker with a live preview (CMD-31, CFG-03, CFG-04).
// Moving the highlight shows the whole screen in that theme, Enter saves
// it to tui.json, Esc restores the theme in use before.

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
					return m.fetchPluginThemes(func(m *Model) tea.Cmd { return m.chooseTheme(name) })
				}
				return m.chooseTheme(name)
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
	p.SetSyntaxEnv(m.o.SyntaxEnv)
	return m.Push(p)
}

// toggleSyntax turns code highlighting on or off from the theme picker
// (Ctrl+T, REND-04) and saves tui.json syntaxHighlighting.
func (m *Model) toggleSyntax() tea.Cmd {
	if m.o.SyntaxEnv != "" && m.o.NoSyntax {
		return nil // Claude Code: the environment decides; Ctrl+T does nothing
	}
	m.o.NoSyntax = !m.o.NoSyntax
	if p, ok := m.dlg.Top().(*themepick.Picker); ok {
		p.SetSyntax(!m.o.NoSyntax)
	}
	if err := m.saveSetting("syntaxHighlighting", !m.o.NoSyntax); err != nil {
		m.toast("Syntax highlighting changed for this session, not saved: "+err.Error(), 6*time.Second)
	}
	return nil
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
		return m.chooseTheme(c.Name)
	case themepick.Cancelled:
		m.restoreTheme()
		m.toast("Kept theme as "+themepick.Label(m.themeName()), 4*time.Second)
	case themepick.NewCustom:
		m.restoreTheme()
		return m.newCustomTheme()
	}
	return nil
}

// chooseTheme applies and saves a theme by name.
func (m *Model) chooseTheme(name string) tea.Cmd {
	note, err := m.applySetting("theme", name)
	m.refreshSettings()
	switch {
	case err != nil:
		m.toast(err.Error(), 6*time.Second)
	case note != "":
		m.toast(note, 6*time.Second)
	default:
		m.toast("Theme set to "+themepick.Label(name)+" · saved to "+m.settingsSource(), 4*time.Second)
	}
	return nil
}

// newCustomTheme writes the template to themes/custom.json (custom-2.json
// … when taken) and tells the user where it is.
func (m *Model) newCustomTheme() tea.Cmd {
	dir := m.themesDir()
	if dir == "" {
		m.toast("No config directory: custom themes cannot be saved", 5*time.Second)
		return nil
	}
	path, err := writeThemeTemplate(dir)
	if err != nil {
		m.toast("New custom theme failed: "+err.Error(), 6*time.Second)
		return nil
	}
	name := strings.TrimSuffix(filepath.Base(path), ".json")
	return m.Push(kit.NewNotice("theme-created", theme.Text,
		"Created "+term.HomeRel(path, m.o.Term.Home),
		"Choose it with /theme "+name+` after editing its "base" and "overrides" (token colours).`))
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
