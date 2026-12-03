package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// LAUNCH-17: the welcome header names the effective effort the daemon
// resolved (model.list session entry, CFG-10) as Claude Code does:
// "<model> with <level> effort · <provider>". A model without effort
// shows none.
func TestHeaderShowsModelWithEffort(t *testing.T) {
	withEffort := func(applies bool) func(l *daemonlink.FakeLink) {
		return func(l *daemonlink.FakeLink) {
			scriptModels(l)
			l.Respond("model.list", map[string]any{
				"default": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
				"models": []map[string]any{
					{"provider": "gateway", "model": "gpt-6-luna", "supports_effort": applies, "priced": false, "default": true},
				},
				"effort_levels": []string{"low", "medium", "high", "xhigh", "max"},
				"session": map[string]any{"provider": "gateway", "model": "gpt-6-luna", "effort": "xhigh",
					"effort_source": "settings", "effort_applies": applies},
			})
			l.Snap.Session.Config = nil
		}
	}
	f := newTUI4Fixture(t, withEffort(true), "model_switch")
	head := strings.Join(strings.Split(f.screen(), "\n")[:3], "\n")
	if !strings.Contains(head, "gpt-6-luna with xhigh effort · gateway") {
		t.Fatalf("header has no effort:\n%s", f.screen())
	}
	g := newTUI4Fixture(t, withEffort(false), "model_switch")
	head = strings.Join(strings.Split(g.screen(), "\n")[:3], "\n")
	if strings.Contains(head, "effort") || !strings.Contains(head, "gpt-6-luna · gateway") {
		t.Fatalf("a model without effort shows one:\n%s", g.screen())
	}
}
