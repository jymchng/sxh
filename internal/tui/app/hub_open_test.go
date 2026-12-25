package app

import (
	"context"
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/hub"
)

// Opening the agents view (OWN-121, docs/perf/results/hub-open.md):
// what is on its first frame and what it asks the daemon for, counted
// on the link (PERF-GUARD-03's share of the agents view,
// docs/perf/prd-06-perf-guards.md).

// The session's footer reads the overview while the conversation is on
// screen; ← then opens the agents view with those rows on its first
// frame, before any answer, and asks for a new overview with the key.
func TestHubOpensWithTheRowsTheClientKnows(t *testing.T) {
	f := hubFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.advance(0) // the footer's overview
	n := len(f.link.CallsTo("session.overview"))
	if n == 0 {
		t.Fatal("the session read no overview for its footer")
	}
	// Opened without running its command: nothing was asked yet.
	f.m.openHub(false)
	if got := len(f.link.CallsTo("session.overview")); got != n {
		t.Fatalf("opening the hub asked %d overviews before its first frame, want 0", got-n)
	}
	f.has("refactor parser", "docs sweep", "1 awaiting input")
	f.lacks("Loading sessions")
	f.lacks("refreshing…")
	if !f.hub().Seeded() {
		t.Fatal("the rows are not marked as the client's own")
	}
	// The key's own request, not one frame later.
	f.send(hubPollMsg{})
	if got := len(f.link.CallsTo("session.overview")); got != n+1 {
		t.Fatalf("overviews after the key = %d, want %d", got, n+1)
	}
	if f.hub().Seeded() {
		t.Fatal("the daemon's answer did not replace the client's rows")
	}
	// The frame that follows asks nothing more.
	f.advance(0)
	if got := len(f.link.CallsTo("session.overview")); got != n+1 {
		t.Fatalf("overviews after the next frame = %d, want %d", got, n+1)
	}
}

// Opening the hub asks for the overview with its own command, not one
// frame later (a frame is at least anim.MinInterval away): one request,
// and the rows without a frame in between.
func TestHubOpenAsksWithoutAFrame(t *testing.T) {
	f := hubFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.run(f.m.openHub(false), 0)
	if got := len(f.link.CallsTo("session.overview")); got != 1 {
		t.Fatalf("overviews with the key = %d, want 1", got)
	}
	f.has("refactor parser", "docs sweep")
	f.lacks("Loading sessions")
}

// `sxh agents` asks for the overview while it makes the session behind
// the view (cmd/sxh): the root hub opens with those rows and asks for
// no second overview before the event feed's.
func TestHubRootOpensWithTheLaunchRows(t *testing.T) {
	f := hubFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	pre := ReadHubOverview(context.Background(), f.link)
	if _, err := pre.Wait(); err != nil {
		t.Fatal(err)
	}
	f.m.o.HubOverview = pre
	f.m.openHub(true)
	f.has("refactor parser", "docs sweep", "1 awaiting input")
	f.lacks("Loading sessions")
	f.lacks("refreshing…")
	if got := len(f.link.CallsTo("session.overview")); got != 1 {
		t.Fatalf("overviews before the first frame = %d, want the launch's 1", got)
	}
}

// The launch's overview is still on its way when the screen starts: the
// hub opens on its loading text and takes that answer, with no request
// of its own.
func TestHubRootWaitsForTheLaunchRequest(t *testing.T) {
	f := hubFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	pre := &HubOverview{done: make(chan struct{})}
	f.m.o.HubOverview = pre
	f.m.openHub(true)
	f.has("Loading sessions from sxh-daemon…")
	raw, _ := json.Marshal(hubEntries())
	if err := json.Unmarshal(raw, &pre.entries); err != nil {
		t.Fatal(err)
	}
	close(pre.done)
	f.send(hubPollMsg{})
	f.has("refactor parser", "docs sweep")
	if got := len(f.link.CallsTo("session.overview")); got != 0 {
		t.Fatalf("the hub asked %d overviews of its own, want 0", got)
	}
}

// The list of sessions does not wait for the "@" agents
// (agent.definitions.list reads the agent files and the plugins): the
// two are separate commands, so they run side by side.
func TestHubOverviewDoesNotWaitForTheAgents(t *testing.T) {
	f := hubFixture(t)
	r := agentsRouter()
	r["session.overview"] = okv(map[string]any{"sessions": hubEntries()})
	f.route(r)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	batch, ok := f.m.pollHub()().(tea.BatchMsg)
	if !ok {
		t.Fatal("the hub's read is one command")
	}
	var seen [][]string
	for _, cmd := range batch {
		if cmd == nil {
			continue
		}
		before := len(f.link.Calls())
		msg := cmd()
		var methods []string
		for _, c := range f.link.Calls()[before:] {
			methods = append(methods, c.Method)
		}
		seen = append(seen, methods)
		f.send(msg)
	}
	if len(seen) != 2 || len(seen[0]) != 1 || len(seen[1]) != 1 ||
		seen[0][0] != "agent.definitions.list" || seen[1][0] != "session.overview" {
		t.Fatalf("the commands of a hub read asked %v, want [agent.definitions.list] and [session.overview]", seen)
	}
	f.typeText("@rev")
	f.has("* reviewer")
	// Once read, the agents are not asked for again.
	f.advance(2100e6)
	if got := len(f.link.CallsTo("agent.definitions.list")); got != 1 {
		t.Fatalf("agent.definitions.list asked %d times, want 1", got)
	}
}

// The holder of `sxh agents` is looked up alone when the view leaves:
// session.overview {session_ids} (feature overview_session_ids).
func TestRemoveHubHolderAsksForItsSessionOnly(t *testing.T) {
	f := hubFixture(t)
	f.route(router{"session.overview": func(p map[string]any) (any, error) {
		ids, _ := p["session_ids"].([]string)
		if len(ids) != 1 || ids[0] != "ses-h" {
			t.Errorf("session.overview params %v, want session_ids [ses-h]", p)
		}
		return map[string]any{"sessions": []map[string]any{{"session_id": "ses-h", "hub_holder": true}}}, nil
	}, "session.delete": okv(map[string]any{"deleted": true}), "session.archive": okv(map[string]any{"id": "ses-h", "status": "ARCHIVED"})})
	if !RemoveHubHolder(context.Background(), f.link, "ses-h") {
		t.Fatal("the unused holder was not removed")
	}
}

// SweepHubHoldersOf works on the overview the launch read.
func TestSweepHubHoldersOfUsesTheGivenOverview(t *testing.T) {
	f := hubFixture(t)
	f.route(router{"session.delete": okv(map[string]any{"deleted": true}), "session.archive": okv(map[string]any{"id": "x", "status": "ARCHIVED"})})
	rows := []hub.Entry{
		{SessionID: "old", HubHolder: true, CreatedAt: fixedNow.Add(-2 * holderStale)},
		{SessionID: "mine", HubHolder: true, CreatedAt: fixedNow.Add(-2 * holderStale)},
		{SessionID: "new", HubHolder: true, CreatedAt: fixedNow},
		{SessionID: "used", HubHolder: true, CreatedAt: fixedNow.Add(-2 * holderStale), TurnID: "t"},
		{SessionID: "open", HubHolder: true, CreatedAt: fixedNow.Add(-2 * holderStale), AttachedClients: 1},
		{SessionID: "plain", CreatedAt: fixedNow.Add(-2 * holderStale)},
	}
	if n := SweepHubHoldersOf(context.Background(), f.link, rows, "mine", fixedNow); n != 1 {
		t.Fatalf("swept %d holders, want 1", n)
	}
	if got := len(f.link.CallsTo("session.overview")); got != 0 {
		t.Fatalf("the sweep asked %d overviews, want 0", got)
	}
}
