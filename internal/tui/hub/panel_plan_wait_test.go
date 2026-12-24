package hub

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// A teammate whose plan waits for the lead's answer neither folds nor
// leaves the panel (Claude Code 2.1.337, Kdt).
func TestPanelIdleKeepsAwaitingPlan(t *testing.T) {
	idle := func(id string) *state.Subagent {
		return &state.Subagent{ChildID: id, Name: id, Teammate: true, Status: state.AgentIdle, EndedAt: time.Unix(100, 0)}
	}
	rows := []*state.Subagent{idle("a"), idle("b"), idle("c"), idle("d"), idle("e")}
	if n := Foldable(rows, ""); n != 5 {
		t.Fatalf("foldable = %d, want 5: the fixture is not idle", n)
	}
	rows[4].AwaitingPlan = true
	if n := Foldable(rows, ""); n != 4 {
		t.Errorf("foldable with a waiting plan = %d, want 4", n)
	}
	out := FoldIdle(rows, "", false)
	if len(out) != 5 || !IsFold(out[3]) || out[4].ChildID != "e" {
		t.Errorf("rows = %d, the waiting teammate must keep its row", len(out))
	}
}
