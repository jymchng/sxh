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
