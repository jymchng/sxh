package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CONF-178: disableAgentView keeps the hub closed (/hub, double ←) and
// says why; SXH_DISABLE_AGENT_VIEW does the same.
func TestDisableAgentView(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.prefs = f.m.prefs.With(prefs.DisableAgentView, true)
	f.m.openHub(false)
	if f.m.hub() != nil {
		t.Fatal("hub opened")
	}
	if s := f.screen(); !strings.Contains(s, "Agent view is disabled by the 'disableAgentView' setting") {
		t.Fatalf("no reason:\n%s", s)
	}
	if r := f.m.leftPressed(); r.Handled {
		t.Fatal("← still leads to the hub")
	}
	if why := AgentViewOff(nil, func(k string) string {
		if k == "SXH_DISABLE_AGENT_VIEW" {
			return "1"
		}
		return ""
	}); why != "is disabled by SXH_DISABLE_AGENT_VIEW" {
		t.Fatalf("env: %q", why)
	}
}
