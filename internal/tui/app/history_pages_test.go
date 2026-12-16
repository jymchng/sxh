package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// historyFixture is a session of n prompt/reply pairs attached with a
// tail of tail items (PERF-HIST-05): the link pages the rest.
func historyFixture(t *testing.T, n, tail int) (*fixture, []state.Item) {
	t.Helper()
	var items []state.Item
	seq := int64(0)
	for i := 0; i < n; i++ {
		turn := fmt.Sprintf("t%03d", i)
		seq++
		items = append(items, *item(fmt.Sprintf("u%03d", i), turn, state.ItemUser, seq, map[string]any{"text": fmt.Sprintf("prompt %03d", i)}))
		seq++
		items = append(items, *item(fmt.Sprintf("a%03d", i), turn, state.ItemAssistant, seq, map[string]any{"text": fmt.Sprintf("reply %03d", i)}))
	}
	f := newFixtureWith(t, fixtureOpts{opts: func(o *Options) {
		link := o.Link.(*scriptLink)
		link.Snap.Items = items
		link.Tail = tail
		snap, err := link.AttachTail(context.Background(), "ses-1", o.Role, 0)
		if err != nil {
			t.Fatal(err)
		}
		o.Snapshot = snap
	}})
	return f, items
}

// PERF-HIST-05, PERF-TUI-19: the attach holds the tail; going to the
// top pages the older items in, one request at a time, until the first
// prompt is on screen; a page changes nothing on screen by itself.
func TestHistoryPagesInAtTheTop(t *testing.T) {
	f, items := historyFixture(t, 300, 40)
	if got := len(f.m.s.Items()); got != 40 || !f.m.s.HasOlder() {
		t.Fatalf("attach loaded %d items (older %v), want the 40-item tail", got, f.m.s.HasOlder())
	}
	if n := len(f.link.CallsTo("conversation.list")); n != 0 {
		t.Fatalf("conversation.list at attach = %d, want 0 (the bottom is on screen)", n)
	}
	f.key("ctrl+home")
	if got := len(f.m.s.Items()); got != len(items) || f.m.s.HasOlder() {
		t.Fatalf("after the jump to the top: %d items loaded (older %v), want %d", got, f.m.s.HasOlder(), len(items))
	}
	if !strings.Contains(f.screen(), "prompt 000") {
		t.Fatalf("the top of the session is not on screen:\n%s", f.screen())
	}
	calls := len(f.link.CallsTo("conversation.list"))
	if want := (len(items) - 40 + historyPageAll - 1) / historyPageAll; calls != want {
		t.Fatalf("conversation.list calls = %d, want %d", calls, want)
	}
	// Loaded: no further request.
	f.key("ctrl+home")
	if n := len(f.link.CallsTo("conversation.list")); n != calls {
		t.Fatalf("a loaded session asked again (%d calls)", n-calls)
	}
}

// Scrolling up near the first loaded row asks for the previous page
// without a visible jump: after every key the screen is the one a
// fully loaded session shows.
func TestHistoryPageKeepsTheScreen(t *testing.T) {
	paged, _ := historyFixture(t, 300, 40)
	full, _ := historyFixture(t, 300, 0)
	if full.m.s.HasOlder() {
		t.Fatal("the reference session is paged")
	}
	for i := 0; i < 400 && paged.m.s.HasOlder(); i++ {
		paged.key("pgup")
		full.key("pgup")
		if a, b := paged.screen(), full.screen(); a != b {
			t.Fatalf("pgup %d: the paged screen differs from the full one\npaged:\n%s\nfull:\n%s", i+1, a, b)
		}
	}
	if paged.m.s.HasOlder() {
		t.Fatal("scrolling up never loaded the whole session")
	}
	if n := len(paged.link.CallsTo("conversation.list")); n < 2 {
		t.Fatalf("conversation.list calls = %d, want pages of %d", n, historyPage)
	}
}

// A whole-history feature waits for the pages: /export's default name
// is the session's first prompt.
func TestWhenHistoryRunsAfterThePages(t *testing.T) {
	f, items := historyFixture(t, 300, 40)
	ran := 0
	f.run(f.m.whenHistory(func(m *Model) tea.Cmd {
		ran++
		if len(m.s.Items()) != len(items) {
			t.Errorf("ran with %d items, want %d", len(m.s.Items()), len(items))
		}
		return nil
	}), 0)
	if ran != 1 {
		t.Fatalf("waiter ran %d times, want 1", ran)
	}
}

// A page of older history is history: a PushNotification result in it
// does not ring (PUSH-04..06 with PERF-HIST-05).
func TestHistoryPageDoesNotRing(t *testing.T) {
	pushCall := item("h1", "t0", state.ItemToolCall, 1, map[string]any{"call_id": "old", "name": "PushNotification", "arguments": map[string]any{"message": "build done"}})
	pushResult := item("h2", "t0", state.ItemToolResult, 2, map[string]any{"call_id": "old", "output": "Terminal notification sent."})
	// A call in the tail whose result is older is impossible; a call in
	// the page whose result is in the tail is not (the result's seq is
	// later): h3's result h-last is in the tail.
	lateCall := item("h3", "t0", state.ItemToolCall, 3, map[string]any{"call_id": "late", "name": "PushNotification", "arguments": map[string]any{"message": "x"}})
	items := []state.Item{*pushCall, *pushResult, *lateCall}
	for i := int64(4); i < 100; i++ {
		items = append(items, *item(fmt.Sprintf("r%03d", i), "t0", state.ItemAssistant, i, map[string]any{"text": fmt.Sprintf("reply %d", i)}))
	}
	items = append(items, *item("h4", "t0", state.ItemToolResult, 100, map[string]any{"call_id": "late", "output": "Terminal notification sent."}))
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {}, "push")
	f.m.o.TurnNotify = term.NotifyBell
	f.link.Snap.Items = items
	f.link.Tail = 10
	snap, err := f.link.AttachTail(context.Background(), "ses-1", f.m.o.Role, 0)
	if err != nil || !snap.HasMore {
		t.Fatalf("tail attach: %v (more %v)", err, snap.HasMore)
	}
	f.m.tr.Sync(f.m.s, f.m.s.Load(snap))
	ring := 0
	var drive func(cmd tea.Cmd, depth int)
	drive = func(cmd tea.Cmd, depth int) {
		if cmd == nil || depth > 8 {
			return
		}
		ring += bells(cmd)
		switch msg := cmd().(type) {
		case nil:
		case tea.BatchMsg:
			for _, c := range msg {
				drive(c, depth+1)
			}
		case historyPageMsg:
			_, next := f.m.Update(msg)
			drive(next, depth+1)
		}
	}
	_, cmd := f.m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	ring += bells(cmd)
	drive(f.m.whenHistory(func(*Model) tea.Cmd { return nil }), 0)
	if f.m.s.HasOlder() {
		t.Fatal("the history was not loaded")
	}
	_, cmd = f.m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	ring += bells(cmd)
	if ring != 0 {
		t.Fatalf("history paged in rang %d times", ring)
	}
}
