package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// TERM-14: the program runs between a push and a pop of the terminal's
// title stack, so the user's title comes back on exit (also on an
// error); with titles off nothing is written.
func TestTitleStackAroundRun(t *testing.T) {
	var out strings.Builder
	err := withSavedTitle(&out, true, func() error {
		out.WriteString("<run>")
		return errors.New("boom")
	})
	if err == nil || err.Error() != "boom" {
		t.Fatalf("error lost: %v", err)
	}
	if got, want := out.String(), term.PushTitle+"<run>"+term.PopTitle; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if term.PushTitle != "\x1b[22;0t" || term.PopTitle != "\x1b[23;0t" {
		t.Fatal("XTWINOPS 22/23")
	}
	out.Reset()
	_ = withSavedTitle(&out, false, func() error { out.WriteString("<run>"); return nil })
	if out.String() != "<run>" {
		t.Fatalf("titles off: %q", out.String())
	}
}

// TERM-13: tui.json "synchronizedOutput": false (or SXH_TUI_SYNC_OUTPUT=0)
// drops the terminal's mode 2026 answer before bubbletea sees it, so no
// paint is wrapped; other mode reports pass.
func TestSyncOutputFallback(t *testing.T) {
	dir := t.TempDir()
	f := newFixtureWith(t, fixtureOpts{opts: func(o *Options) { o.ConfigDir = dir }})
	env := map[string]string{}
	lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	t.Cleanup(func() { lookupEnv = os.LookupEnv })
	if !f.m.syncOutputAllowed() {
		t.Fatal("on by default")
	}
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(`{"synchronizedOutput": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if f.m.syncOutputAllowed() {
		t.Fatal("tui.json synchronizedOutput false")
	}
	env["SXH_TUI_SYNC_OUTPUT"] = "1"
	if !f.m.syncOutputAllowed() {
		t.Fatal("the env var wins over tui.json")
	}
	env["SXH_TUI_SYNC_OUTPUT"] = "off"
	if f.m.syncOutputAllowed() {
		t.Fatal("SXH_TUI_SYNC_OUTPUT=off")
	}
	rep := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
	if dropSyncOutputReport(nil, rep) != nil {
		t.Fatal("the 2026 report must be dropped")
	}
	other := tea.ModeReportMsg{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeReset}
	if dropSyncOutputReport(nil, other) == nil {
		t.Fatal("other reports pass")
	}
}

// REND-16: the hub's monitor renderer gains the started line.
func TestMonitorRendererHasStartedLine(t *testing.T) {
	r, ok := transcript.LookupTool("Monitor")
	if !ok || r.Title != "Monitor" || r.Body == nil {
		t.Fatalf("monitor renderer: %+v %v", r, ok)
	}
}

// TERM-07, A11Y-05: in transcript mode Shift+arrows and Shift+Home/End
// select from the last row in view without a mouse; esc drops the
// selection before it leaves the mode.
func TestKeyboardSelectionInTranscriptMode(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	longToolTurn(f)
	f.key("ctrl+o")
	scr := f.screen()
	f.key("shift+end")
	f.screen()
	last := f.m.tr.SelectedText()
	if last == "" || !strings.Contains(scr, last) {
		t.Fatalf("shift+end selects the last row in view: %q\n%s", last, scr)
	}
	// Up to the assistant text, then to the start of its row.
	for i := 0; i < 8 && !strings.HasPrefix(f.m.tr.SelectedText(), "● Counted to nine"); i++ {
		f.key("shift+up")
		f.key("shift+home")
		f.screen()
	}
	got := f.m.tr.SelectedText()
	if !strings.HasPrefix(got, "● Counted to nine without trouble.") {
		t.Fatalf("selection: %q", got)
	}
	f.key("shift+right")
	f.key("shift+right")
	f.screen()
	if got := f.m.tr.SelectedText(); !strings.HasPrefix(got, "Counted to nine") {
		t.Fatalf("after shift+right: %q", got)
	}
	f.key("esc")
	if f.m.tr.HasSelection() || !f.m.inTranscriptMode() {
		t.Fatal("esc drops the selection and stays in transcript mode")
	}
	f.key("esc")
	if f.m.inTranscriptMode() {
		t.Fatal("a second esc leaves")
	}
}

// TERM-06: ctrl+click opens an http(s) URL or a file inside the workspace
// with the system opener; other text, other schemes and paths outside
// the workspace are refused; a plain click still toggles.
func TestCtrlClickOpens(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "calc.py"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var opened []string
	prev := openTarget
	openTarget = func(s string) error { opened = append(opened, s); return nil }
	t.Cleanup(func() { openTarget = prev })
	f := newFixtureWith(t, fixtureOpts{opts: func(o *Options) { o.Workspace = dir }})
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "x", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	a := f.ev("message.created", map[string]any{"item_id": "a-1", "turn_id": "turn-1", "type": state.ItemAssistant})
	a.Item = item("a-1", "turn-1", state.ItemAssistant, 1, map[string]any{"text": "See https://example.com/docs, calc.py:12 and /etc/passwd or ftp://x.y/z here."})
	f.emit(st, a)
	scr := f.screen()
	y := rowOf(f, "See https")
	if y < 0 {
		t.Fatalf("no row:\n%s", scr)
	}
	row := strings.Split(scr, "\n")[y]
	click := func(word string) {
		x := strings.Index(row, word)
		x = ansi.StringWidth(row[:x]) + 1
		f.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModCtrl})
		f.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModCtrl})
	}
	click("https://")
	click("calc.py")
	click("/etc/passwd")
	click("ftp://")
	click("here")
	want := []string{"https://example.com/docs", filepath.Join(dir, "calc.py")}
	if strings.Join(opened, "|") != strings.Join(want, "|") {
		t.Fatalf("opened %q, want %q", opened, want)
	}
	if toast := f.m.toasts.Current(f.m.now); !strings.Contains(toast, "Opened") {
		t.Fatalf("toast %q", toast)
	}
}

// TERM-19: /terminal-setup explains Shift+Enter for this terminal and,
// inside tmux, the extended-keys fix with its current value.
func TestTerminalSetupCommand(t *testing.T) {
	prev := tmuxRun
	tmuxRun = func(args ...string) (string, error) { return "off", nil }
	t.Cleanup(func() { tmuxRun = prev })
	f := newFixtureWith(t, fixtureOpts{})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.o.Term.InTmux = true
	f.typeText("/terminal-setup")
	f.key("enter")
	f.mustContain("Terminal setup", "set -s extended-keys on", "(now: off)", "tmux source-file ~/.tmux.conf", "Ctrl+J")
}

// TERM-05: with mouse capture on, the ? panel says Shift+drag gives the
// terminal's own selection; without capture it does not.
func TestShortcutPanelShiftDragHint(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	has := func() bool {
		for _, e := range dialogs.ShortcutEntries(f.m.env()) {
			if e == "shift+drag for native text selection" {
				return true
			}
		}
		return false
	}
	if has() {
		t.Fatal("hint without mouse capture")
	}
	f.m.o.Term.Mouse = true
	if !has() {
		t.Fatalf("no hint with mouse capture: %v", dialogs.ShortcutEntries(f.m.env()))
	}
	f.key("?")
	f.mustContain("shift+drag for native text selection")
}
