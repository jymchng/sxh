package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// CMD-24 / OWN-118 (Claude Code 2.1.337 `_na`, `Q`): /list-agents and
// ListAgents list a team's members under "Teammates", not under
// "Subagents". session.peers marks them (feature peers_teammate):
// `teammate`, the name SendMessage takes in `teammate_name`, and status
// `idle` between turns.
func TestSessionPeersMarksTeammates(t *testing.T) {
	h := start(t, teamsOn)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "Look around", "MATEGO inspect the repo")), text("spawned"),
		}},
		{Name: "list", Match: "^list$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "l1", Name: "ListAgents", Args: []byte(`{}`)}), text("listed"),
		}},
		{Name: "mate", Match: `^<teammate-message teammate_id="team-lead"`, Steps: []fake.ScriptStep{text("mate report")}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	h.eventually("idle notification", func() bool {
		for _, r := range h.d.Fake().RequestsFor("peer") {
			if strings.Contains(requestText(r), `"type":"idle_notification"`) {
				return true
			}
		}
		return false
	})

	type peer struct {
		SessionID    string `json:"session_id"`
		Status       string `json:"status"`
		Teammate     bool   `json:"teammate"`
		TeammateName string `json:"teammate_name"`
	}
	var peers struct {
		Self     peer   `json:"self"`
		Children []peer `json:"children"`
	}
	h.eventually("the teammate is idle in session.peers", func() bool {
		if err := h.c.Do(h.ctx, "session.peers", map[string]any{"session_id": sid}, &peers); err != nil {
			t.Fatal(err)
		}
		return len(peers.Children) == 1 && peers.Children[0].Status == "idle"
	})
	if c := peers.Children[0]; !c.Teammate || c.TeammateName != "mate" {
		t.Fatalf("teammate peer %+v", c)
	}
	if peers.Self.Teammate || peers.Self.TeammateName != "" {
		t.Fatalf("the lead is marked as a teammate: %+v", peers.Self)
	}
	// The teammate sees itself marked.
	var own struct {
		Self peer `json:"self"`
	}
	if err := h.c.Do(h.ctx, "session.peers", map[string]any{"session_id": peers.Children[0].SessionID}, &own); err != nil {
		t.Fatal(err)
	}
	if !own.Self.Teammate || own.Self.TeammateName != "mate" {
		t.Fatalf("teammate self %+v", own.Self)
	}

	// The model's listing has the teammate under Teammates, by the name
	// SendMessage takes.
	h.eventually("lead is free", func() bool {
		var p struct {
			Self peer `json:"self"`
		}
		return h.c.Do(h.ctx, "session.peers", map[string]any{"session_id": sid}, &p) == nil && p.Self.Status != "running"
	})
	h.waitTurn(sid, h.submit(sid, "list"), "COMPLETED")
	reqs := h.d.Fake().RequestsFor("list")
	got := lastToolResult(reqs[len(reqs)-1])
	if !strings.Contains(got, "\n\nTeammates (1):\n  mate  ·  general-purpose  ·  idle  ·  started ") || strings.Contains(got, "Subagents (") {
		t.Fatalf("ListAgents result:\n%s", got)
	}
}
