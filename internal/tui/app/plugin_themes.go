package app

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/dialogs/themepick"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Plugin themes (EXT-13). sxh-daemon lists the theme files of enabled
// plugins in plugin.list (components of kind "theme", named
// "<plugin>:<theme>"); the TUI reads them like its own custom theme
// files (same format: {"base", "overrides"}) and offers them in /theme
// after the custom themes. tui.json saves the namespaced name, so a
// name with ":" is a plugin theme: start-up draws the default theme
// until plugin.list arrives, then applies it (theme.Resolve does not
// report plugin names as missing files).

// pluginTheme is one theme file of an enabled plugin.
type pluginTheme struct {
	Name  string // "<plugin>:<theme>", the tui.json value
	Label string // "<theme> (<plugin> plugin)"
	Path  string // the JSON file, on the daemon's (local) host
}

type pluginThemeState struct {
	list    []pluginTheme
	fetched bool
	missing string // the saved plugin theme that was not found (toast once)
}

func pluginThemes(m *Model) *pluginThemeState { return feature[pluginThemeState](m, "pluginThemes") }

func init() {
	// The saved theme may be a plugin's: read plugin.list once attached.
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if !theme.IsPluginName(m.loadSettings().String("theme")) {
			return nil
		}
		return m.fetchPluginThemes(applySavedPluginTheme)
	})
	// Plugins enabled, disabled or changed: read the list again, and keep
	// a plugin theme in use up to date.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "extensions.reloaded" || !pluginThemes(m).fetched {
			return nil
		}
		return m.fetchPluginThemes(applySavedPluginTheme)
	})
}

// fetchPluginThemes reads plugin.list, keeps the enabled plugins' theme
// files, then runs then. Without the plugins feature it runs then at once.
func (m *Model) fetchPluginThemes(then func(m *Model) tea.Cmd) tea.Cmd {
	if !m.gate(string(daemonlink.GatePlugins)) || m.o.Link == nil {
		return then(m)
	}
	return call(m, "plugin.list", map[string]any{"session_id": m.sid()}, func(m *Model, l plugdlg.List, err error) tea.Cmd {
		st := pluginThemes(m)
		if err == nil {
			st.list, st.fetched = pluginThemeList(l), true
		}
		return then(m)
	})
}

// pluginThemeList picks the theme files of enabled plugins.
func pluginThemeList(l plugdlg.List) []pluginTheme {
	var out []pluginTheme
	for _, p := range l.Plugins {
		if p.Status != "enabled" {
			continue
		}
		for _, c := range p.Components {
			plugin, name, ok := strings.Cut(c.Name, ":")
			if c.Kind != "theme" || !ok || name == "" || !filepath.IsAbs(c.Path) || !strings.EqualFold(filepath.Ext(c.Path), ".json") {
				continue
			}
			out = append(out, pluginTheme{
				Name:  c.Name,
				Label: term.Sanitize(name, term.Inline) + " (" + term.Sanitize(plugin, term.Inline) + " plugin)",
				Path:  c.Path,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// pluginThemeNames lists the plugin theme names (tui.json values).
func (m *Model) pluginThemeNames() []string {
	var out []string
	for _, t := range pluginThemes(m).list {
		out = append(out, t.Name)
	}
	return out
}

// themeChoices are the non-built-in theme names: custom files, then
// plugin themes.
func (m *Model) themeChoices() []string {
	return append(m.customThemes(), m.pluginThemeNames()...)
}

// findPluginTheme looks a plugin theme up by name.
func (m *Model) findPluginTheme(name string) (pluginTheme, bool) {
	for _, t := range pluginThemes(m).list {
		if t.Name == name {
			return t, true
		}
	}
	return pluginTheme{}, false
}

// loadPluginTheme reads a plugin theme file. The theme keeps the
// namespaced name; like a custom file, a broken one still gives a usable
// theme and a diagnostic.
func (m *Model) loadPluginTheme(p pluginTheme) (*theme.Theme, error) {
	t, err := theme.Load(p.Path)
	if t == nil {
		t = theme.Default()
	} else {
		t.Name = p.Name
	}
	if err != nil {
		err = fmt.Errorf("plugin theme %s: %s", p.Name, strings.ReplaceAll(err.Error(), "theme "+p.Path+": ", ""))
	}
	if m.o.Term.NoColor {
		t = t.WithNoColor()
	}
	if m.th != nil && m.th.HighContrast {
		t = t.WithHighContrast()
	}
	return t, err
}

// applySavedPluginTheme switches to the plugin theme tui.json names once
// plugin.list is known; a theme that is gone is reported once.
func applySavedPluginTheme(m *Model) tea.Cmd {
	name := m.loadSettings().String("theme")
	if !theme.IsPluginName(name) || m.dlg.Get(themepick.ID) != nil {
		return nil
	}
	st := pluginThemes(m)
	p, ok := m.findPluginTheme(name)
	if !ok {
		if st.fetched && st.missing != name {
			st.missing = name
			m.toast("Theme "+term.Sanitize(name, term.Inline)+" is not available (its plugin is disabled or gone) · /theme to choose another", 6*time.Second)
		}
		return nil
	}
	st.missing = ""
	t, err := m.loadPluginTheme(p)
	m.showTheme(t)
	m.cfg.themeName = name
	if err != nil {
		m.toast(term.Sanitize(err.Error(), term.Inline), 6*time.Second)
	}
	return nil
}
