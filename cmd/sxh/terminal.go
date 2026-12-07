package main

import (
	"errors"
	"strings"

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
