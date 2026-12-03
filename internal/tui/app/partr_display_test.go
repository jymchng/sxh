package app

import (
	tea "charm.land/bubbletea/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// REND-10: the background hint's key comes from the keymap; inside tmux,
// where Ctrl+B is the prefix, it must be pressed twice. No hint when the
// daemon cannot background a call, the role may not ask, or the action is
// unbound.
func TestBackgroundHintKeyAndTmux(t *testing.T) {
	f := tui5Fixture(t)
	if got := f.m.backgroundHint(); got != "ctrl+b to run in background" {
		t.Fatalf("outside tmux: %q", got)
	}
	f.m.o.Term.InTmux = true
	if got := f.m.backgroundHint(); got != "ctrl+b ctrl+b (twice) to run in background" {
		t.Fatalf("inside tmux: %q", got)
	}
	if diags := f.m.keys.ApplyJSON([]byte(`{"bindings":[{"context":"Global","bindings":{"ctrl+b":null,"ctrl+x ctrl+b":null,"alt+b":"task:background"}}]}`)); len(diags) > 0 {
		t.Fatalf("keybindings: %v", diags)
	}
	if got := f.m.backgroundHint(); got != "alt+b to run in background" {
		t.Fatalf("rebound key: %q", got)
	}
	if diags := f.m.keys.ApplyJSON([]byte(`{"bindings":[{"context":"Global","bindings":{"alt+b":null}}]}`)); len(diags) > 0 {
		t.Fatalf("keybindings: %v", diags)
	}
	if got := f.m.backgroundHint(); got != "" {
		t.Fatalf("unbound action: %q", got)
	}
	if got := tui5Fixture(t, "none").m.backgroundHint(); got != "" {
		t.Fatalf("daemon without tool_background: %q", got)
	}
	obs := newFixture(t, daemonlink.RoleObserver)
	obs.m.o.Caps = f.m.o.Caps
	if got := obs.m.backgroundHint(); got != "" {
		t.Fatalf("observer: %q", got)
	}
}

// The hint reaches the screen 15 s into a running command.
func TestBackgroundHintOnScreen(t *testing.T) {
	f := tui5Fixture(t)
	f.m.o.Term.InTmux = true
	f.turnStarted("turn-1", "wait")
	call := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-2", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "call-1", "name": "execute_shell", "arguments": map[string]any{"command": "sleep 20", "timeout": 30}})
	f.emit(call, f.ev("tool.execution.started", map[string]any{"tool": "execute_shell", "turn_id": "turn-1", "call_id": "call-1"}))
	f.advance(9 * time.Second)
	// The command folds into a group (REND-24): the hint follows the
	// group's "$ <command>" line, as Claude Code draws it outside the row.
	if scr := f.screen(); !strings.Contains(scr, "  ⎿  $ sleep 20 (9s)") || strings.Contains(scr, "run in background") {
		t.Fatalf("at 9 s:\n%s", scr)
	}
	f.advance(6 * time.Second)
	if scr := f.screen(); !strings.Contains(scr, "  ⎿  $ sleep 20 (15s)\n     (ctrl+b ctrl+b (twice) to run in background)") {
		t.Fatalf("at 15 s:\n%s", scr)
	}
	f.checkFrame()
	// Expanded (ctrl+o), the call's own row carries it under "Running…".
	f.key("ctrl+o")
	if scr := f.screen(); !strings.Contains(scr, "Running… (15s · timeout 30s)\n     (ctrl+b ctrl+b (twice) to run in background)") {
		t.Fatalf("expanded at 15 s:\n%s", scr)
	}
}

// REND-19: tui.json showTurnDuration (and /config) hides the row after a
// turn; the setting is saved.
func TestShowTurnDurationSetting(t *testing.T) {
	finish := func(f *fixture) {
		f.turnStarted("turn-1", "go")
		msg := f.ev("message.created", map[string]any{"item_id": "it-1", "turn_id": "turn-1", "type": state.ItemAssistant})
		msg.Item = item("it-1", "turn-1", state.ItemAssistant, 1, map[string]any{"text": "Done."})
		f.emit(msg)
		f.advance(3 * time.Second)
		done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
		at := f.clock.Now()
		start := at.Add(-3 * time.Second)
		done.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "go", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &at, CreatedAt: start}
		f.emit(done)
	}
	f := cfgFixture(t, map[string]string{"tui.json": `{"showTurnDuration": false}`}, nil)
	if !display(f.m).hideTurnDuration {
		t.Fatal("showTurnDuration false not read from tui.json")
	}
	finish(f)
	if scr := f.screen(); !strings.Contains(scr, "Done.") || strings.Contains(scr, " for 3s") {
		t.Fatalf("duration row shown although the setting is off:\n%s", scr)
	}
	f.command("/config showTurnDuration=on")
	if display(f.m).hideTurnDuration {
		t.Fatal("/config did not apply")
	}
	if scr := f.screen(); !strings.Contains(scr, " for 3s · done ") {
		t.Fatalf("duration row missing after turning it on:\n%s", scr)
	}
	if got := tuiJSON(t, f); got["showTurnDuration"] != true {
		t.Fatalf("not saved: %v", got)
	}
	// Default: shown; /config lists the setting.
	d := cfgFixture(t, nil, nil)
	if display(d.m).hideTurnDuration {
		t.Fatal("shown by default")
	}
	d.command("/config")
	d.mustContain("Show turn duration")
}

// REND-21: tui.json "hyperlinks" overrides the terminal probe;
// SXH_TUI_HYPERLINKS wins over the file.
func TestHyperlinksOverride(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{"hyperlinks": false}`}, nil)
	if f.m.o.Term.Hyperlinks {
		t.Fatal("tui.json hyperlinks false not applied")
	}
	if f.m.trOptions().Hyperlinks != f.m.o.Term.Hyperlinks {
		t.Fatal("the transcript does not follow the setting")
	}
	g := cfgFixture(t, map[string]string{"tui.json": `{}`}, nil)
	g.m.o.Term.Hyperlinks = true
	env := map[string]string{"SXH_TUI_HYPERLINKS": "0"}
	lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	t.Cleanup(func() { lookupEnv = os.LookupEnv })
	for _, h := range attachHooks {
		h(g.m)
	}
	if g.m.o.Term.Hyperlinks {
		t.Fatal("SXH_TUI_HYPERLINKS=0 not applied")
	}
}

// REND-04: Ctrl+T in the theme picker turns code highlighting off and on,
// saves tui.json syntaxHighlighting and keeps the picker open.
func TestThemePickerTogglesSyntax(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{}`}, nil)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/theme")
	f.mustContain("Syntax highlighting on (ctrl+t to disable)")
	f.key("ctrl+t")
	if !f.m.o.NoSyntax || !f.m.trOptions().NoSyntax {
		t.Fatal("ctrl+t did not turn highlighting off")
	}
	f.mustContain("Syntax highlighting disabled (ctrl+t to enable)")
	raw, _ := os.ReadFile(f.m.settingsPath())
	if !strings.Contains(string(raw), `"syntaxHighlighting": false`) {
		t.Fatalf("not saved: %s", raw)
	}
	f.key("ctrl+t")
	if f.m.o.NoSyntax {
		t.Fatal("second ctrl+t did not turn it back on")
	}
	f.key("esc")
	if strings.Contains(f.screen(), "Syntax highlighting") {
		t.Fatal("picker still open")
	}
}
