package app

import (
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// Display settings the app reads from the preferences itself (REND-19):
//
//	showTurnDuration   bool, default true: the "Worked for 10s · done
//	                   12:58" row after each turn (Claude Code's key, in
//	                   the user settings)
//	sxhTui.hyperlinks  bool, default: the terminal probe. Links as OSC 8
//	                   hyperlinks (true) or "text (url)" (false); the
//	                   SXH_TUI_HYPERLINKS environment variable wins
//
// /config lists and changes them (cmd_config.go).

// displayState is the display settings kept on the Model.
type displayState struct {
	// hideTurnDuration is showTurnDuration false.
	hideTurnDuration bool
}

func display(m *Model) *displayState { return feature[displayState](m, "partr.display") }

func init() {
	// Read whenever the preferences change (start, settings.changed).
	RegisterPrefHook(func(m *Model) {
		display(m).hideTurnDuration = !m.prefs.Bool(prefs.TurnDuration, true)
		// REND-21 override of the OSC 8 probe: sxhTui.hyperlinks.
		if m.prefs.IsSet(prefs.Hyperlinks) {
			m.o.Term.Hyperlinks = m.prefs.Bool(prefs.Hyperlinks, true)
		}
		if v, ok := lookupEnv("SXH_TUI_HYPERLINKS"); ok && v != "" {
			m.o.Term.Hyperlinks = v != "0" && v != "false" && v != "off"
		}
	})
}

// backgroundHint is the hint under a long-running command (REND-10,
// tui/21): "ctrl+b ctrl+b (twice) to run in background" inside tmux,
// where Ctrl+B is the prefix key and must be pressed twice, and
// "ctrl+b to run in background" outside it. The key is the one bound to
// the action; the hint is empty when the action is unbound, the daemon
// cannot background a call, this client may not ask for it, or
// background tasks are off (backgroundTasksOff).
func (m *Model) backgroundHint() string {
	if !m.gate(string(daemonlink.GateToolBackground)) || !m.o.Role.CanSubmit() {
		return ""
	}
	return m.backgroundKeyHint()
}

// backgroundTasksOff reports CLAUDE_CODE_DISABLE_BACKGROUND_TASKS in the
// client's environment: nothing moves to the background, and Claude
// Code 2.1.358 shows no hint under a running command (live, probe
// bg-off of 2026-12-30).
func (m *Model) backgroundTasksOff() bool {
	for _, k := range []string{"SXH_DISABLE_BACKGROUND_TASKS", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS"} {
		if v, set := m.getenv(k); set {
			return envx.TruthyValue(v)
		}
	}
	return false
}

// backgroundKeyHint is the hint text for the key bound to ActBackground.
func (m *Model) backgroundKeyHint() string {
	if m.backgroundTasksOff() {
		return ""
	}
	ks := m.keys.KeysFor(keymap.Global, ActBackground)
	if len(ks) == 0 {
		return ""
	}
	key := ks[0]
	if key == "ctrl+b" && m.o.Term.InTmux {
		return "ctrl+b ctrl+b (twice) to run in background"
	}
	return key + " to run in background"
}
