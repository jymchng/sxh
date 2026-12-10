package app

import "github.com/sxh-io/sxh/internal/tui/prefs"

// The built-in plugins the terminal honours (owner decision,
// 2026-12-10): Claude Code's cc-plugin-<x>@builtin mods, which sxh draws
// natively, switched by their enabledPlugins entries
// (internal/plugins/builtins.go lists them for /plugin's Built-in tab).
const (
	builtinSpinnerTips             = "cc-plugin-tips@builtin"
	builtinVerbs            = "cc-plugin-verbs@builtin"
	builtinTitleMark        = "cc-plugin-title-mark@builtin"
	builtinTerminalProgress = "cc-plugin-terminal-progress@builtin"
	builtinDiff             = "cc-plugin-diff@builtin"
)

// builtinOn reads a built-in's enabledPlugins entry: on unless a scope
// turns it off.
func (m *Model) builtinOn(id string) bool {
	return m.prefs.Bool(prefs.U("enabledPlugins", id), true)
}

// plainVerbs: the activity row says what happens ("Responding") instead
// of a whimsical verb, by the spinnerVerbs setting or with the Spinner
// verbs built-in off.
func (m *Model) plainVerbs() bool { return m.o.PlainVerbs || !m.builtinOn(builtinVerbs) }

// builtinMissing is the line of a built-in's command when the built-in
// is off.
func builtinMissing(command, title string) string {
	return "/" + command + " comes from " + title + ", which isn't running in this session."
}
