package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// childViewFixture views the background child of the subagents fixture.
func childViewFixture(t *testing.T, r router, features ...string) *fixture {
	t.Helper()
	f := tui5Fixture(t, features...)
	if r == nil {
		r = router{}
	}
	if r["session.tree"] == nil {
		r["session.tree"] = okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})
	}
	f.route(r)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.link.Snap.Cursor = 1000
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		if id == "ses-1" {
			return f.link.Snap, nil
		}
		return childSnapshot(id), nil
	}
	f.run(f.m.viewChild("ses-c1"), 0)
	if f.m.s.ID() != "ses-c1" || childView(f.m) == nil {
		t.Fatalf("not viewing the child: %s", f.m.s.ID())
	}
	return f
}

// AGENT-08, Claude Code 2.1.339 (live capture 2026-12-09): /compact,
// /clear and /rewind typed in an agent's view act on the main
// conversation and ask first, with "No, cancel" focused.
func TestChildViewCommandsAskBeforeActingOnMain(t *testing.T) {
	for _, name := range []string{"compact", "clear", "rewind"} {
		t.Run(name, func(t *testing.T) {
			f := childViewFixture(t, nil)
			f.typeText("/" + name)
			f.key("enter")
			f.has("/"+name+" acts on the main conversation, not this agent",
				"Run /"+name+" on the main conversation", "❯ No, cancel", "Enter to confirm · Esc to cancel")
			// Enter on the focused "No, cancel": nothing runs, the view stays.
			f.key("enter")
			if f.m.s.ID() != "ses-c1" || childView(f.m) == nil {
				t.Fatalf("cancel left the agent's view: %s", f.m.s.ID())
			}
			if strings.Contains(f.screen(), "acts on the main conversation") {
				t.Fatalf("the confirmation stayed:\n%s", f.screen())
			}
			for _, c := range f.link.Calls() {
				if strings.HasPrefix(c.Method, "session.compact") || c.Method == "session.clear" || c.Method == "session.rewind" {
					t.Fatalf("%s ran after cancel", c.Method)
				}
			}
			// Confirmed: back on main, where the command runs.
			f.typeText("/" + name)
			f.key("enter")
			f.key("up")
			f.key("enter")
			if f.m.s.ID() != "ses-1" || childView(f.m) != nil {
				t.Fatalf("confirmed /%s did not go to the main conversation: %s", name, f.m.s.ID())
			}
		})
	}
}

// /model and /fast set the main conversation's model and fast mode: they
// do not run from an agent's view, and the typed command stays.
func TestChildViewRefusesModelAndFast(t *testing.T) {
	f := childViewFixture(t, nil)
	f.typeText("/model sonnet")
	f.key("enter")
	if got := f.toastText(); got != "/model changes the main conversation's model, not this agent's" {
		t.Fatalf("toast %q", got)
	}
	if f.m.comp.Value() != "/model sonnet" || f.m.s.ID() != "ses-c1" {
		t.Fatalf("composer %q, session %s", f.m.comp.Value(), f.m.s.ID())
	}
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		t.Fatalf("/model ran from the agent's view (%d calls)", n)
	}
	f.m.comp.SetValue("")
	f.typeText("/fast")
	f.key("enter")
	if got := f.toastText(); got != "/fast changes the main conversation's fast mode, not this agent's" {
		t.Fatalf("toast %q", got)
	}
}

// Every other built-in command goes to the main conversation; /btw
// answers from the viewed agent's transcript.
func TestChildViewOtherCommandsGoToMainAndBtwStays(t *testing.T) {
	f := childViewFixture(t, router{
		"session.side_query": func(p map[string]any) (any, error) {
			return map[string]any{"query_id": p["query_id"], "answer": "400 lines.", "model": "sxh-fake-1"}, nil
		},
	}, append(append([]string{}, tui5Features...), "side_query")...)
	f.typeText("/btw how many lines?")
	f.key("enter")
	if f.m.s.ID() != "ses-c1" {
		t.Fatalf("/btw left the agent's view: %s", f.m.s.ID())
	}
	if p := f.lastCall("session.side_query"); p["session_id"] != "ses-c1" || p["question"] != "how many lines?" {
		t.Fatalf("/btw did not ask the viewed agent: %+v", p)
	}
	f.key("esc")
	f.m.comp.SetValue("")
	f.typeText("/tasks")
	f.key("enter")
	if f.m.s.ID() != "ses-1" || childView(f.m) != nil {
		t.Fatalf("/tasks did not go to the main conversation: %s", f.m.s.ID())
	}
	f.has("Background")
}
