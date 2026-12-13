package app

import (
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CMD-42, Claude Code 2.1.337 N6i / N$s / the profile class: which
// terminals flood wheel events, the auto base, the curve and the lowest
// stop of /scroll-speed.
func TestWheelProfile(t *testing.T) {
	for _, c := range []struct {
		name      string
		env       map[string]string
		xtversion string
		flood     bool
		decay     bool
		auto, min float64
		row       string // the end of the Terminal row
	}{
		{name: "native", env: map[string]string{"TERM_PROGRAM": "ghostty"}, auto: 1, min: 0.25, row: "Ghostty · Linux"},
		{name: "cursor", env: map[string]string{"CURSOR_TRACE_ID": "x", "TERM_PROGRAM": "vscode"}, flood: true, auto: 1, min: 0.25, row: "Cursor · Linux · high-rate wheel events"},
		{name: "cursor remote", env: map[string]string{"VSCODE_GIT_ASKPASS_MAIN": "/h/.cursor-server/x.js"}, flood: true, auto: 1, min: 0.25, row: "Cursor (remote) · Linux · high-rate wheel events"},
		{name: "vscode 1.91", env: map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.91.2"}, decay: true, auto: 3, min: 1, row: "VS Code 1.91.2 · Linux · xterm.js"},
		{name: "vscode 1.92", env: map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.92.0"}, flood: true, auto: 1, min: 0.25, row: "VS Code 1.92.0 · Linux · high-rate wheel events"},
		{name: "vscode 1.104 insider", env: map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.104.3-insider"}, flood: true, auto: 1, min: 0.25, row: "high-rate wheel events"},
		{name: "vscode 1.105", env: map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.105.0"}, decay: true, auto: 3, min: 1, row: "xterm.js"},
		{name: "vscode no version", env: map[string]string{"TERM_PROGRAM": "vscode"}, decay: true, auto: 3, min: 1, row: "VS Code · Linux · xterm.js"},
		{name: "xtversion xterm.js", env: map[string]string{}, xtversion: "xterm.js(5.5.0)", flood: true, auto: 1, min: 0.25, row: "terminal · Linux · high-rate wheel events"},
		{name: "xtversion other", env: map[string]string{}, xtversion: "tmux 3.4", auto: 1, min: 0.25, row: "terminal · Linux"},
		{name: "windows terminal", env: map[string]string{"WT_SESSION": "1"}, decay: true, auto: 3, min: 1, row: "Windows console · Linux · Windows Terminal"},
	} {
		t.Run(c.name, func(t *testing.T) {
			scrollEnv(t, c.env)
			f := newFixture(t, daemonlink.RoleApprover)
			if c.xtversion != "" {
				f.send(tea.TerminalVersionMsg{Name: c.xtversion})
			}
			p := f.m.wheel()
			if p.flood != c.flood || p.decay != c.decay || p.auto() != c.auto || p.minSpeed() != c.min {
				t.Fatalf("profile %+v auto %v min %v, want flood %v decay %v auto %v min %v", p, p.auto(), p.minSpeed(), c.flood, c.decay, c.auto, c.min)
			}
			// The rows name Linux; on another system its own name.
			want := strings.Replace(c.row, " · Linux", " · "+platformName(runtime.GOOS), 1)
			if row := terminalRow(p); !strings.HasSuffix(row, want) {
				t.Fatalf("Terminal row %q, want …%q", row, want)
			}
			if f.m.scrollBase() != c.auto {
				t.Fatalf("base %v, want %v", f.m.scrollBase(), c.auto)
			}
		})
	}
	if wheelFloodVersion("1.92") != -1 || wheelFloodVersion("x.1.2") != -1 || wheelFloodVersion("1.92.0") != 1092000 {
		t.Fatal("wheelFloodVersion")
	}
}

// The flood curve (Claude Code's Xso, wheelFlood): no ramp; an event
// after more than 40 ms scrolls three base steps, the rest one each.
func TestWheelFloodCurve(t *testing.T) {
	scrollEnv(t, map[string]string{"CURSOR_TRACE_ID": "x"})
	f := newFixture(t, daemonlink.RoleApprover)
	step := func(gap time.Duration, dir int) int {
		f.clock.Advance(gap)
		f.m.now = f.clock.Now()
		return f.m.wheelStep(dir)
	}
	if n := step(time.Second, 1); n != 3 {
		t.Fatalf("first event after a pause: %d, want 3", n)
	}
	for i := range 20 {
		if n := step(4*time.Millisecond, 1); n != 1 {
			t.Fatalf("flood event %d scrolled %d, want 1", i, n)
		}
	}
	if n := step(41*time.Millisecond, -1); n != 3 {
		t.Fatalf("a reversal after a pause: %d, want 3 (no pending flip in a flood)", n)
	}
	// The scroll speed is the base.
	scrollEnv(t, map[string]string{"CURSOR_TRACE_ID": "x", "CLAUDE_CODE_SCROLL_SPEED": "2"})
	if a, b := step(time.Second, 1), step(10*time.Millisecond, 1); a != 6 || b != 2 {
		t.Fatalf("base 2: %d then %d, want 6 then 2", a, b)
	}
}

// The decay curve (Claude Code's Xso, useDecayCurve), followed step by
// step against the formula.
func TestWheelDecayCurve(t *testing.T) {
	scrollEnv(t, map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.105.0"})
	f := newFixture(t, daemonlink.RoleApprover)
	step := func(gap time.Duration, dir int) int {
		f.clock.Advance(gap)
		f.m.now = f.clock.Now()
		return f.m.wheelStep(dir)
	}
	// A first event: max(2, base 3) = 3.
	if n := step(time.Second, 1); n != 3 {
		t.Fatalf("first: %d", n)
	}
	// 20 ms later: 1 + 2·d + 7·d with d = 0.5^(20/150) = 0.9117 → 9.2.
	if n := step(20*time.Millisecond, 1); n != 9 {
		t.Fatalf("second: %d, want 9", n)
	}
	// It climbs to the cap of 36 and never passes it.
	top := 0
	for range 60 {
		top = max(top, step(20*time.Millisecond, 1))
	}
	if top != 36 && top != 37 { // 36 plus the carried fraction
		t.Fatalf("cap: %d", top)
	}
	// Events 80 ms or more apart are capped at 3.
	step(100*time.Millisecond, 1)
	if n := step(100*time.Millisecond, 1); n != 3 {
		t.Fatalf("slow events: %d, want 3", n)
	}
	// Under 5 ms apart: one line.
	if n := step(2*time.Millisecond, 1); n != 1 {
		t.Fatalf("burst: %d, want 1", n)
	}
	// A reversal starts over at once (no pending flip on this curve).
	if n := step(20*time.Millisecond, -1); n != 3 {
		t.Fatalf("reversal: %d, want 3", n)
	}
	// Acceleration off: the base.
	f.m.prefs = f.m.prefs.With(prefs.WheelAcceleration, false)
	for range 5 {
		if n := step(20*time.Millisecond, -1); n != 3 {
			t.Fatalf("acceleration off: %d", n)
		}
	}
}

// /scroll-speed in a flooding terminal: auto is 1 and the Terminal row
// says so; with the decay curve the stops start at 1.
func TestScrollSpeedDialogByProfile(t *testing.T) {
	scrollEnv(t, map[string]string{"CURSOR_TRACE_ID": "x"})
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/scroll-speed")
	scr := f.screen()
	for _, want := range []string{"Scroll speed", "1 line per notch", "high-rate wheel events", "0.25"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("flood dialog misses %q:\n%s", want, scr)
		}
	}
	f.key("esc")
	scrollEnv(t, map[string]string{"TERM_PROGRAM": "vscode"})
	f.command("/scroll-speed")
	scr = f.screen()
	if !strings.Contains(scr, "3 lines per notch") || !strings.Contains(scr, "xterm.js") || strings.Contains(scr, "0.25") || strings.Contains(scr, "0.5") {
		t.Fatalf("decay dialog (stops from 1):\n%s", scr)
	}
}
