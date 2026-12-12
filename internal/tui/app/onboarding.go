package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/themepick"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ThemeChooserOptions configure the first-run theme chooser.
type ThemeChooserOptions struct {
	Term term.Caps
	Keys *keymap.Keymap
	// Current is the theme highlighted first ("dark" when empty).
	Current string
	// Resolve returns a built-in theme by its setting name as this
	// terminal shows it (nil = theme.Resolve).
	Resolve func(name string) *theme.Theme
	// Version is shown in the welcome line.
	Version string
	// NoSyntax: code highlighting is off.
	NoSyntax bool
	// SyntaxEnv is the environment setting that turned it off ("" = none).
	SyntaxEnv string
}

// themeChooser hosts the theme picker before the first session
// (LAUNCH-16): Claude Code's onboarding step "Choose the text style that
// looks best with your terminal".
type themeChooser struct {
	o      ThemeChooserOptions
	p      *themepick.Picker
	th     *theme.Theme
	w, h   int
	chosen string
	done   bool
}

func (t *themeChooser) env() dialogs.Env {
	return dialogs.Env{Theme: t.th, Glyphs: t.o.Term.Glyphs, Keys: t.o.Keys, Now: time.Now()}
}

func (t *themeChooser) resolve(name string) *theme.Theme {
	if t.o.Resolve != nil {
		if th := t.o.Resolve(name); th != nil {
			return th
		}
	}
	if th, err := theme.Resolve(name, "", t.o.Term.NoColor); err == nil {
		return th
	}
	return theme.Default()
}

func (t *themeChooser) Init() tea.Cmd { return nil }

func (t *themeChooser) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		t.w, t.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+t" {
			_, cmd := t.p.HandleKey(t.env(), msg)
			return t, cmd
		}
		res := t.o.Keys.Resolve(t.p.Contexts(), msg, time.Now())
		switch res.Action {
		case keymap.AppInterrupt, keymap.AppExit:
			t.done = true
			return t, tea.Quit
		case keymap.SelectCancel, keymap.AppEscape, "":
			// Esc does not skip the step.
			return t, nil
		}
		_, cmd := t.p.HandleAction(t.env(), res.Action, res.Key)
		return t, cmd
	case themepick.Preview:
		t.th = t.resolve(msg.Name)
	case themepick.ToggleSyntax:
		if t.o.SyntaxEnv != "" && t.o.NoSyntax {
			break // the environment decides
		}
		t.o.NoSyntax = !t.o.NoSyntax
		t.p.SetSyntax(!t.o.NoSyntax)
	case themepick.Chosen:
		t.chosen, t.done = msg.Name, true
		return t, tea.Quit
	}
	return t, nil
}

func (t *themeChooser) View() tea.View {
	if t.done {
		return tea.View{}
	}
	w, h := t.w, t.h
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	var lines []string
	if h >= 22 {
		welcome := t.th.Render(theme.Accent, "Welcome to sxh")
		if t.o.Version != "" {
			welcome += " " + t.th.Render(theme.Subtle, "v"+strings.TrimPrefix(t.o.Version, "v"))
		}
		lines = append(lines, welcome, "")
	}
	lines = append(lines, t.p.View(t.env(), w, h-len(lines))...)
	return tea.View{Content: strings.Join(lines, "\n")}
}

// newThemeChooser builds the chooser's model.
func newThemeChooser(o ThemeChooserOptions) *themeChooser {
	if o.Keys == nil {
		o.Keys = keymap.Default()
	}
	if o.Term.Glyphs == nil {
		o.Term.Glyphs = term.Unicode
	}
	if o.Current == "" {
		o.Current = "dark"
	}
	t := &themeChooser{o: o}
	entries := make([]themepick.Entry, 0, len(themepick.Builtins))
	for _, b := range themepick.Builtins {
		entries = append(entries, themepick.Entry{Name: b[0], Label: b[1], Theme: t.resolve(b[0])})
	}
	t.th = t.resolve(o.Current)
	t.p = themepick.New(entries, o.Current, false)
	t.p.SetOnboarding()
	t.p.SetSyntax(!o.NoSyntax)
	t.p.SetSyntaxEnv(o.SyntaxEnv)
	return t
}

// RunThemeChooser shows the first-run theme chooser and returns the
// chosen theme's setting name; ok is false when the user left with
// Ctrl+C (nothing is saved, the client exits).
func RunThemeChooser(ctx context.Context, o ThemeChooserOptions, popts ...tea.ProgramOption) (name string, ok bool, err error) {
	m := newThemeChooser(o)
	p := tea.NewProgram(m, append([]tea.ProgramOption{tea.WithContext(ctx)}, popts...)...)
	if _, err := p.Run(); err != nil {
		return "", false, err
	}
	return m.chosen, m.chosen != "", nil
}
