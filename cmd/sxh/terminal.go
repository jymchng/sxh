package main

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Terminal integration settings (TUI-6): motion, notifications, progress,
// clipboard, syntax highlighting, the focus view and high contrast. Each
// comes from the preferences (config.go); some also from the environment.

// resolveMotion picks the motion level: --motion, then --reduced-motion,
// then SXH_TUI_MOTION, then SXH_TUI_REDUCED_MOTION, then the settings
// (sxhTui.motion, else reduced when prefersReducedMotion), else full
// (design §4.7).
func resolveMotion(flag string, flagReduced bool, getenv func(string) string, config string) (anim.Motion, error) {
	if flag != "" {
		m, ok := anim.ParseMotion(strings.ToLower(strings.TrimSpace(flag)))
		if !ok {
			return anim.MotionFull, errors.New("--motion must be full, reduced or off")
		}
		return m, nil
	}
	return anim.ResolveMotion(flagReduced, getenv, config), nil
}

// envOn reads a boolean environment switch ("" = unset).
func envOn(getenv func(string) string, k string) (on, set bool) {
	switch strings.ToLower(strings.TrimSpace(getenv(k))) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}

// terminalSettings are the app options derived from the preferences and the
// environment.
type terminalSettings struct {
	notify       term.NotifyChannel
	progress     bool
	copyOnSelect bool
	noSyntax     bool
	// syntaxEnv is the environment setting that turned code highlighting
	// off ("CLAUDE_CODE_SYNTAX_HIGHLIGHT=0"); "" when the settings decide.
	syntaxEnv    string
	focusView    bool
	highContrast bool
}

func terminalOptions(tc tuiConfig, tcaps term.Caps, getenv func(string) string) terminalSettings {
	s := terminalSettings{
		notify:       term.ParseNotifyChannel(tc.TurnNotify),
		progress:     tcaps.Progress && (tc.Progress == nil || *tc.Progress),
		copyOnSelect: tc.CopyOnSelect == nil || *tc.CopyOnSelect,
		noSyntax:     tc.SyntaxHighlighting != nil && !*tc.SyntaxHighlighting,
		focusView:    tc.FocusView,
		highContrast: tc.HighContrast,
	}
	if v := getenv("SXH_TUI_TURN_NOTIFY"); v != "" {
		s.notify = term.ParseNotifyChannel(v)
	}
	if on, set := envOn(getenv, "SXH_TUI_HIGH_CONTRAST"); set {
		s.highContrast = on
	}
	if on, set := envOn(getenv, "SXH_TUI_SYNTAX"); set {
		s.noSyntax = !on
		if !on {
			s.syntaxEnv = "SXH_TUI_SYNTAX=" + strings.TrimSpace(getenv("SXH_TUI_SYNTAX"))
		}
	}
	// Claude Code 2.1.341: a falsy CLAUDE_CODE_SYNTAX_HIGHLIGHT turns
	// highlighting off whatever the settings say; any other value
	// leaves them to decide. The SXH_ name wins when both are set.
	for _, name := range envx.Names("CLAUDE_CODE_SYNTAX_HIGHLIGHT") {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			continue
		}
		if on, set := envOn(getenv, name); set && !on {
			s.noSyntax, s.syntaxEnv = true, name+"="+v
		}
		break
	}
	return s
}

// themeLoader re-resolves the configured theme (custom theme files may
// change while sxh runs; reloaded on focus).
func themeLoader(name, dir string, noColor, ansi16, highContrast bool) func() (*theme.Theme, error) {
	return func() (*theme.Theme, error) {
		th, err := theme.Resolve(name, dir, noColor)
		if err != nil {
			return nil, err
		}
		// A 16-colour terminal (TERM=xterm, PuTTY) gets the palette
		// version of the default themes, so bands and diffs keep their
		// backgrounds instead of being rounded to the nearest of 16.
		if alt := map[string]string{"dark": "ansi16", "light": "light-ansi"}[name]; ansi16 && alt != "" {
			if t, ok := theme.Builtin(alt); ok {
				th = t
				if noColor {
					th = th.WithNoColor()
				}
			}
		}
		if highContrast {
			th = th.WithHighContrast()
		}
		return th, nil
	}
}

// colorOptions are the program options that make the renderer follow
// Claude Code's colour rules where its own detection would not
// (term.ColorLevel): on a terminal that takes 24-bit colour it keeps the
// themes' RGB values (tmux with CLAUDE_CODE_TMUX_TRUECOLOR, for one), and
// with FORCE_COLOR it keeps colour against NO_COLOR.
func colorOptions(c term.Caps) []tea.ProgramOption {
	if c.TrueColor {
		return []tea.ProgramOption{tea.WithColorProfile(colorprofile.TrueColor)}
	}
	if c.Env != nil && !c.NoColor {
		if v, _ := c.Env("NO_COLOR"); v != "" {
			return []tea.ProgramOption{tea.WithColorProfile(c.Profile)}
		}
	}
	return nil
}
