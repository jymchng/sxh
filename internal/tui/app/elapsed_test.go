package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// ARCH-11: elapsed values come from daemon timestamps, not from when the
// client first saw the turn. A client attaching to a turn that started
// 41 s ago shows 41 s at once; a second client that first hears of the
// turn 5 s later (a turn.started event carrying started_at) shows the
// same 46 s as the first at that moment. Past events reach a late client
// in a replay batch, which never feeds the clock-skew estimate.
func TestElapsedFromDaemonTimestamps(t *testing.T) {
	started := fixedNow.Add(-41 * time.Second)
	live := state.Turn{ID: "live", SessionID: "ses-1", Input: "long job",
		Status: state.TurnRunning, StartedAt: &started, CreatedAt: started, UpdatedAt: started}
	snap := bigSnapshot(8)
	withLive := snap
	withLive.Turns = append(append([]state.Turn(nil), snap.Turns...), live)
	withLive.Session.CurrentTurnID = "live"

	a, _ := perfModel(t, withLive)
	if row := a.spinnerRow(120); !strings.Contains(row, "(41s") {
		t.Fatalf("attaching client: spinner %q, want 41s from started_at", row)
	}

	b, link := perfModel(t, snap)
	for _, m := range []*Model{a, b} {
		m.clock.(*anim.FakeClock).Advance(5 * time.Second)
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	}
	ev := link.Event("turn.started", map[string]any{"turn_id": "live"})
	ev.Turn = &live
	ev.OccurredAt = started
	ev.Received = fixedNow.Add(5 * time.Second)
	b.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{ev}, Replay: true})
	ra, rb := a.spinnerRow(120), b.spinnerRow(120)
	if !strings.Contains(ra, "(46s") || !strings.Contains(rb, "(46s") {
		t.Fatalf("two clients disagree: %q vs %q (want 46s)", ra, rb)
	}
}
