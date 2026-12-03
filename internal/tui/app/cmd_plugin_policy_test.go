package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Managed plugin allow-list in the /plugin dialog (EXT-14).

const policyPath = "/etc/sxh/managed-plugins.json"

// policyPlugins scripts plugin.list under an allow-list naming only
// "lint": toolkit (disabled) and notes may not be enabled.
func policyPlugins(l *daemonlink.FakeLink) {
	list := pluginList("disabled")
	reason := "plugin toolkit is not on the managed allow-list (strictKnownPlugins in " + policyPath + ")"
	for _, p := range list["plugins"].([]obj) {
		p["policy"] = "blocked"
		if p["name"] == "lint" {
			p["policy"] = "allowed"
		}
		if p["name"] == "toolkit" {
			p["policy_reason"] = reason
		}
	}
	list["policy"] = obj{"source": policyPath, "allow_list": true, "allowed": []string{"lint"}, "blocked": []string{}}
	l.Respond("plugin.list", list)
	l.Handle("plugin.enable", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Method: "plugin.enable", Code: -32030, Message: "plugin_blocked_by_policy",
			Data: map[string]any{"plugin": "toolkit", "policy": policyPath, "reason": reason}}
	})
}

func TestPluginPolicyIsShownInTheDialog(t *testing.T) {
	f := newTUI4Fixture(t, policyPlugins, "plugins")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugin")
	f.mustContain("Managed plugin policy ("+policyPath+"): only lint may be enabled.",
		"✔ lint", "enabled", "toolkit", "blocked by managed policy")
	// The detail of a blocked plugin says why and offers no enable action.
	f.key("down")
	f.key("enter")
	s := f.screen()
	if !strings.Contains(s, "Blocked by your administrator: plugin toolkit is not on the managed allow-list") ||
		!strings.Contains(s, policyPath) || strings.Contains(s, "Review and enable") {
		t.Fatalf("blocked plugin detail:\n%s", s)
	}
	if len(f.link.CallsTo("plugin.enable")) != 0 {
		t.Fatal("plugin.enable was sent for a blocked plugin")
	}
}

func TestPluginEnableBlockedByPolicyNamesThePolicy(t *testing.T) {
	// `/plugin enable <name>` on a plugin the list already marks blocked
	// does not open the trust prompt.
	f := newTUI4Fixture(t, policyPlugins, "plugins")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugin enable toolkit")
	if f.topID() == "plugin" || !strings.Contains(f.toastText(), "Not enabled: plugin toolkit is not on the managed allow-list") ||
		!strings.Contains(f.toastText(), policyPath) {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}

	// A policy that arrives between the review and the confirmation: the
	// daemon's refusal is shown with its reason, not as a bare error code.
	f = newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptPlugins(l)
		l.Handle("plugin.enable", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Method: "plugin.enable", Code: -32030, Message: "plugin_blocked_by_policy",
				Data: map[string]any{"plugin": "toolkit", "policy": policyPath,
					"reason": "plugin toolkit is not on the managed allow-list (strictKnownPlugins in " + policyPath + ")"}}
		})
	}, "plugins")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugin enable toolkit")
	f.mustContain("Enable plugin toolkit 1.2.0?")
	f.key("1")
	f.mustContain("Not enabled: plugin toolkit is not on the managed allow-list (strictKnownPlugins in " + policyPath + ")")
}
