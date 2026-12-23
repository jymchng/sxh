package app

import (
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// TestContextRefreshDebouncedPerModelCall (PERF-WIRE-06): as in Claude
// Code the context level is read again after each model call inside a
// turn, but a burst of usage events within the debounce makes one
// session.context read, and a turn that recorded no usage reads nothing.
func TestContextRefreshDebouncedPerModelCall(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.context", map[string]any{"level": "ok", "percent_left": 90, "auto_compact": true, "enforced": true})
	}, "context")
	base := len(f.link.CallsTo("session.context"))
	reads := func() int { return len(f.link.CallsTo("session.context")) - base }
	usage := func(turn string, tokens int) {
		f.emit(f.ev("usage.recorded", map[string]any{"turn_id": turn, "provider": "gateway", "model": "gpt-6-luna", "input_tokens": tokens}))
	}
	// Four model calls spaced beyond the debounce: four reads, while the
	// turn runs.
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
	for i := 0; i < 4; i++ {
		usage("t1", 1000*(i+1))
		if n := reads(); n != i {
			t.Fatalf("model call %d: read %d times before the debounce, want %d", i+1, n, i)
		}
		f.advance(contextRefreshDebounce)
		if n := reads(); n != i+1 {
			t.Fatalf("model call %d: read %d times, want %d", i+1, n, i+1)
		}
	}
	// A burst within the debounce (usage, a compaction, the turn's end):
	// one read.
	usage("t1", 5000)
	f.emit(f.ev("session.compacted", map[string]any{}))
	usage("t1", 6000)
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.advance(contextRefreshDebounce)
	f.advance(contextRefreshDebounce)
	if n := reads(); n != 5 {
		t.Fatalf("read %d times after a burst, want 5", n)
	}
	// A turn with no usage reads nothing.
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t2"}))
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "t2"}))
	f.advance(contextRefreshDebounce)
	if n := reads(); n != 5 {
		t.Fatalf("read %d times after a turn without usage, want 5", n)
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

// hookBench is a model over a session of n items with a turn running
// and one streamed delta applied, as the hooks see it while streaming.
func hookBench(t *testing.T, n int) (*Model, daemonlink.EventsMsg) {
	t.Helper()
	m, link := perfModel(t, bigSnapshot(n))
	now := fixedNow
	ev := link.Event("turn.started", map[string]any{"turn_id": "live"})
	ev.Turn = &state.Turn{ID: "live", SessionID: "ses-1", Input: "go", Status: state.TurnRunning, StartedAt: &now, CreatedAt: now}
	m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{ev}})
	if tr := m.s.ActiveTurn(); tr == nil || tr.ID != "live" {
		t.Fatal("the live turn did not start")
	}
	delta := daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
		link.Ephemeral("message.delta", map[string]any{"turn_id": "live", "delta": "tok "})}}
	m.Update(delta)
	m.View()
	return m, delta
}

// hookBenchIdle is hookBench with no turn running (the session ended its
// last turn): ActiveTurn has no current turn to start from.
func hookBenchIdle(t *testing.T, n int) (*Model, daemonlink.EventsMsg) {
	t.Helper()
	m, link := perfModel(t, bigSnapshot(n))
	if m.s.ActiveTurn() != nil {
		t.Fatal("a turn runs in the idle session")
	}
	msg := daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
		link.Ephemeral("usage.estimated", map[string]any{"turn_id": "turn-0", "output_tokens": 1})}}
	m.Update(msg)
	m.View()
	return m, msg
}

// hookBudget is PERF-TUI-15's budget for one call of a hook over a
// 5,000-item session (PRD-01 §3).
const hookBudget = 50 * time.Microsecond

// hookRaceBudget replaces hookBudget in a race build (go test -race, the
// ci job "race detector"), which instruments every map access and
// allocation: app/arm, which reads some forty preferences, capability
// gates and feature states per call, measured 6-11 µs at 5,000 items in
// a plain build and 41-81 µs under -race on the same machine (v0.1.97:
// 8-13 and 53-92 µs, ci 57-73 µs; v0.1.95, before the overhaul: 26-52
// µs and 0.3-1.5 ms), so the plain budget measured the race detector.
// 250 µs is three times the worst race measurement. The growth check
// (cost flat in session length) is the same in both builds.
const hookRaceBudget = 250 * time.Microsecond

// hookLimit is the CPU budget of one hook call in this build.
func hookLimit() time.Duration {
	if raceEnabled {
		return hookRaceBudget
	}
	return hookBudget
}

// hookGrowthFloor: below it a hook's cost is not checked for growth (the
// CPU clock counts microseconds; a scan of the 5,000 items' pointers
// alone takes 15-20 µs).
const hookGrowthFloor = 5 * time.Microsecond

// hookCPU is the least CPU time per call of run over a few rounds: the
// machine's load only ever adds to it.
func hookCPU(run func()) time.Duration {
	const calls, rounds = 200, 7
	best := time.Duration(1<<63 - 1)
	for r := 0; r < rounds; r++ {
		c0 := cpuNow()
		for i := 0; i < calls; i++ {
			run()
		}
		if d := (cpuNow() - c0) / calls; d < best {
			best = d
		}
	}
	return best
}

// TestHookCost (PERF-GUARD-01, PERF-TUI-15): every registered update,
// deadline, frame, event and change hook, and the app's per-message
// steps, cost the same over a 5,000-item session as over a 100-item one,
// with a turn running and idle: no item decode (decoder count), no
// allocation that grows with the session, and no CPU time above the
// budget (50 µs a call, 250 µs in a race build) that grows with it. A
// hook that scans or decodes the session fails here; anything that
// looks at items is a change hook over the changed ids (the change's
// typed events, PERF-TUI-11).
//
// The CPU check takes the least time of several rounds (the machine's
// load only adds to it) at 5,000 items and at 100, back to back: a hook
// fails over the budget, or when its cost at 5,000 items is above 5 µs
// and eight times its cost at 100 (a scan of 5,000 items is fifty times
// a scan of 100; checked to fail on a hook that only walks the item
// pointers: 15-19 µs against 0.15 µs).
func TestHookCost(t *testing.T) {
	for _, idle := range []bool{false, true} {
		bench := hookBench
		name := "running"
		if idle {
			bench, name = hookBenchIdle, "idle"
		}
		t.Run(name, func(t *testing.T) {
			small, sd := bench(t, 100)
			big, bd := bench(t, 5000)
			hookCostCheck(t, small, sd, big, bd)
		})
	}
}

func hookCostCheck(t *testing.T, small *Model, sd daemonlink.EventsMsg, big *Model, bd daemonlink.EventsMsg) {
	lastItem := func(m *Model) state.Change {
		items := m.s.Items()
		id := items[len(items)-1].ID
		return state.Change{Items: []string{id}, Changed: []state.ItemChange{{ID: id, Rev: items[len(items)-1].Rev}}, Stream: true}
	}
	type step struct {
		name string
		run  func(m *Model, d daemonlink.EventsMsg)
	}
	var steps []step
	for i, h := range updateHooks {
		steps = append(steps, step{fmt.Sprintf("update/%d %s", i, hookName(h)), func(m *Model, d daemonlink.EventsMsg) { h(m, d) }})
	}
	for i, h := range deadlineHooks {
		steps = append(steps, step{fmt.Sprintf("deadline/%d %s", i, hookName(h)), func(m *Model, _ daemonlink.EventsMsg) { h(m) }})
	}
	for i, h := range frameHooks {
		steps = append(steps, step{fmt.Sprintf("frame/%d %s", i, hookName(h)), func(m *Model, _ daemonlink.EventsMsg) { h(m) }})
	}
	for i, h := range eventHookList {
		steps = append(steps, step{fmt.Sprintf("event/%d %s", i, hookName(h)), func(m *Model, d daemonlink.EventsMsg) { h(m, d.Events[0]) }})
	}
	for i, h := range changeHooks {
		steps = append(steps, step{fmt.Sprintf("change/%d %s", i, hookName(h)), func(m *Model, _ daemonlink.EventsMsg) { h(m, lastItem(m)) }})
	}
	steps = append(steps,
		step{"app/arm", func(m *Model, _ daemonlink.EventsMsg) { m.arm() }},
		step{"app/afterUpdate", func(m *Model, _ daemonlink.EventsMsg) { m.afterUpdate() }},
		step{"app/syncDialogs", func(m *Model, _ daemonlink.EventsMsg) { m.syncDialogs(state.Change{Stream: true}) }},
		step{"app/busy", func(m *Model, _ daemonlink.EventsMsg) { m.busy() }},
	)
	for _, s := range steps {
		s.run(small, sd) // warm: first-call set-up is not per-message cost
		s.run(big, bd)
		d0 := transcript.DecodeCount()
		as := testing.AllocsPerRun(20, func() { s.run(small, sd) })
		ab := testing.AllocsPerRun(20, func() { s.run(big, bd) })
		if n := transcript.DecodeCount() - d0; n != 0 {
			t.Errorf("%s decoded %d items in 42 calls with nothing changed", s.name, n)
		}
		// A little slack for map growth; a scan of 5,000 items costs
		// thousands of allocations.
		if ab > as+8 {
			t.Errorf("%s: %.0f allocations per call at 5,000 items, %.0f at 100: it grows with the session", s.name, ab, as)
		}
		cs := hookCPU(func() { s.run(small, sd) })
		cb := hookCPU(func() { s.run(big, bd) })
		grows := func() bool { return cb > hookGrowthFloor && cb > 8*max(cs, 250*time.Nanosecond) }
		// The clock counts the whole process, and the rounds of one hook
		// last about 10 ms: a collection of the 5,000-item heap or a busy
		// moment of the machine covers them all. So a cost over the
		// limits is measured on, for up to 2 s, and the least one counts;
		// a hook that scans the session is over them in every round.
		for i := 0; i < 10 && (grows() || cb > hookLimit()); i++ {
			runtime.GC()
			time.Sleep(time.Duration(i) * 40 * time.Millisecond)
			cb = min(cb, hookCPU(func() { s.run(big, bd) }))
		}
		switch {
		case grows():
			t.Errorf("%s: %v CPU per call at 5,000 items, %v at 100: it grows with the session", s.name, cb, cs)
		case cb > hookLimit():
			t.Errorf("%s: %v CPU per call at 5,000 items, budget %v", s.name, cb, hookLimit())
		case testing.Verbose():
			t.Logf("%s: %v CPU per call at 5,000 items, %v at 100", s.name, cb, cs)
		}
	}
}

// Allocation budgets (PERF-GUARD-07, TUI paths): one streamed delta
// (Update and View) into a running turn over a 2,000-item session, and
// one key typed into a 2,000-character draft. The budgets sit a margin
// above what phase 0 measured; a path that starts allocating per item
// or per character of the draft goes far past them.
const (
	allocBudgetDelta = 450
	allocBudgetKey   = 260
)

func TestAllocBudgetStreamDelta(t *testing.T) {
	m, link := perfModel(t, bigSnapshot(2000))
	now := fixedNow
	ev := link.Event("turn.started", map[string]any{"turn_id": "live"})
	ev.Turn = &state.Turn{ID: "live", SessionID: "ses-1", Input: "go", Status: state.TurnRunning, StartedAt: &now, CreatedAt: now}
	m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{ev}})
	m.View()
	i := 0
	delta := func() {
		i++
		d := fmt.Sprintf("token%d ", i)
		if i%40 == 39 {
			d = "\n\n"
		}
		m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
			link.Ephemeral("message.delta", map[string]any{"turn_id": "live", "delta": d})}})
		m.View()
	}
	for k := 0; k < 50; k++ {
		delta()
	}
	if a := testing.AllocsPerRun(100, delta); a > allocBudgetDelta {
		t.Fatalf("one streamed delta allocates %.0f times, budget %d", a, allocBudgetDelta)
	} else {
		t.Logf("one streamed delta: %.0f allocations (budget %d)", a, allocBudgetDelta)
	}
}

func TestAllocBudgetComposerKey(t *testing.T) {
	m, _ := perfModel(t, bigSnapshot(2000))
	var s strings.Builder
	for s.Len() < 2000 {
		s.WriteString("the quick brown fox jumps over the lazy dog ")
		if s.Len()%400 < 45 {
			s.WriteString("\n")
		}
	}
	m.comp.SetValue(s.String()[:2000])
	m.dirty() // changed outside Update: the cached frame is stale
	m.View()
	i := 0
	key := func() {
		i++
		k := tea.KeyPressMsg{Code: 'x', Text: "x"}
		if i%2 == 0 {
			k = tea.KeyPressMsg{Code: tea.KeyBackspace}
		}
		m.Update(k)
		m.View()
	}
	for k := 0; k < 10; k++ {
		key()
	}
	if a := testing.AllocsPerRun(100, key); a > allocBudgetKey {
		t.Fatalf("one key allocates %.0f times, budget %d", a, allocBudgetKey)
	} else {
		t.Logf("one key: %.0f allocations (budget %d)", a, allocBudgetKey)
	}
}

// TestFitScreenMatchesFit (PERF-TUI-03): fitScreen's shortcut gives
// layout.Fit's screen for styled rows with wide, combining and control
// characters and escape sequences of every kind.
func TestFitScreenMatchesFit(t *testing.T) {
	pieces := []string{"a", "bc ", "●", "⎿", "日本", "😀", "e\u0301", "\t", "\x1b[1;38;5;12m", "\x1b[0m", "\x1b]8;;https://x.y\x1b\\", "\x1b]8;;\a",
		"\x1b[", "\x1b]0;t", "\x1b7", "\xff", "\u200b", "🇫🇷", "|"}
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 30000; i++ {
		lines := make([]string, rng.Intn(5))
		for j := range lines {
			var b strings.Builder
			for k := rng.Intn(30); k > 0; k-- {
				b.WriteString(pieces[rng.Intn(len(pieces))])
			}
			lines[j] = b.String()
		}
		w, h := 1+rng.Intn(40), rng.Intn(7)-1
		got, want := fitScreen(lines, w, h), layout.Fit(lines, w, h)
		if !slices.Equal(got, want) {
			t.Fatalf("w=%d h=%d %q:\n got %q\nwant %q", w, h, lines, got, want)
		}
	}
}

// TestFrameCacheGuard (PERF-TUI-14; PERF-GUARD-07 and -08 for the frame
// cache): over a 2,000-item session, Views with no Update between them
// draw once and allocate nothing; a stale animation frame leaves the
// frame clean; every other message draws again. The app tests run with
// verifyFrames, so each cached frame here is also compared with a fresh
// draw.
func TestFrameCacheGuard(t *testing.T) {
	if !verifyFrames {
		t.Fatal("the app tests run with verifyFrames on")
	}
	m, link := perfModel(t, bigSnapshot(2000))
	now := fixedNow
	ev := link.Event("turn.started", map[string]any{"turn_id": "live"})
	ev.Turn = &state.Turn{ID: "live", SessionID: "ses-1", Input: "go", Status: state.TurnRunning, StartedAt: &now, CreatedAt: now}
	m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{ev}})
	first := m.View()
	r0 := m.frame.renders
	for k := 0; k < 5; k++ {
		if v := m.View(); v.Content != first.Content {
			t.Fatal("a View with no Update between drew another frame")
		}
	}
	if n := m.frame.renders - r0; n != 0 {
		t.Fatalf("5 Views with no Update between drew %d frames", n)
	}
	verifyFrames = false
	a := testing.AllocsPerRun(100, func() { m.View() })
	verifyFrames = true
	if a != 0 {
		t.Fatalf("a View of the cached frame allocates %.0f times", a)
	}
	// A stale frame: the ticker's generation moved on.
	m.Update(anim.FrameMsg{Gen: -1, At: now})
	m.View()
	if n := m.frame.renders - r0; n != 0 {
		t.Fatalf("a stale animation frame drew %d frames", n)
	}
	m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
		link.Ephemeral("message.delta", map[string]any{"turn_id": "live", "delta": "tok "})}})
	m.View()
	m.View()
	if n := m.frame.renders - r0; n != 1 {
		t.Fatalf("a delta and two Views drew %d frames, want 1", n)
	}
}
