package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// PERF-GUARD-03 (docs/perf/prd-06-perf-guards.md, PRD-02 W2): the RPCs
// the TUI makes at start-up and for one turn, counted on the wire by a
// counting client (daemonlink.RPCCounter). The budgets are the counts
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
	startupRPCBudget = map[string]int{}
	turnRPCBudget    = map[string]int{}
)

func TestTUIRPCCountGuard(t *testing.T) {
	counter := daemonlink.NewRPCCounter()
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
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	delete(caps.Features, gateSidePurpose) // no prompt suggestions or recaps (they take scripted replies)
	info, err := link.CreateSession(ctx, "rpc-guard", ws, newIdemKey())
	if err != nil {
		t.Fatal(err)
	}
	snap, err := link.Attach(ctx, info.ID, daemonlink.RoleApprover)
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
	go func() { _ = link.Stream(sctx, info.ID, snap.Cursor, f) }()
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.send(daemonlink.ConnMsg{SessionID: info.ID, State: state.ConnConnected})
	f.run(m.Init(), 0)
	settle(t, f)
	startup := counter.Counts()

	// One turn: a streamed answer.
	counter.Reset()
	d.Fake().SetSteps(fake.ScriptStep{Text: []string{"The ", "answer ", "is ", "forty-two."}})
	f.typeText("what is the answer")
	f.key("enter")
	f.wait("the turn to complete", func() bool {
		lt := f.m.s.LastTurn()
		return lt != nil && lt.Status == state.TurnCompleted
	})
	settle(t, f)
	turn := counter.Counts()

	t.Logf("start-up RPCs: %s", formatCounts(startup))
	t.Logf("turn RPCs: %s", formatCounts(turn))
	checkRPCBudget(t, "start-up", startup, startupRPCBudget)
	checkRPCBudget(t, "turn", turn, turnRPCBudget)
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
