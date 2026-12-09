package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// The session footer in each state, with the real segments (mode, the
// hub package's pills, todos), against Claude Code 2.1.337
// (docs/cc-parity/footer-parity.md). COMP-38, COMP-39, COMP-40.

// footerFixture is a fixture whose daemon advertises the permission
// modes and the background features.
func footerFixture(t *testing.T) *fixture {
	t.Helper()
	return tui5Fixture(t, append(append([]string{"user_shell"}, tui5Features...), tui3Features...)...)
}

// footerRow is the footer: the row under the composer's bottom rule.
func footerRow(f *fixture) string {
	lines := strings.Split(f.screen(), "\n")
	for i := len(lines) - 2; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "────") {
			return strings.TrimRight(lines[i+1], " ")
		}
	}
	return ""
}

// shellTurn starts a turn whose shell tool call runs in the background
// (the `1 shell` pill); shellIdle ends that turn.
func shellIdle(f *fixture) {
	shellTurn(f)
	completeTurn(f, "turn-1")
}

func shellTurn(f *fixture) {
	startTurn(f, "turn-1", "Run make slow in the background", 1)
	toolCall(f, "turn-1", "it-2", "c1", "Bash", map[string]any{"command": "make slow", "run_in_background": true}, 2)
	f.emit(f.ev("process.started", map[string]any{"process_id": "prc_1", "session_id": "ses-1", "command": "make slow", "call_id": "c1", "started_by": "agent", "pid": 4242}))
	toolResult(f, "turn-1", "it-3", "c1", "started process prc_1", map[string]any{"process_id": "prc_1", "backgrounded": true}, 3)
	f.advance(3 * time.Second)
}

// The footer's focus value is shared by name between the hub package
// (which publishes the pills) and statusline (which keeps the hints
// while a pill has the focus).
func TestFooterFocusValueName(t *testing.T) {
	if hub.ValFocus != statusline.ValFocus {
		t.Fatalf("hub.ValFocus %q != statusline.ValFocus %q", hub.ValFocus, statusline.ValFocus)
	}
	if hub.TasksPriority >= statusline.StatePriority {
		t.Fatalf("the tasks pill (priority %d) must be a state segment (< %d)", hub.TasksPriority, statusline.StatePriority)
	}
}

func TestFooterStatesAsClaudeCode(t *testing.T) {
	const cycle = " (shift+tab to cycle)"
	cases := []struct {
		name  string
		setup func(f *fixture)
		want  string
	}{
		// Idle: the default mode shows too, with `? for shortcuts`;
		// every other mode carries the cycle hint instead.
		{"idle, mode never set", func(f *fixture) {}, "  ⏸ manual mode on · ? for shortcuts"},
		{"idle default", func(f *fixture) { f.configChanged("default") }, "  ⏸ manual mode on · ? for shortcuts"},
		{"idle acceptEdits", func(f *fixture) { f.configChanged("acceptEdits") }, "  ⏵⏵ accept edits on" + cycle},
		{"idle plan", func(f *fixture) { f.configChanged("plan") }, "  ⏸ plan mode on" + cycle},
		{"idle auto", func(f *fixture) { f.configChanged(ModeAuto) }, "  ⏵⏵ auto mode on" + cycle},
		{"idle bypass", func(f *fixture) { f.configChanged(ModeBypass) }, "  ⏵⏵ bypass permissions on" + cycle},
		{"idle dontAsk", func(f *fixture) { f.configChanged(ModeDontAsk) }, "  ⏵⏵ don't ask on" + cycle},
		// A draft: the mode and its cycle hint only.
		{"draft default", func(f *fixture) { f.typeText("fix it") }, "  ⏸ manual mode on"},
		{"draft auto", func(f *fixture) { f.configChanged(ModeAuto); f.typeText("fix it") }, "  ⏵⏵ auto mode on" + cycle},
		// A turn (the owner's report: Claude Code reads `⏵⏵ auto mode on
		// (shift+tab to cycle) · esc to interrupt`).
		{"turn default", func(f *fixture) { startTurn(f, "turn-1", "go", 1) }, "  ⏸ manual mode on · esc to interrupt"},
		{"turn auto", func(f *fixture) { f.configChanged(ModeAuto); startTurn(f, "turn-1", "go", 1) }, "  ⏵⏵ auto mode on" + cycle + " · esc to interrupt"},
		{"turn bypass", func(f *fixture) { f.configChanged(ModeBypass); startTurn(f, "turn-1", "go", 1) }, "  ⏵⏵ bypass permissions on" + cycle + " · esc to interrupt"},
		{"turn acceptEdits", func(f *fixture) { f.configChanged("acceptEdits"); startTurn(f, "turn-1", "go", 1) }, "  ⏵⏵ accept edits on" + cycle + " · esc to interrupt"},
		{"turn plan", func(f *fixture) { f.configChanged("plan"); startTurn(f, "turn-1", "go", 1) }, "  ⏸ plan mode on" + cycle + " · esc to interrupt"},
		// A draft during a turn: no key hint (Esc clears the draft).
		{"turn draft", func(f *fixture) {
			f.configChanged(ModeAuto)
			startTurn(f, "turn-1", "go", 1)
			f.typeText("and then")
		}, "  ⏵⏵ auto mode on" + cycle},
		// The background-tasks pill: no cycle hint beside it.
		{"pill turn", func(f *fixture) { f.configChanged(ModeAuto); shellTurn(f) }, "  ⏵⏵ auto mode on · 1 shell · esc to interrupt · ↓ to manage"},
		{"pill turn default", func(f *fixture) { shellTurn(f) }, "  ⏸ manual mode on · 1 shell · esc to interrupt · ↓ to manage"},
		{"pill idle", func(f *fixture) { f.configChanged("acceptEdits"); shellIdle(f) }, "  ⏵⏵ accept edits on · 1 shell · ↓ to manage"},
		{"pill idle default", func(f *fixture) { shellIdle(f) }, "  ⏸ manual mode on · 1 shell · ↓ to manage"},
		{"pill draft", func(f *fixture) {
			f.configChanged("acceptEdits")
			shellIdle(f)
			f.typeText("abc")
		}, "  ⏵⏵ accept edits on · 1 shell"},
		{"pill focused", func(f *fixture) {
			f.configChanged("acceptEdits")
			shellIdle(f)
			f.key("down")
		}, "  ⏵⏵ accept edits on · 1 shell · enter to view tasks"},
		// Shell mode stands alone.
		{"shell mode", func(f *fixture) { f.configChanged("acceptEdits"); f.typeText("!") }, "  ! for shell mode"},
		{"shell mode in a turn", func(f *fixture) {
			f.configChanged("acceptEdits")
			shellTurn(f)
			f.typeText("!ls")
		}, "  ! for shell mode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := footerFixture(t)
			f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
			c.setup(f)
			f.checkFrame()
			if got := footerRow(f); got != c.want {
				t.Fatalf("footer:\n got %q\nwant %q\n%s", got, c.want, f.screen())
			}
		})
	}
}

// COMP-40: at narrow widths the mode and the pill stay whole, the cycle
// hint shows only while `<mode> (shift+tab to cycle) · esc to interrupt…`
// fits between the two-column margins, and the hints are cut with "…".
func TestFooterNarrowWidthsAsClaudeCode(t *testing.T) {
	const cycle = " (shift+tab to cycle)"
	turn := func(f *fixture) { f.configChanged(ModeAuto); startTurn(f, "turn-1", "go", 1) }
	idle := func(f *fixture) { f.configChanged("acceptEdits") }
	pill := func(f *fixture) { f.configChanged("acceptEdits"); shellIdle(f) }
	cases := []struct {
		name  string
		setup func(f *fixture)
		w     int
		want  string
	}{
		// `⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt…` is 56
		// cells: the cycle hint shows from 60 columns.
		{"turn", turn, 80, "  ⏵⏵ auto mode on" + cycle + " · esc to interrupt"},
		{"turn", turn, 60, "  ⏵⏵ auto mode on" + cycle + " · esc to interrupt"},
		{"turn", turn, 59, "  ⏵⏵ auto mode on · esc to interrupt"},
		{"turn", turn, 40, "  ⏵⏵ auto mode on · esc to interrupt"},
		// `⏵⏵ accept edits on (shift+tab to cycle)` is 39 cells.
		{"idle", idle, 43, "  ⏵⏵ accept edits on" + cycle},
		{"idle", idle, 42, "  ⏵⏵ accept edits on"},
		{"idle", idle, 40, "  ⏵⏵ accept edits on"},
		// Claude Code at 50, 45 and 40 columns.
		{"pill", pill, 50, "  ⏵⏵ accept edits on · 1 shell · ↓ to manage"},
		{"pill", pill, 45, "  ⏵⏵ accept edits on · 1 shell · ↓ to mana…"},
		{"pill", pill, 40, "  ⏵⏵ accept edits on · 1 shell · ↓ to…"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s/%d", c.name, c.w), func(t *testing.T) {
			f := footerFixture(t)
			f.send(tea.WindowSizeMsg{Width: c.w, Height: 24})
			c.setup(f)
			f.checkFrame()
			if got := footerRow(f); got != c.want {
				t.Fatalf("footer at %d:\n got %q\nwant %q", c.w, got, c.want)
			}
		})
	}
}

// Golden screens of the footer states the owner compared with Claude
// Code: the default mode idle, a turn in auto mode (`⏵⏵ auto mode on
// (shift+tab to cycle) · esc to interrupt`), a draft during that turn,
// the same turn in bypassPermissions, and a turn
// with a background shell.
func TestFooterParityGoldens(t *testing.T) {
	mk := func(t *testing.T) *fixture { return footerFixture(t) }
	goldens(t, "footer-default-idle", mk, func(f *fixture) {})
	goldens(t, "footer-auto-turn", mk, func(f *fixture) {
		f.configChanged(ModeAuto)
		startTurn(f, "turn-1", "Add a mod() function to calc.py", 1)
		f.advance(2 * time.Second)
	})
	goldens(t, "footer-auto-turn-draft", mk, func(f *fixture) {
		f.configChanged(ModeAuto)
		startTurn(f, "turn-1", "Add a mod() function to calc.py", 1)
		f.advance(2 * time.Second)
		f.typeText("and a test")
	})
	goldens(t, "footer-bypass-turn", mk, func(f *fixture) {
		f.configChanged(ModeBypass)
		startTurn(f, "turn-1", "Add a mod() function to calc.py", 1)
		f.advance(2 * time.Second)
	})
	goldens(t, "footer-accept-shell-turn", mk, func(f *fixture) {
		f.configChanged("acceptEdits")
		shellTurn(f)
	})
}

// COMP-35: typing changes the footer only (the hints give way to the
// draft rule); a notice on the right edge of the notifications row stays
// where it was (Claude Code 2.1.339, captured 2026-12-09: `● high ·
// /effort` keeps its column while a prompt is typed).
func TestNoticeRowStaysWhileTyping(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 24})
	f.send(toastMsg{text: "draft stashed", d: time.Minute})
	row := func() string {
		t.Helper()
		lines := strings.Split(f.screen(), "\n")
		for _, l := range lines {
			if strings.Contains(l, "draft stashed") {
				return l
			}
		}
		t.Fatalf("no notice row:\n%s", f.screen())
		return ""
	}
	before := row()
	f.typeText("hello there")
	if after := row(); after != before {
		t.Fatalf("the notice moved while typing:\n%q\n%q", before, after)
	}
}
