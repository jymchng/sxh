package hooks

import (
	"strings"
	"testing"
)

// TestOrderPlugins (09-settings "Plugin keys"; Claude Code 2.1.337):
// prependPlugins' plugins run first in the listed order, appendPlugins'
// last in the listed order, the others between as they were; hooks of
// no plugin keep their places.
func TestOrderPlugins(t *testing.T) {
	list := []Hook{
		{Command: "user"},
		{Command: "a1", Plugin: "a", PluginMarketplace: "m"},
		{Command: "b1", Plugin: "b"},
		{Command: "a2", Plugin: "a", PluginMarketplace: "m"},
		{Command: "c1", Plugin: "c"},
		{Command: "d1", Plugin: "d"},
		{Command: "session"},
	}
	names := func(l []Hook) string {
		var out []string
		for _, h := range l {
			out = append(out, h.Command)
		}
		return strings.Join(out, " ")
	}
	if got := names(OrderPlugins(list, nil, nil)); got != "user a1 b1 a2 c1 d1 session" {
		t.Fatalf("no keys: %s", got)
	}
	if got := names(OrderPlugins(list, []string{"zzz"}, []string{"other@m"})); got != "user a1 b1 a2 c1 d1 session" {
		t.Fatalf("keys naming no plugin with hooks: %s", got)
	}
	got := names(OrderPlugins(list, []string{"d", "c"}, []string{"b", "a@m"}))
	if got != "user d1 c1 b1 a1 a2 session" {
		t.Fatalf("ordered: %s", got)
	}
	if names(list) != "user a1 b1 a2 c1 d1 session" {
		t.Fatal("the given list was changed")
	}
}
