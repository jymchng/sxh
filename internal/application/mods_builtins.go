package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/plugins"
)

// BuiltinState is a built-in plugin as /plugin's Built-in tab lists it,
// with its switch (owner decision, 2026-12-10; docs/mods/interfaces.md
// "Built-in plugins").
type BuiltinState struct {
	plugins.Builtin
	// Enabled: no enabledPlugins entry turns it off.
	Enabled bool `json:"enabled"`
}

// ModsBuiltins lists the built-in plugins for a session's settings, in
// the tab's order. `plugin.enable` / `plugin.disable` with the id (and
// `sxh plugin enable|disable cc-plugin-<x>@builtin`) switch them.
func (s *Services) ModsBuiltins(ctx context.Context, sessionID string) []BuiltinState {
	ws := ""
	if sess, err := s.SessionGet(ctx, sessionID); err == nil {
		ws = sess.WorkspacePath
	}
	snap := s.sessionSettings(ctx, sessionID, ws)
	lookup := func(k, sub string) (any, bool) {
		if snap == nil {
			return nil, false
		}
		return snap.Lookup(k, sub)
	}
	var out []BuiltinState
	for _, b := range plugins.Builtins() {
		out = append(out, BuiltinState{Builtin: b, Enabled: plugins.BuiltinOn(b.ID, lookup)})
	}
	return out
}
