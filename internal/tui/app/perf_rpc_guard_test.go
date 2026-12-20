package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/testutil/rpccount"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// PERF-GUARD-03 (docs/perf/prd-06-perf-guards.md, PRD-02 W2): the RPCs
// the TUI makes at start-up and for one turn, counted on the wire by a
// counting client (internal/testutil/rpccount). The budgets are the counts
// when the guard landed (phase 0); a change that makes the TUI ask more
// fails here. Lower a budget when a change removes calls (PERF-WIRE-06,
// -11, -15 will).
//
// The counts are deterministic: every stream event is its own batch
// (Coalesce 1 ns, the most refetches change hooks can cause; the real
// TUI batches more and asks at most as often), the heartbeat is off (it
// is timed, not caused by the session) and the RPCs run on the test
// goroutine.
var (
	// PERF-BOOT-10: before the first frame the launch sends two
	// session.open (the capabilities; the session with its steps and
	// start-up reads) and nothing else.
	firstFrameRPCBudget = map[string]int{"session.open": 2}
	// 31 calls when the guard landed (2026-12-16). 28 after PERF-WIRE-16
	// (2026-12-16): the attach is one session.snapshot {tail_items},
	// in place of events.latest, session.get, conversation.history,
	// turn.list and permission.list. 4 after PERF-BOOT-10 (2026-12-17):
	// the capabilities, the create, the attach, the snapshot and every
	// read and report of the attach hooks come with two session.open;
	// what is left is the event stream and config.rows (sent once
	// commands.list's answer is in, after the first frame). 5 after
	// v0.1.99's fix of TestModsSamplesPane (2026-12-17): mods.list is
	// read once the event stream is subscribed, not by the open (the
	// mods' state comes only as ephemeral events, which the stream does
	// not replay, and the attach that loads the mods runs their
	// session.start before the stream is subscribed: an answer read by
	// the open lost the pane session.start opened).
	startupRPCBudget = map[string]int{
		"session.open":     2,
		"events.subscribe": 1,
		"config.rows":      1,
		"mods.list":        1,
		// 2026-12-20 (D347-29): the SessionStart hooks run when the
		// session opens, as Claude Code 2.1.351 runs them, not with the
		// first prompt. One call after the first frame; it is no step
		// of the open, which would hold the first frame for the hooks.
		"hooks.session_start": 1,
	}
	// 14 calls when the guard landed: one conversation.get per item
	// (enrich, W7), session.context per turn change (W2). 12 after
	// PERF-WIRE-06 (2026-12-16): one debounced session.context read per
	// burst of usage (the turn's one model call), none for turn changes.
	// 4 after PERF-WIRE-11 (2026-12-16): the events carry their item,
	// turn and approval, so enrich asks nothing (conversation.get 7 → 0,
	// turn.get 1 → 0).
	// 2 after PERF-WIRE-15/-17 (2026-12-17): the daemon pushes the
	// context level (context.changed) in place of the debounced
	// session.context read, and /fast's model.list no longer follows
	// the turn's first session change (the attach had just read it).
	// session.presence is the keypress report (Claude Code's presence
	// check), not a refetch.
	turnRPCBudget = map[string]int{
		"session.presence": 1,
		"turn.submit":      1,
	}
	// PERF-WIRE-17: the events the TUI receives for the turn (every
	// one of them is applied and may cause work), streamed text and
	// output estimates aside (merged in flight). A turn that changes
	// no settings and no extension gets no settings.changed and no
	// extensions.reloaded; each session.updated changes the session
	// (ACTIVE, the plan slug, IDLE).
	turnEventBudget = map[string]int{
		"agent.completed":  1,
		"agent.started":    1,
		"checkpoint.taken": 2,
		"context.changed":  1,
		// 8: the first turn of a session also records the instruction
		// files as first sent (a context item no view shows; D347-18).
		"message.created": 8,
		// One per model call (feature model_requesting: the put-back of
		// a cancelled prompt needs to know a request is out).
		"model.requesting": 1,
		"session.updated":  3,
		"skills.listed":    1,
		"turn.completed":   1,
		"turn.started":     1,
		"usage.recorded":   1,
	}
)

// guardSender counts the event types it forwards while counting.
type guardSender struct {
	next     daemonlink.Sender
	mu       sync.Mutex
	counting bool
	counts   map[string]int
}

func (g *guardSender) Send(msg tea.Msg) {
	if em, ok := msg.(daemonlink.EventsMsg); ok {
		g.mu.Lock()
		if g.counting {
			for _, ev := range em.Events {
				switch ev.Type {
				case "message.delta", "agent.thinking", "usage.estimated":
				default:
					g.counts[ev.Type]++
				}
			}
		}
		g.mu.Unlock()
	}
	g.next.Send(msg)
}

func (g *guardSender) start() {
	g.mu.Lock()
	g.counting, g.counts = true, map[string]int{}
	g.mu.Unlock()
}

func (g *guardSender) stop() map[string]int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.counting = false
	return g.counts
}

func TestTUIRPCCountGuard(t *testing.T) {
	// Count what a person's terminal asks: the start-up API-key check
	// (runtime.keys) is skipped inside another agent's session, so
	// those variables are cleared here (CI and agents differ).
	for _, k := range []string{"SXH_SESSION_ID", "SXHCODE", "CLAUDECODE"} {
		t.Setenv(k, "")
	}
	counter := rpccount.New()
	t.Cleanup(counter.Close)
	dir := func() string {
		d, err := filepath.EvalSymlinks(shortTempDir(t))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ws, userDir, claudeDir := dir(), dir(), dir()
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Instructions.UserDir = userDir
		c.Instructions.ClaudeUserDir = claudeDir
	}})
	ctx := context.Background()

	// Start-up, as cmd/sxh does it: dial, capabilities, create, attach,
	// the model's Init and its attach hooks.
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "rpc-guard",
		Heartbeat: time.Hour, Coalesce: time.Nanosecond, Dial: counter.Dial})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	// As cmd/sxh: the capabilities in a first session.open, then one
	// session.open with the create, the attach, the tail snapshot and the
	// start-up reads; the launch code then takes their answers.
	if _, err := link.Open(ctx, daemonlink.OpenRequest{Steps: []daemonlink.OpenCall{{Method: "runtime.capabilities", Params: map[string]any{}}}}); err != nil {
		t.Fatal(err)
	}
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	delete(caps.Features, gateSidePurpose) // no prompt suggestions or recaps (they take scripted replies)
	steps := append([]daemonlink.OpenCall{link.CreateStep(ctx, "rpc-guard", ws)},
		link.AttachSteps(ctx, daemonlink.SessionPlaceholder, daemonlink.RoleApprover, 0)...)
	steps = append(steps, StartupSteps(caps)...)
	if _, err := link.Open(ctx, daemonlink.OpenRequest{Steps: steps, Reads: StartupReads(caps, daemonlink.RoleApprover, false)}); err != nil {
		t.Fatal(err)
	}
	firstFrame := counter.Counts()
	info, err := link.CreateSession(ctx, "rpc-guard", ws, newIdemKey())
	if err != nil {
		t.Fatal(err)
	}
	snap, err := daemonlink.AttachTail(ctx, link, info.ID, daemonlink.RoleApprover, 0) // as cmd/sxh (PERF-HIST-05)
	if err != nil {
		t.Fatal(err)
	}
	clock := anim.NewFakeClock(time.Now())
	m := New(Options{
		Link: link, Caps: caps, Role: daemonlink.RoleApprover, Snapshot: snap, Ctx: ctx,
		Term:  term.Caps{Glyphs: term.Unicode, Home: "/nonexistent-home"},
		Theme: theme.Default(), Motion: anim.MotionOff, Clock: clock,
		Header:      transcript.Header{Version: "0.1.0", DaemonVersion: caps.Version, Cwd: ws},
		HistoryPath: filepath.Join(t.TempDir(), "history.jsonl"), Workspace: ws,
		Version: "0.1.0", Socket: d.Socket,
	})
	m.ticker.Schedule = noTick
	f := &daemonFixture{fixture: &fixture{t: t, m: m, clock: clock}, d: d, client: link, caps: caps, ws: ws, userDir: userDir, sid: info.ID}
	sctx, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	sink := &guardSender{next: f}
	go func() { _ = link.Stream(sctx, info.ID, snap.Cursor, sink) }()
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.send(daemonlink.ConnMsg{SessionID: info.ID, State: state.ConnConnected})
	f.run(m.Init(), 0)
	settle(t, f)
	startup := counter.Counts()
	if st, rd := link.PendingPrimes(); len(st)+len(rd) > 0 {
		t.Errorf("start-up: session.open answers nobody asked for: steps %v, reads %v (StartupReads lists reads the hooks do not make)", st, rd)
	}

	// One turn: a streamed answer from one model call that reports its
	// usage (as a real provider does: it marks the context level stale).
	counter.Reset()
	sink.start()
	d.Fake().SetSteps(fake.ScriptStep{Text: []string{"The ", "answer ", "is ", "forty-two."}, Usage: &fake.UsageSpec{Input: 1200, Output: 8}})
	f.typeText("what is the answer")
	f.key("enter")
	f.wait("the turn to complete", func() bool {
		lt := f.m.s.LastTurn()
		return lt != nil && lt.Status == state.TurnCompleted
	})
	settle(t, f)
	// The daemon pushes the context level the turn's usage changed
	// (PERF-WIRE-15), 150 ms after the model call.
	f.wait("the context level to be pushed", func() bool {
		return feature[contextRefreshState](f.m, "context_refresh").pushes > 0
	})
	// A debounced session.context read (PERF-WIRE-06, the fallback for
	// daemons without the push) would run now: the turn's usage would
	// have marked the level stale. Only the context frame hook runs (a
	// full frame would start the hub feed's blocking wait on this
	// synchronous fixture).
	clock.Advance(contextRefreshDebounce)
	f.m.now = clock.Now()
	f.run(f.m.contextRefreshDue(), 0)
	settle(t, f)
	turn := counter.Counts()
	turnEvents := sink.stop()

	t.Logf("RPCs before the first frame: %s", formatCounts(firstFrame))
	t.Logf("start-up RPCs: %s", formatCounts(startup))
	t.Logf("turn RPCs: %s", formatCounts(turn))
	checkRPCBudget(t, "first frame", firstFrame, firstFrameRPCBudget)
	checkRPCBudget(t, "start-up", startup, startupRPCBudget)
	checkRPCBudget(t, "turn", turn, turnRPCBudget)
	t.Logf("turn events: %s", formatCounts(turnEvents))
	for typ, n := range turnEvents {
		if n > turnEventBudget[typ] {
			t.Errorf("turn: %d %s events, budget %d (PERF-WIRE-17): the turn emits change events it did not emit before", n, typ, turnEventBudget[typ])
		}
	}
}

// settle pumps the stream until the TUI has every durable event the
// daemon wrote (and run what they caused).
func settle(t *testing.T, f *daemonFixture) {
	t.Helper()
	f.wait("the stream to catch up", func() bool {
		latest, _, err := f.d.App.EventsLatest(context.Background(), f.sid)
		return err == nil && f.m.s.Cursor() >= latest
	})
	f.pump()
}

func formatCounts(c map[string]int) string {
	ms := make([]string, 0, len(c))
	total := 0
	for m, n := range c {
		ms = append(ms, fmt.Sprintf("%s=%d", m, n))
		total += n
	}
	sort.Strings(ms)
	return fmt.Sprintf("%d: %s", total, strings.Join(ms, " "))
}

// checkRPCBudget fails when a method is called more often than its
// budget (a method without a budget has 0).
func checkRPCBudget(t *testing.T, phase string, got, budget map[string]int) {
	t.Helper()
	for m, n := range got {
		if n > budget[m] {
			t.Errorf("%s: %s called %d times, budget %d (PERF-GUARD-03): the TUI asks the daemon more than before", phase, m, n, budget[m])
		}
	}
}
