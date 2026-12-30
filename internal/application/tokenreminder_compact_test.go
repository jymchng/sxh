package application

import (
	"context"
	"encoding/json"
	"testing"
)

// The countdown of the tokens left goes on over a compaction: what the
// compaction removed still counts (Claude Code 2.1.358, live, probe f2
// of 2026-12-30: 168010 used, a compaction, 168120 after a call of 110,
// 336020 after one of 168010). sxh stood still at 168010, for the
// numbers of the event came to it as json.Number.
func TestTokensLeftOverACompaction(t *testing.T) {
	m := &tokenReminderModule{budgets: map[string]*taskBudget{}, last: map[string]int64{}}
	const budget = 15000000
	step := func(context, used int64) {
		t.Helper()
		m.last["s"] = context
		if got := budget - m.remaining("s", context, budget, false); got != used {
			t.Errorf("after a call of %d: %d used, want %d", context, got, used)
		}
	}
	compacted := func(before string) {
		if err := m.compacted(context.Background(), nil, "s", map[string]any{"tokens_before": json.Number(before)}); err != nil {
			t.Fatal(err)
		}
	}
	m.remaining("s", 0, budget, true)
	step(168010, 168010)
	compacted("168037")
	step(110, 168120)
	step(168010, 336020)
	// No call seen since the daemon started: the event's own size.
	delete(m.last, "s")
	compacted("168037")
	step(110, 336157)
}
