package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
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
