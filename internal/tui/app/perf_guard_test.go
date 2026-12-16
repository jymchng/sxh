package app

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// TestContextRefreshOncePerTurnEnd (PERF-WIRE-06): session.context is
// read once after a turn that recorded usage ends, not after each model
// call, and not at all after a turn that recorded none.
func TestContextRefreshOncePerTurnEnd(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.context", map[string]any{"level": "ok", "percent_left": 90, "auto_compact": true, "enforced": true})
	}, "context")
	base := len(f.link.CallsTo("session.context"))
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
	for i := 0; i < 4; i++ {
		f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna", "input_tokens": 1000 * (i + 1)}))
		f.advance(contextRefreshDebounce)
	}
	if n := len(f.link.CallsTo("session.context")) - base; n != 0 {
		t.Fatalf("read %d times while the turn ran", n)
	}
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna", "input_tokens": 5000}))
	f.advance(contextRefreshDebounce)
	f.advance(contextRefreshDebounce)
	if n := len(f.link.CallsTo("session.context")) - base; n != 1 {
		t.Fatalf("read %d times after the turn ended, want 1", n)
	}
	// A turn with no usage changes nothing.
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t2"}))
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "t2"}))
	f.advance(contextRefreshDebounce)
	if n := len(f.link.CallsTo("session.context")) - base; n != 1 {
		t.Fatalf("read %d times after a turn without usage, want 1", n)
	}
}

// bells counts the terminal bells a command would write.
func bells(cmd tea.Cmd) int {
	if cmd == nil {
		return 0
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		n := 0
		for _, c := range msg {
			n += bells(c)
		}
		return n
	case tea.RawMsg:
		return strings.Count(fmt.Sprint(msg.Msg), "\a")
	}
	return 0
}

// TestPushNotifyIncremental (PERF-TUI-01, PUSH-04..06): a
// PushNotification result rings once when it arrives live, results in
// the history at attach never ring, a reload rings nothing again, and
// the per-message hook does no work while the item list is unchanged.
func TestPushNotifyIncremental(t *testing.T) {
	pushCall := func(id, turn string, seq int64, call string) *state.Item {
		return item(id, turn, state.ItemToolCall, seq, map[string]any{"call_id": call, "name": "PushNotification", "arguments": map[string]any{"message": "build done"}})
	}
	pushResult := func(id, turn string, seq int64, call string) *state.Item {
		return item(id, turn, state.ItemToolResult, seq, map[string]any{"call_id": call, "output": "Terminal notification sent. Mobile push not sent (no ntfy topic)."})
	}
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Snap.Items = []state.Item{*pushCall("h1", "t0", 1, "old"), *pushResult("h2", "t0", 2, "old")}
	}, "push")
	f.m.o.TurnNotify = term.NotifyBell
	ring := 0
	send := func(msg tea.Msg) {
		t.Helper()
		_, cmd := f.m.Update(msg)
		ring += bells(cmd)
	}
	send(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if ring != 0 {
		t.Fatalf("the history rang %d times", ring)
	}
	created := func(it *state.Item) state.Event {
		ev := f.ev("message.created", map[string]any{"item_id": it.ID, "turn_id": it.TurnID, "type": it.Type})
		ev.Item = it
		return ev
	}
	send(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{f.ev("turn.started", map[string]any{"turn_id": "t1"}), created(pushCall("l1", "t1", 3, "new"))}})
	send(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{created(pushResult("l2", "t1", 4, "new"))}})
	if ring != 1 {
		t.Fatalf("live result rang %d times, want 1", ring)
	}
	for i := 0; i < 5; i++ {
		send(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{f.link.Ephemeral("message.delta", map[string]any{"turn_id": "t1", "delta": "tok "})}})
	}
	// The call and its result in one batch ring once too.
	send(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{created(pushCall("l3", "t1", 5, "both")), created(pushResult("l4", "t1", 6, "both"))}})
	if ring != 2 {
		t.Fatalf("after the second call: %d rings, want 2", ring)
	}
	// A reload of the same session rings nothing again.
	snap := f.link.Snap
	snap.Items = append(snap.Items, *pushCall("l1", "t1", 3, "new"), *pushResult("l2", "t1", 4, "new"), *pushCall("l3", "t1", 5, "both"), *pushResult("l4", "t1", 6, "both"))
	ch := f.m.s.Load(snap)
	f.m.tr.Sync(f.m.s, ch)
	send(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if ring != 2 {
		t.Fatalf("the reload rang: %d rings", ring)
	}
	// Nothing changed: the update hook decodes nothing.
	st := feature[pushState](f.m, "push")
	if !st.upToDate(f.m.s.ID(), f.m.s.Items()) {
		t.Fatal("the push scan is not up to date after the reload")
	}
}
