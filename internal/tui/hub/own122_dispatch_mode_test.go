package hub

import "testing"

// TestNewSessionTakesTheViewsMode: a session started from the agents
// view starts in the view's permission mode (Claude Code 2.1.358, live:
// manual from a session started with --permission-mode default, plan
// after shift+tab to plan, auto from a session in auto mode). A mode set
// in the view wins; a view in a mode that skips the questions hands
// nothing on.
func TestNewSessionTakesTheViewsMode(t *testing.T) {
	for view, want := range map[string]string{
		"default": "default", "plan": "plan", "acceptEdits": "acceptEdits", "auto": "auto",
		"": "", "bypassPermissions": "", "dontAsk": "",
	} {
		h, e := newHub(Options{Workspace: "/src/web", Mode: view})
		typeIn(h, e, "run the build")
		m, ok := kx(h, e, "enter").(DispatchIntent)
		if !ok || m.Mode != want {
			t.Errorf("view in %q: %#v, want mode %q", view, m, want)
		}
	}
	h, e := newHub(Options{Workspace: "/src/web", Mode: "auto"})
	h.def.Mode = "plan"
	typeIn(h, e, "run the build")
	if m, ok := kx(h, e, "enter").(DispatchIntent); !ok || m.Mode != "plan" {
		t.Errorf("a mode set in the view: %#v", m)
	}
}
