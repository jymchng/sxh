package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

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
	r, ok := transcript.LookupTool("monitor")
	if !ok || r.Title != "Monitor" || r.Body == nil {
		t.Fatalf("monitor renderer: %+v %v", r, ok)
	}
}
