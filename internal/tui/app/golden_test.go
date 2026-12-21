package app

import (
	"flag"
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC // goldens print wall-clock times
	autoNoticeOn = false  // fixtures start in auto mode; one test turns it on
	agentsHintFor = 0     // the first ten seconds' `← for agents`; one test turns it on
	soloGap = 0           // a ← opens the hub at once; TestLeftSoloGesture turns the wait on
	// Screens do not depend on the machine's Reduce Motion setting
	// (macOS ci runners have it on); cmd_config_motion_test.go sets it.
	prefs.PinSystemReducedMotion(false)
	systemReducedMotion = func() bool { return false }
	flag.Parse()
	// Every cached frame is checked against a fresh View (PERF-TUI-14),
	// except when benchmarking (BenchmarkPerfAppView measures the cache).
	verifyFrames = flag.Lookup("test.bench").Value.String() == ""
	os.Exit(m.Run())
}

var goldenSizes = [][2]int{{120, 40}, {80, 24}, {60, 20}, {40, 12}}

// scenario prepares a fixture state for a golden.
type scenario struct {
	name  string
	role  daemonlink.Role
	setup func(f *fixture)
}

func runningTurn(f *fixture) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "add a mod() function", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	user := f.ev("message.created", map[string]any{"item_id": "it-1", "turn_id": "turn-1", "type": state.ItemUser})
	user.Item = item("it-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "add a mod() function to calc.py next to div(), then run the tests"})
	f.emit(st, user)
	call := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-2", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "c1", "name": "Read", "arguments": map[string]any{"path": "calc.py"}})
	res := f.ev("message.created", map[string]any{"item_id": "it-3", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("it-3", "turn-1", state.ItemToolResult, 3, map[string]any{"call_id": "c1", "output": map[string]any{"output": "def add(a, b):\n    return a + b\n\ndef div(a, b):\n    return a / b\n", "is_error": false}})
	f.emit(call, res)
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "I'll add `mod()` directly under `div()` with the same zero check."}))
	f.advance(12 * time.Second)
}

var scenarios = []scenario{
	{name: "welcome", role: daemonlink.RoleApprover, setup: func(f *fixture) {}},
	{name: "observer", role: daemonlink.RoleObserver, setup: func(f *fixture) {}},
	{name: "running", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		runningTurn(f)
		f.typeText("and mention mod() in the README")
	}},
	{name: "queued", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		runningTurn(f)
		f.typeText("also add a docstring")
		f.key("enter")
	}},
	// One prompt of the user and one notice the daemon queued itself (a
	// finished background subagent): only the prompt is a queued message.
	{name: "queued-notice", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		runningTurn(f)
		f.typeText("also add a docstring")
		f.key("enter")
		queuedNotice(f, "q-notice", 1)
	}},
	{name: "permission", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		runningTurn(f)
		call := f.ev("message.created", map[string]any{"item_id": "it-5", "turn_id": "turn-1", "type": state.ItemToolCall})
		call.Item = item("it-5", "turn-1", state.ItemToolCall, 5, map[string]any{"call_id": "c2", "name": "Bash", "arguments": map[string]any{"command": "python -m pytest -q --cov=calc --cov-report=term-missing tests/"}})
		perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING", "expires_at": fixedNow.Add(10 * time.Minute).UnixNano()})
		f.emit(call, perm)
	}},
	{name: "help", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		f.typeText("/help")
		f.key("enter")
	}},
	{name: "slash-menu", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		f.typeText("/c")
	}},
	{name: "shortcuts", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		f.typeText("?")
	}},
	{name: "reconnecting", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnReconnecting, RetryIn: 4 * time.Second, Attempt: 3})
	}},
}

// TestGoldenScreens renders every scenario at the four reference sizes,
// as plain text and with styles, and checks the frame invariants.
func TestGoldenScreens(t *testing.T) {
	for _, sc := range scenarios {
		for _, sz := range goldenSizes {
			t.Run(fmt.Sprintf("%s/%dx%d", sc.name, sz[0], sz[1]), func(t *testing.T) {
				f := newFixture(t, sc.role)
				f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
				sc.setup(f)
				f.checkFrame()
				lines, _ := f.m.Render(sz[0], sz[1])
				base := fmt.Sprintf("%s_%dx%d", sc.name, sz[0], sz[1])
				golden(t, base+".plain", f.screen()+"\n")
				golden(t, base+".ansi", strings.Join(lines, "\n")+"\n")
			})
		}
	}
}

func TestTooSmallNotice(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	// TERM-11 (owner decision 2026-12-11): no minimum size, as Claude
	// Code 2.1.341: a 36x9 terminal still draws the conversation, the
	// composer block cut to half the rows less one (3: no footer).
	f.send(tea.WindowSizeMsg{Width: 36, Height: 9})
	f.checkFrame()
	golden(t, "small_36x9.plain", f.screen()+"\n")
	f.typeText("hello")
	if f.m.comp.Value() != "hello" {
		t.Fatal("typing works on a small terminal")
	}
	f.key("ctrl+c")
	f.key("ctrl+c")
	f.key("ctrl+c")
	if !f.m.quiting {
		t.Fatal("ctrl+c twice exits")
	}
}
