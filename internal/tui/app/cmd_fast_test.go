package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
)

func scriptFast(l *daemonlink.FakeLink) {
	l.Handle("session.fast_mode", func(p any) (any, error) {
		mode := p.(map[string]any)["mode"]
		if mode == "off" {
			return map[string]any{"enabled": false, "changed": true, "text": "Fast mode OFF"}, nil
		}
		return map[string]any{"enabled": true, "changed": true, "model_switched": true,
			"text": "↯ Fast mode ON · model set to Opus 5.5 · 2x Opus 5.5 standard price"}, nil
	})
}

// PROMPT-27: /fast as Claude Code: session.fast_mode, the choice saved
// as settings fastMode, Claude Code's text.
func TestFastCommandSavesChoice(t *testing.T) {
	f := cfgFixture(t, nil, scriptFast, "fast_mode")
	f.command("/fast on")
	calls := f.link.CallsTo("session.fast_mode")
	if len(calls) != 1 || calls[0].Args[0].(map[string]any)["mode"] != "on" {
		t.Fatalf("calls %+v", calls)
	}
	if got := settingsJSON(t, f)["fastMode"]; got != true {
		t.Fatalf("settings %v", settingsJSON(t, f))
	}
	if f.toastText() != "↯ Fast mode ON · model set to Opus 5.5 · 2x Opus 5.5 standard price" {
		t.Fatalf("toast %q", f.toastText())
	}
	f.command("/fast off")
	if got := settingsJSON(t, f)["fastMode"]; got != false {
		t.Fatalf("settings %v", settingsJSON(t, f))
	}
}

// Without a settings store the choice is the session's.
func TestFastCommandThisSessionOnly(t *testing.T) {
	f := newTUI4Fixture(t, scriptFast, "fast_mode")
	f.command("/fast off")
	if f.toastText() != "Fast mode OFF (this session only)" {
		t.Fatalf("toast %q", f.toastText())
	}
}

// /fast alone opens Claude Code's panel: Tab turns the row over, Enter
// applies it; Esc keeps the mode.
func TestFastPanel(t *testing.T) {
	f := newTUI4Fixture(t, scriptFast, "fast_mode")
	f.command("/fast")
	if v := f.screen(); !strings.Contains(v, "Fast mode") || !strings.Contains(v, "High-speed mode for") || !strings.Contains(v, "OFF") {
		t.Fatalf("panel:\n%s", v)
	}
	f.key("tab")
	if v := f.screen(); !strings.Contains(v, "ON") {
		t.Fatalf("after tab:\n%s", v)
	}
	f.key("enter")
	calls := f.link.CallsTo("session.fast_mode")
	if len(calls) != 1 || calls[0].Args[0].(map[string]any)["mode"] != "on" {
		t.Fatalf("calls %+v", calls)
	}
	f.command("/fast")
	f.key("esc")
	if f.toastText() != "Kept Fast mode OFF" || len(f.link.CallsTo("session.fast_mode")) != 1 {
		t.Fatalf("toast %q", f.toastText())
	}
}

// Claude Code's dynamic description: the model fast mode uses, from
// model.list; the panel's title says "(research preview)" when Claude
// Code's does; Up and Down turn the row over as in Claude Code's panel.
func TestFastDescriptionAndPanelKeys(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptFast(l)
		l.Respond("model.list", map[string]any{
			"default": map[string]any{"provider": "anthropic", "model": "claude-opus-5"},
			"models":  []map[string]any{{"provider": "anthropic", "model": "claude-opus-5", "display": "Opus 5"}},
			"session": map[string]any{"provider": "anthropic", "model": "claude-opus-5", "fast_model": "Opus 5", "fast_preview": true},
		})
	}, "fast_mode", "model_switch")
	var desc string
	for _, e := range f.m.commandEntries() {
		if e.Name == "fast" {
			desc = e.Description
		}
	}
	if desc != "Toggle fast mode (Opus 5)" {
		t.Fatalf("description %q", desc)
	}
	f.command("/fast")
	if v := f.screen(); !strings.Contains(v, "Fast mode (research preview)") || !strings.Contains(v, "High-speed mode for Opus 5.") {
		t.Fatalf("panel:\n%s", v)
	}
	f.key("down")
	f.key("enter")
	if calls := f.link.CallsTo("session.fast_mode"); len(calls) != 1 || calls[0].Args[0].(map[string]any)["mode"] != "on" {
		t.Fatalf("calls %+v", calls)
	}
}

// /fast as Claude Code 2.1.337: the price after ON/OFF, Esc and failures
// as system records, the progress lines and the cancelled typed change.
func TestFastRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptFast), append([]string{"fast_mode"}, recFeatures...)...)
	f.command("/fast")
	f.mustContain("Fast mode  OFF  2x Opus standard price")
	f.key("esc")
	wantRecord(t, f, "fast", "", "Kept Fast mode OFF", "system", false)

	f.link.Handle("session.fast_mode", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Code: -32000, Message: "boom"}
	})
	f.command("/fast on")
	wantRecord(t, f, "fast", "on", "Couldn't change fast mode. Try again.", "system", false)
	if f.topID() != "" {
		t.Fatalf("progress left open: %q", f.topID())
	}

	// A change under way shows "Turning fast mode on…"; Esc cancels it.
	p := &fastProgress{text: "Turning fast mode on…", cancellable: true}
	f.m.Push(p)
	f.mustContain("Turning fast mode on…")
	f.key("esc")
	if !p.cancelled {
		t.Fatal("Esc did not cancel")
	}
	wantRecord(t, f, "fast", "", "Fast mode unchanged (cancelled)", "system", false)
}

// /vim is Claude Code's hidden redirect stub: Settings on Config under
// the suggestion line, recorded on close.
func TestVimRedirectRecord(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.command("/vim")
	f.mustContain("/vim moved → Editor mode in /config", "Editor mode")
	if f.topID() != cfgdlg.ID {
		t.Fatalf("/vim top %q", f.topID())
	}
	f.key("esc")
	wantRecord(t, f, "vim", "", "/vim moved → Editor mode in /config", "", false)
	if c, _ := commands.Lookup("vim"); c == nil || !c.Hidden || c.Description != "Editor mode moved to /config" {
		t.Fatalf("vim command %+v", c)
	}
}
