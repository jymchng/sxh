package agents

import (
	"testing"
	"time"
)

func TestBuildOverviewAggregatesTrees(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	facts := []Facts{
		{SessionID: "root", Kind: "primary", SessionStatus: "IDLE", TurnStatus: "COMPLETED", UpdatedAt: t0,
			Usage: &Usage{InputTokens: 10}},
		{SessionID: "kid1", Kind: "subagent", ParentSessionID: "root", SessionStatus: "ACTIVE", ActiveTurn: true,
			TurnStatus: "WAITING_FOR_APPROVAL", PendingApprovals: 1, ApprovalTool: "execute_shell", UpdatedAt: t0.Add(time.Minute),
			Usage: &Usage{InputTokens: 5}},
		{SessionID: "kid2", Kind: "subagent", ParentSessionID: "root", SessionStatus: "ACTIVE", ActiveTurn: true,
			TurnStatus: "RUNNING", LiveActivity: "running read_file", UpdatedAt: t0.Add(2 * time.Minute)},
		{SessionID: "grand", Kind: "subagent", ParentSessionID: "kid2", SessionStatus: "IDLE", TurnStatus: "FAILED",
			UpdatedAt: t0, Usage: &Usage{OutputTokens: 2}},
		{SessionID: "lone", Kind: "primary", SessionStatus: "IDLE", QueuedTurns: 1, UpdatedAt: t0.Add(-time.Hour)},
		{SessionID: "fork", Kind: "fork", ParentSessionID: "root", SessionStatus: "ARCHIVED", UpdatedAt: t0},
	}
	out := BuildOverview(facts)
	by := map[string]OverviewEntry{}
	for _, e := range out {
		by[e.SessionID] = e
	}
	if len(out) != len(facts) || out[0].SessionID != "kid2" {
		t.Fatalf("order: %v", out)
	}
	r := by["root"]
	// Counts cover the whole subagent subtree (kid1, kid2, grand).
	if r.Children != 3 || r.ChildrenRunning != 2 || r.ChildrenNeedInput != 1 || r.Status != OverviewIdle ||
		r.SubtreeUsage == nil || r.SubtreeUsage.InputTokens != 15 || r.SubtreeUsage.OutputTokens != 2 {
		t.Fatalf("root %+v", r)
	}
	if k := by["kid1"]; k.Status != OverviewNeedsInput || !k.NeedsInput || k.RootSessionID != "root" || k.Depth != 1 ||
		k.Activity != "waiting for approval: execute_shell" {
		t.Fatalf("kid1 %+v", k)
	}
	if g := by["grand"]; g.Depth != 2 || g.RootSessionID != "root" || g.Status != OverviewFailed {
		t.Fatalf("grand %+v", g)
	}
	if l := by["lone"]; l.Status != OverviewQueued || l.Usage != nil || l.SubtreeUsage != nil {
		t.Fatalf("lone %+v", l)
	}
	// A fork is its own root: lineage through forks is not a subagent tree.
	if f := by["fork"]; f.RootSessionID != "fork" || f.Depth != 0 || f.Status != OverviewArchived {
		t.Fatalf("fork %+v", f)
	}
}
