package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// OWN-129: "@rev task" typed in the agents view starts the session as
// the agent rev (Claude Code 2.1.358, live, captures
// cc-2.1.358/session-marks: job template rev, `--agent rev`, the prompt
// without the mention). The view writes no settings itself: the
// launcher's own `--agent` code does (Options.StartAs), before the task
// is sent. The task goes with its mention as text, as before, when the
// folder is one `sxh --agent` would ask about first, when the new
// session has no agent of that name, when the view is no approver and
// when the launcher gave no such code; a start that fails sends nothing.
func TestHubTaskForAnAgentStartsAsIt(t *testing.T) {
	type start struct{ sid, agent string }
	for _, c := range []struct {
		name      string
		trusted   bool
		defined   bool // the new session lists the agent
		role      daemonlink.Role
		noStartAs bool
		fail      error
		typed     string
		want      string // the agent started as
		prompt    string // the task sent ("" = none)
	}{
		{name: "known agent", trusted: true, defined: true, typed: "@rev fix the parser", want: "rev", prompt: "fix the parser"},
		{name: "as the menu inserts it", trusted: true, defined: true, typed: "@agent-rev fix the parser", want: "rev", prompt: "fix the parser"},
		{name: "folder not trusted", defined: true, typed: "@rev fix the parser", prompt: "@agent-rev fix the parser"},
		{name: "no such agent in the new session", trusted: true, typed: "@rev fix the parser", prompt: "@agent-rev fix the parser"},
		{name: "name no agent has", trusted: true, defined: true, typed: "@nosuch fix the parser", prompt: "@nosuch fix the parser"},
		{name: "view is a controller", trusted: true, defined: true, role: daemonlink.RoleController, typed: "@rev fix the parser", prompt: "@agent-rev fix the parser"},
		{name: "launcher without the path", trusted: true, defined: true, noStartAs: true, typed: "@rev fix the parser", prompt: "@agent-rev fix the parser"},
		{name: "start refused", trusted: true, defined: true, fail: errors.New("denied"), typed: "@rev fix the parser", want: "rev"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := hubFixture(t, append(append([]string{}, tui5Features...), string(daemonlink.GateTrust))...)
			if c.role != "" {
				f.m.o.Role = c.role
			}
			if f.m.o.Role != daemonlink.RoleApprover && c.role == "" {
				t.Fatalf("the fixture's role is %q", f.m.o.Role)
			}
			f.route(router{
				"session.overview":    okv(map[string]any{"sessions": hubEntries()}),
				"session.update":      okv(map[string]any{}),
				"workspace.trust.get": okv(map[string]any{"path": "/w", "required": true, "trusted": c.trusted}),
				"agent.definitions.list": func(p map[string]any) (any, error) {
					defs := []map[string]any{{"name": "Explore", "description": "Looks around."}}
					if p["session_id"] != "ses-fake" || c.defined {
						defs = append(defs, map[string]any{"name": "rev", "description": "Reviews things."})
					}
					return map[string]any{"definitions": defs}, nil
				},
			})
			var started []start
			var order []string
			if !c.noStartAs {
				f.m.o.StartAs = func(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid, agent string) error {
					started = append(started, start{sid, agent})
					order = append(order, "start")
					return c.fail
				}
			}
			f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
			f.m.openHub(false)
			f.advance(0)
			f.typeText("@")
			f.advance(0) // the menu's agents (agent.definitions.list)
			f.key("backspace")
			f.typeText(c.typed)
			f.key("enter")
			f.advance(0)
			if c.want == "" && len(started) != 0 {
				t.Fatalf("started as %+v, want no agent start", started)
			}
			if c.want != "" && (len(started) != 1 || started[0] != start{"ses-fake", c.want}) {
				t.Fatalf("started as %+v, want %s on the new session", started, c.want)
			}
			// The view itself never sets the session's settings.
			for _, call := range f.link.CallsTo("session.configure") {
				if ch, _ := call.Args[1].(map[string]any); ch["settings"] != nil || ch["managed_settings"] != nil || ch["cli_permission_rules"] != nil {
					t.Fatalf("the view configured %v", ch)
				}
			}
			var sent []string
			for _, call := range f.link.Calls() {
				if call.Method == "turn.submit" || call.Method == "submit" {
					sent = append(sent, call.Args[1].(string))
				}
			}
			switch {
			case c.prompt == "" && len(sent) != 0:
				t.Fatalf("sent %q after a refused start", sent)
			case c.prompt != "" && (len(sent) != 1 || sent[0] != c.prompt):
				t.Fatalf("sent %q, want %q; calls: %+v", sent, c.prompt, f.link.Calls())
			}
			if c.fail != nil && !strings.Contains(f.screen(), "denied") {
				t.Fatalf("the refusal is not shown:\n%s", f.screen())
			}
		})
	}
}

// The agents of the view's "@" menu are asked for when the view opens,
// also while an overview asked for earlier is still on its way (the
// frame then starts no overview of its own, and the agents used to wait
// for the next one, seconds later: the menu listed none meanwhile).
func TestHubAsksForItsAgentsWhileAnOverviewIsOnItsWay(t *testing.T) {
	f := hubFixture(t)
	r := agentsRouter()
	r["session.overview"] = okv(map[string]any{"sessions": hubEntries()})
	f.route(r)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	hubUI(f.m).inflight = true // the background overview has not answered
	f.m.openHub(false)
	f.advance(0)
	if got := len(f.link.CallsTo("agent.definitions.list")); got != 1 {
		t.Fatalf("agent.definitions.list asked %d times with an overview on its way, want 1", got)
	}
	f.typeText("@rev")
	f.has("* reviewer")
}

// The view opened while an overview was on its way, and that overview
// came before the next frame: nothing asked for the "@" menu's agents
// until the next one, livePoll (10 s) later (seen live in 1 of 5 runs of
// the scenario on a busy machine).
func TestHubAsksForItsAgentsWhenAnEarlierOverviewComes(t *testing.T) {
	for _, dropped := range []bool{false, true} { // the view's own request reached Update while the other was on its way, or not at all
		f := hubFixture(t)
		r := agentsRouter()
		r["session.overview"] = okv(map[string]any{"sessions": hubEntries()})
		f.route(r)
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		before := f.m.pollHub() // asked for before the view opened
		open := f.m.openHub(false)
		if !dropped {
			f.run(open, 0)
			if got := len(f.link.CallsTo("agent.definitions.list")); got != 1 {
				t.Fatalf("agent.definitions.list asked %d times at the view's own request, want 1", got)
			}
		}
		f.run(before, 0)
		if got := len(f.link.CallsTo("agent.definitions.list")); got != 1 {
			t.Fatalf("dropped %v: agent.definitions.list asked %d times once the overview came, want 1", dropped, got)
		}
		f.typeText("@rev")
		f.has("* reviewer")
	}
}
