package application

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/messaging"
)

// The ListAgents listing in Claude Code 2.1.354's words (capture
// cc-2.1.354/subagent-results/list-agents.txt).
func TestListAgentsText(t *testing.T) {
	now := time.Now()
	at := func(d time.Duration) time.Time { return now.Add(-d) }
	ref := func(id string) string { return " [" + messaging.Ref(id) + "]" }
	self := Peer{SessionID: "ses_a", Handle: "main"}
	head := "This session is main" + ref("ses_a") + " — the name other sessions use to message it (it is not listed below; a message to it would be a message to yourself).\n\n"
	got := listAgentsText(&Peers{Self: self,
		Children: []Peer{{SessionID: "ses_k", Handle: "looker", Status: "running", CreatedAt: at(21 * time.Second)}, {SessionID: "ses_l", Status: "completed", SubagentType: "Explore", CreatedAt: at(5 * time.Minute)}},
		Peers:    []Peer{{SessionID: "ses_o", Handle: "other-one", Relation: messaging.RelationOther, Status: "completed", CreatedAt: at(3 * time.Hour)}},
	}, nil, false, nil, now)
	want := head + "Subagents (2):\n  ses_l  ·  Explore  ·  completed  ·  started 5m ago\n  looker" + ref("ses_k") + "  ·  general-purpose  ·  running  ·  started 21s ago\n\n" +
		"Peer sessions (1):\n  other-one" + ref("ses_o") + "  ·  interactive  ·  idle  ·  started 3h ago"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := listAgentsText(&Peers{Self: self}, nil, false, nil, now); got != head+"No reachable agents — no other sxh session is running on this machine right now (peer messaging itself is available; a session appears here once it is started)." {
		t.Errorf("nobody: %s", got)
	}
	// A subagent reads its parent among the sessions it can message.
	if got := listAgentsText(&Peers{Self: self, Parent: &Peer{SessionID: "ses_p", Handle: "lead", Relation: messaging.RelationParent, Status: "running"}}, nil, false, nil, now); !strings.HasSuffix(got, "Peer sessions (1):\n  lead"+ref("ses_p")+"  ·  parent  ·  running") {
		t.Errorf("parent: %s", got)
	}
	// Pages.
	var many []Peer
	for i := range listAgentsOthersMax + 2 {
		many = append(many, Peer{SessionID: fmt.Sprintf("ses_%03d", i), Relation: messaging.RelationOther, Status: "idle"})
	}
	shown := map[string]bool{}
	first := listAgentsText(&Peers{Self: self, Peers: many}, nil, false, func(p []Peer) string {
		for _, e := range p {
			shown[e.SessionID] = true
		}
		return "c1"
	}, now)
	if !strings.HasSuffix(first, "\n\n(… 2 more not shown — call again with cursor=\"c1\" for the next page)") {
		t.Errorf("first page: %s", first)
	}
	if second := listAgentsText(&Peers{Self: self, Peers: many}, shown, true, nil, now); !strings.Contains(second, "Peer sessions (2):\n  ses_050  ·") {
		t.Errorf("second page: %s", second)
	}
	for _, e := range many {
		shown[e.SessionID] = true
	}
	if last := listAgentsText(&Peers{Self: self, Peers: many}, shown, true, nil, now); !strings.HasSuffix(last, "call again with no cursor to list them from the start)") {
		t.Errorf("past the end: %s", last)
	}
}

// OWN-118 (Claude Code 2.1.337 `ye`): a team's members are under
// "Teammates", between Subagents and Peer sessions, by the name
// SendMessage takes; a teammate's listing has its fellow teammates
// there and the lead under Peer sessions.
func TestListAgentsTeammates(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	self := Peer{SessionID: "ses_self", Handle: "lead"}
	ref := func(id string) string { return " [" + messaging.Ref(id) + "]" }
	got := listAgentsText(&Peers{Self: self,
		Children: []Peer{
			{SessionID: "ses_m2", Handle: "second", Status: "running", Teammate: true, TeammateName: "writer", CreatedAt: now.Add(-5 * time.Second)},
			{SessionID: "ses_a", Handle: "looker", Status: "running", SubagentType: "Explore", CreatedAt: now.Add(-21 * time.Second)},
			{SessionID: "ses_m1", Handle: "first", Status: "idle", Teammate: true, TeammateName: "mate", SubagentType: "general-purpose", CreatedAt: now.Add(-3 * time.Minute)},
		},
		Peers: []Peer{{SessionID: "ses_o", Handle: "other-one", Relation: messaging.RelationOther, Status: "completed", CreatedAt: now.Add(-34 * time.Second)}},
	}, nil, false, nil, now)
	want := "This session is lead" + ref("ses_self") + " — the name other sessions use to message it (it is not listed below; a message to it would be a message to yourself).\n\n" +
		"Subagents (1):\n  looker" + ref("ses_a") + "  ·  Explore  ·  running  ·  started 21s ago\n\n" +
		"Teammates (2):\n  mate  ·  general-purpose  ·  idle  ·  started 3m ago\n  writer  ·  running  ·  started 5s ago\n\n" +
		"Peer sessions (1):\n  other-one" + ref("ses_o") + "  ·  interactive  ·  idle  ·  started 34s ago"
	if got != want {
		t.Fatalf("listing:\n%s\nwant:\n%s", got, want)
	}
	// Teammates alone: no "No reachable agents".
	got = listAgentsText(&Peers{Self: self, Children: []Peer{{SessionID: "ses_m1", Status: "idle", Teammate: true, TeammateName: "mate"}}}, nil, false, nil, now)
	if !strings.HasSuffix(got, "\n\nTeammates (1):\n  mate  ·  idle") {
		t.Fatalf("teammates alone:\n%s", got)
	}
	// A teammate's own listing.
	got = listAgentsText(&Peers{Self: Peer{SessionID: "ses_m1", Teammate: true, TeammateName: "mate"},
		Parent: &Peer{SessionID: "ses_self", Handle: "lead", Relation: messaging.RelationParent, Status: "running"},
		Tree:   []Peer{{SessionID: "ses_m2", Relation: messaging.RelationTree, Status: "running", Teammate: true, TeammateName: "writer"}},
	}, nil, false, nil, now)
	if !strings.HasSuffix(got, "\n\nTeammates (1):\n  writer  ·  running\n\nPeer sessions (1):\n  lead"+ref("ses_self")+"  ·  parent  ·  running") {
		t.Fatalf("a teammate's listing:\n%s", got)
	}
	// Its lead is the team file's row (Claude Code 2.1.337 `Q`, `ye`:
	// backend "roster", `joined … ago`), not a peer session.
	joined := now.Add(-5 * time.Minute)
	got = listAgentsText(&Peers{Self: Peer{SessionID: "ses_m1", Teammate: true, TeammateName: "mate"},
		Parent: &Peer{SessionID: "ses_self", Handle: "lead", Relation: messaging.RelationParent, Status: "running", TeamLead: true, TeammateName: "team-lead", JoinedAt: &joined, CreatedAt: now.Add(-time.Hour)},
		Tree:   []Peer{{SessionID: "ses_m2", Relation: messaging.RelationTree, Status: "running", Teammate: true, TeammateName: "writer"}},
	}, nil, false, nil, now)
	if !strings.HasSuffix(got, "\n\nTeammates (2):\n  writer  ·  running\n  team-lead  ·  team-lead  ·  roster  ·  joined 5m ago") {
		t.Fatalf("a teammate's listing with its lead:\n%s", got)
	}
	// A joinedAt in the future or over ten years old is not printed.
	future := now.Add(time.Minute)
	got = listAgentsText(&Peers{Self: Peer{SessionID: "ses_m1", Teammate: true, TeammateName: "mate"},
		Parent: &Peer{SessionID: "ses_self", Relation: messaging.RelationParent, TeamLead: true, TeammateName: "team-lead", JoinedAt: &future},
	}, nil, false, nil, now)
	if !strings.HasSuffix(got, "\n\nTeammates (1):\n  team-lead  ·  team-lead  ·  roster") {
		t.Fatalf("a lead that joined in the future:\n%s", got)
	}
	// More than 100 teammates.
	var many []Peer
	for i := 0; i < 103; i++ {
		many = append(many, Peer{SessionID: fmt.Sprintf("ses_%03d", i), Status: "idle", Teammate: true, TeammateName: fmt.Sprintf("m%d", i), CreatedAt: now.Add(time.Duration(i-200) * time.Second)})
	}
	got = listAgentsText(&Peers{Self: self, Children: many}, nil, false, nil, now)
	if !strings.Contains(got, "Teammates (103):\n  m0  ·  idle") || !strings.HasSuffix(got, "\n  m99  ·  idle  ·  started 1m ago\n  (… 3 more not shown)") {
		t.Fatalf("many teammates:\n%s", got[len(got)-200:])
	}
}
