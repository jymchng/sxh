package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CONF-179: defaultView "chat" asks session.configure {brief: "true"}
// once per session (daemon feature brief_mode); a session in brief mode
// shows the chat view, and ctrl+o leaves it.
func TestDefaultViewChat(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, "session_configure", "brief_mode")
	f.m.prefs = f.m.prefs.With(prefs.DefaultView, "chat")
	f.configChanged("default")
	f.configChanged("default")
	calls := f.link.CallsTo("session.configure")
	var brief int
	for _, c := range calls {
		if c.Args[1].(map[string]any)["brief"] == "true" {
			brief++
		}
	}
	if brief != 1 {
		t.Fatalf("brief asked %d times: %v", brief, calls)
	}
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"brief": "true"}, "by": "cli"}))
	if !f.m.briefMode() || !f.m.trOptions().Chat {
		t.Fatal("brief mode does not select the chat view")
	}
	f.m.verbose = true
	if o := f.m.trOptions(); !o.Chat || !o.Detailed {
		t.Fatal("options")
	}

	g := newFixture(t, daemonlink.RoleApprover)
	withCaps(g, "session_configure") // no brief_mode
	g.m.prefs = g.m.prefs.With(prefs.DefaultView, "chat")
	g.configChanged("default")
	for _, c := range g.link.CallsTo("session.configure") {
		if strings.Contains(c.Method, "brief") || c.Args[1].(map[string]any)["brief"] != nil {
			t.Fatal("brief asked of a daemon without brief_mode")
		}
	}
}
