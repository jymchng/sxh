package app

import (
	"errors"
	"github.com/sxh-io/sxh/internal/settings/prefstest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// countingTicker counts scheduled frames.
func countingTicker(f *fixture) *int {
	n := 0
	f.m.ticker = anim.Ticker{Schedule: func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { n++; return nil }}
	return &n
}

// ARCH-10: idle produces zero ticks.
func TestIdleSchedulesNoTicks(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 2)
	f.clock.Advance(10 * time.Second) // toasts and double-press windows expire
	n := countingTicker(f)
	for i := 0; i < 5; i++ {
		f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
		f.send(tea.FocusMsg{})
		f.key("ctrl+l")
	}
	if *n != 0 {
		t.Fatalf("idle scheduled %d ticks", *n)
	}
	runningTurn(f)
	f.m.ticker = anim.Ticker{Schedule: func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { *n++; return nil }}
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if *n == 0 {
		t.Fatal("a running turn schedules frames")
	}
}

// TERM-18: blur freezes animation after 2 s; focus resumes it.
func TestBlurFreezesAnimation(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	f.send(tea.BlurMsg{})
	if f.m.frozen() || f.m.Focused() {
		t.Fatal("not frozen right after blur, but unfocused")
	}
	f.clock.Advance(2500 * time.Millisecond)
	n := countingTicker(f)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !f.m.frozen() || *n != 0 {
		t.Fatalf("frozen=%v ticks=%d after 2.5 s unfocused", f.m.frozen(), *n)
	}
	if f.m.motion() != anim.MotionOff {
		t.Fatal("frozen motion is off")
	}
	f.send(tea.FocusMsg{})
	if f.m.frozen() || *n == 0 {
		t.Fatalf("focus resumes (ticks=%d)", *n)
	}
}

// TERM-12: ctrl+l forces a full redraw, also below the minimum size.
func TestCtrlLRedraws(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	_, cmd := f.m.Update(keyMsg("ctrl+l"))
	if findMsg(cmd, "clearscreen") == nil {
		t.Fatal("ctrl+l returns tea.ClearScreen")
	}
	f.send(tea.WindowSizeMsg{Width: 30, Height: 8})
	_, cmd = f.m.Update(keyMsg("ctrl+l"))
	if findMsg(cmd, "clearscreen") == nil {
		t.Fatal("ctrl+l works below the minimum size")
	}
}

// TERM-11 (owner decision 2026-12-11): no minimum size, as Claude Code
// 2.1.341. Below 12 rows the composer block takes at most half the rows
// less one, cut from its end; keys keep editing; enlarging restores.
func TestSmallTerminalKeepsDrawing(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 1)
	f.typeText("draft")
	f.send(tea.WindowSizeMsg{Width: 20, Height: 12})
	scr := f.screen()
	if strings.Contains(scr, "too small") || !strings.Contains(scr, "❯\u00a0draft") {
		t.Fatalf("20x12:\n%s", scr)
	}
	f.checkFrame()
	for _, c := range []struct {
		h    int
		want []string // the last rows
	}{
		{10, []string{"─", "❯\u00a0draft", "─", ""}},
		{8, []string{"─", "❯\u00a0draft", "─"}},
		{6, []string{"─", "❯\u00a0draft"}},
		{4, []string{"─"}},
	} {
		f.send(tea.WindowSizeMsg{Width: 40, Height: c.h})
		rows := strings.Split(f.screen(), "\n")
		if len(rows) != c.h {
			t.Fatalf("%d rows: %d drawn", c.h, len(rows))
		}
		tail := rows[len(rows)-len(c.want):]
		for i, w := range c.want {
			if got := strings.TrimSpace(tail[i]); w == "" && got == "" || w != "" && strings.HasPrefix(got, w) {
				continue
			}
			t.Fatalf("%d rows: row %d is %q, want %q\n%s", c.h, len(rows)-len(c.want)+i, tail[i], w, f.screen())
		}
	}
	f.send(tea.WindowSizeMsg{Width: 40, Height: 3})
	f.typeText("x") // keys still edit
	f.send(tea.WindowSizeMsg{Width: 40, Height: 12})
	if scr := f.screen(); !strings.Contains(scr, "❯\u00a0draftx") {
		t.Fatalf("enlarging keeps the draft:\n%s", scr)
	}
}

// TERM-19 detection: the terminal's keyboard enhancement report.
func TestKeyboardEnhancementDetection(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	if ok, known := f.m.KeyDisambiguation(); ok || known {
		t.Fatal("unknown until the terminal reports")
	}
	f.send(tea.KeyboardEnhancementsMsg{Flags: 0})
	if ok, known := f.m.KeyDisambiguation(); ok || !known || f.m.o.Term.KittyKeys {
		t.Fatal("flags 0: shift+enter is not distinguishable")
	}
	f.send(tea.KeyboardEnhancementsMsg{Flags: ansi.KittyDisambiguateEscapeCodes})
	if ok, _ := f.m.KeyDisambiguation(); !ok || !f.m.o.Term.KittyKeys {
		t.Fatal("disambiguation reported")
	}
}

func TestSyncOutputReportRecorded(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
	if ok, known := f.m.SyncOutput(); !ok || !known {
		t.Fatal("DEC 2026 reset = supported")
	}
	f.send(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeNotRecognized})
	if ok, _ := f.m.SyncOutput(); ok {
		t.Fatal("not recognised = unsupported")
	}
}

func TestThemeReloadOnFocus(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	light, _ := theme.Builtin("light")
	fail := false
	f.m.o.ReloadTheme = func() (*theme.Theme, error) {
		if fail {
			return nil, errors.New("themes/mine.json: unknown token \"acent\" (did you mean \"accent\"?)")
		}
		return light, nil
	}
	f.send(tea.FocusMsg{})
	if f.m.th != light {
		t.Fatal("focus reloads the theme")
	}
	fail = true
	f.send(tea.FocusMsg{})
	if f.m.th != light || !strings.Contains(f.screen(), "Theme not reloaded") {
		t.Fatalf("a broken theme file keeps the current theme and says why:\n%s", f.screen())
	}
}

// LAUNCH-18: start-up warnings are a second footer row, right-aligned
// under the footer hints (which stay), kept past any toast lifetime and
// cut with "…" when the terminal is narrow.
func TestStartupWarningsFooterRow(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	hint := "tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf and reattach for focus tracking"
	f.m.o.Warnings = []string{hint}
	f.send(tea.WindowSizeMsg{Width: 120, Height: 24})
	check := func(when string) {
		t.Helper()
		rows := strings.Split(f.screen(), "\n")
		last, footer := rows[len(rows)-1], rows[len(rows)-2]
		if !strings.HasSuffix(strings.TrimRight(last, " "), hint) || !strings.HasPrefix(last, "    ") {
			t.Fatalf("%s: the warning is not the right-aligned last row:\n%s", when, f.screen())
		}
		if !strings.Contains(footer, "? for shortcuts") {
			t.Fatalf("%s: the footer hints are hidden by the warning:\n%s", when, f.screen())
		}
	}
	check("at start")
	f.advance(11 * time.Second)
	check("after 11 s")

	f.send(tea.WindowSizeMsg{Width: 60, Height: 24})
	rows := strings.Split(f.screen(), "\n")
	last := strings.TrimRight(rows[len(rows)-1], " ")
	if !strings.HasPrefix(last, "  tmux focus-events off") || !strings.HasSuffix(last, "…") || ansi.StringWidth(last) > 60 {
		t.Fatalf("narrow: want one row cut with …, got %q", last)
	}
}

func TestFocusCommand(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 2)
	d := withPrefStore(t, f, t.TempDir())
	f.typeText("/focus")
	f.key("enter")
	scr := f.screen()
	if !strings.Contains(scr, "Focus view enabled") || strings.Contains(scr, "question 1") || !strings.Contains(scr, "question 2") {
		t.Fatalf("/focus shows only the current turn:\n%s", scr)
	}
	f.typeText("/focus")
	f.key("enter")
	if scr = f.screen(); !strings.Contains(scr, "Focus view disabled") || !strings.Contains(scr, "answer 1 first") {
		t.Fatalf("/focus again restores:\n%s", scr)
	}
	// Persisted as sxhTui.focusView in the user settings.
	if tui, _ := prefstest.ReadJSON(t, d.UserFile())["sxhTui"].(map[string]any); tui["focusView"] != false {
		t.Fatalf("persisted: %v", prefstest.ReadJSON(t, d.UserFile()))
	}
}

func TestObserverFooterHasNoInterrupt(t *testing.T) {
	f := newFixture(t, daemonlink.RoleObserver)
	runningTurn(f)
	if strings.Contains(f.screen(), "esc to interrupt") {
		t.Fatal("observers cannot interrupt")
	}
	_ = state.TurnRunning
}
