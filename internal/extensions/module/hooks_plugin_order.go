package extmodule

import (
	"context"
	"os"

	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/settings"
)

// Settings keys that order the hooks of plugins (Claude Code 2.1.337).
const (
	keyPrependPlugins = "prependPlugins"
	keyAppendPlugins  = "appendPlugins"
)

// pluginHookOrder puts the plugins' hooks of a view in the order
// prependPlugins and appendPlugins give (hooks.OrderPlugins). As in
// Claude Code the keys count from the managed settings only, or, on a
// machine without managed settings, from the user settings.
func (m *Module) pluginHookOrder(ctx context.Context, sessionID string, list []hooks.Hook) []hooks.Hook {
	has := false
	for _, h := range list {
		if h.Plugin != "" {
			has = true
			break
		}
	}
	if !has {
		return list
	}
	s := m.sessionSettings(ctx, sessionID)
	if s == nil {
		return list
	}
	from := func(sc settings.Scope) bool { return sc == settings.ScopeManaged }
	if p := settings.ResolvePaths().Managed; p != "" {
		if _, err := os.Stat(p); err != nil {
			from = func(sc settings.Scope) bool { return sc == settings.ScopeUser }
		}
	} else {
		from = func(sc settings.Scope) bool { return sc == settings.ScopeUser }
	}
	prepend, _ := s.StringsFrom(keyPrependPlugins, from)
	appendList, _ := s.StringsFrom(keyAppendPlugins, from)
	return hooks.OrderPlugins(list, prepend, appendList)
}
