package dialogs

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// /list-agents with a team (Claude Code 2.1.337 `_na`: `Te` Subagents,
// `Pe` Teammates, `Le` other sessions, in that order): the team's
// members are under "Teammates (N):", by their names on the team, with
// `idle` between turns; they are not subagents.
func TestListAgentsTextTeammates(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	r := &PeersResult{
		Self: &Peer{SessionID: "ses-1", Addr: "main"},
		Children: []Peer{
			{SessionID: "ses-m1", Name: "Look around", Status: "idle", Teammate: true, TeammateName: "mate", SubagentType: "general-purpose", CreatedAt: now.Add(-5 * time.Minute)},
			{SessionID: "ses-c1", Addr: "looker", Status: "running", SubagentType: "Explore", CreatedAt: now.Add(-21 * time.Second)},
			{SessionID: "ses-m2", Name: "Write it", Status: "running", Teammate: true, TeammateName: "writer", CreatedAt: now.Add(-2 * time.Hour)},
			{SessionID: "ses-m3", Teammate: true},
		},
		Peers: []Peer{{SessionID: "ses-o", Addr: "other-one", Workspace: "/src/calc", Status: "completed", CreatedAt: now.Add(-34 * time.Second)}},
	}
	want := strings.Join([]string{
		"This session: main (the name other sessions use to message it)",
		"",
		"Subagents (1):",
		"  [running]  ·  looker  ·  Explore  ·  started 21s ago",
		"",
		"Teammates (3):",
		"  [idle]  ·  mate  ·  general-purpose  ·  started 5m ago",
		"  [running]  ·  writer  ·  started 2h ago",
		"  [in-process]  ·  (unnamed)",
		"",
		"Other sxh sessions (1):",
		"  [idle]  ·  other-one  ·  /src/calc  ·  started 34s ago",
	}, "\n")
	if got := ListAgentsText(r, now); got != want {
		t.Fatalf("listing:\n%s\nwant:\n%s", got, want)
	}

	// Teammates alone, and a teammate's own listing: its fellow
	// teammates, with the lead among the other sessions.
	got := ListAgentsText(&PeersResult{Self: &Peer{SessionID: "ses-1", Addr: "main"}, Children: r.Children[:1]}, now)
	if got != "This session: main (the name other sessions use to message it)\n\nTeammates (1):\n  [idle]  ·  mate  ·  general-purpose  ·  started 5m ago" {
		t.Fatalf("teammates alone:\n%s", got)
	}
	got = ListAgentsText(&PeersResult{
		Self:   &Peer{SessionID: "ses-m1", Teammate: true, TeammateName: "mate"},
		Parent: &Peer{SessionID: "ses-1", Addr: "main", Workspace: "/src/calc", Status: "running"},
		Tree:   []Peer{{SessionID: "ses-m2", Status: "running", Teammate: true, TeammateName: "writer"}},
	}, now)
	if !strings.HasSuffix(got, "\n\nTeammates (1):\n  [running]  ·  writer\n\nOther sxh sessions (1):\n  [running]  ·  main  ·  /src/calc") {
		t.Fatalf("a teammate's listing:\n%s", got)
	}
	// The lead is the team file's row (Claude Code 2.1.337 `Q`, `Pe`:
	// `[roster]`, `joined … ago`), after the teammates.
	got = ListAgentsText(&PeersResult{
		Self:   &Peer{SessionID: "ses-m1", Teammate: true, TeammateName: "mate"},
		Parent: &Peer{SessionID: "ses-1", Addr: "main", Workspace: "/src/calc", Status: "running", TeamLead: true, TeammateName: "team-lead", JoinedAt: now.Add(-5 * time.Minute), CreatedAt: now.Add(-time.Hour)},
		Tree:   []Peer{{SessionID: "ses-m2", Status: "running", Teammate: true, TeammateName: "writer"}},
	}, now)
	if !strings.HasSuffix(got, "\n\nTeammates (2):\n  [running]  ·  writer\n  [roster]  ·  team-lead  ·  team-lead  ·  joined 5m ago") {
		t.Fatalf("a teammate's listing with its lead:\n%s", got)
	}
	got = ListAgentsText(&PeersResult{
		Self:   &Peer{SessionID: "ses-m1", Teammate: true, TeammateName: "mate"},
		Parent: &Peer{SessionID: "ses-1", TeamLead: true, JoinedAt: now.Add(time.Minute)},
	}, now)
	if !strings.HasSuffix(got, "\n\nTeammates (1):\n  [roster]  ·  team-lead  ·  team-lead") {
		t.Fatalf("a lead that joined in the future:\n%s", got)
	}

	// Claude Code prints 100 teammates and counts the rest.
	var many []Peer
	for i := 0; i < 102; i++ {
		many = append(many, Peer{SessionID: fmt.Sprintf("ses-%d", i), Status: "idle", Teammate: true, TeammateName: fmt.Sprintf("m%d", i)})
	}
	got = ListAgentsText(&PeersResult{Children: many}, now)
	if !strings.HasPrefix(got, "Teammates (102):\n  [idle]  ·  m0\n") || !strings.HasSuffix(got, "\n  [idle]  ·  m99\n  (… 2 more not shown)") {
		t.Fatalf("many teammates:\n%s", got)
	}
}
