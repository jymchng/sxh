package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// KEY-05: Alt+T opens Claude Code's "Thinking mode" dialog; choosing
// Off at the start of a session switches the session (session.configure
// thinking=off) and says "Thinking off".
func TestThinkingToggleDialog(t *testing.T) {
	f := newTUI4Fixture(t, nil, "session_configure", "thinking_toggle")
	f.key("alt+t")
	f.mustContain("Thinking mode", "Turn thinking on or off for this session.", "On ✔", "Claude will think before responding",
		"Off", "Claude will respond without extended thinking")
	f.key("down")
	f.key("enter")
	calls := f.link.CallsTo("session.configure")
	if len(calls) != 1 || calls[0].Args[1].(map[string]any)["thinking"] != "off" {
		t.Fatalf("configure calls %+v", calls)
	}
	if f.toastText() != "Thinking off" {
		t.Fatalf("toast %q", f.toastText())
	}
}

// Mid-conversation a change asks "Change thinking mode?" first; Esc
// goes back to the list.
func TestThinkingToggleMidConversation(t *testing.T) {
	f := newTUI4Fixture(t, nil, "session_configure", "thinking_toggle")
	f.userPrompt("i1", "t1", 1, "hello")
	f.key("alt+t")
	f.key("down")
	f.key("enter")
	f.mustContain("Change thinking mode?", "Changing thinking mode mid-conversation slows responses and may lower", "quality.",
		"For best results, set it at the start of a session.")
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		t.Fatalf("configured before confirming: %d", n)
	}
	f.key("esc")
	f.mustContain("Thinking mode")
	f.key("down")
	f.key("enter")
	f.key("enter")
	if calls := f.link.CallsTo("session.configure"); len(calls) != 1 || calls[0].Args[1].(map[string]any)["thinking"] != "off" {
		t.Fatalf("configure calls %+v", calls)
	}
}

// A model that cannot turn thinking off says so; without the daemon
// feature the key explains what is missing; Tab on an empty prompt
// gives Claude Code's hint.
func TestThinkingToggleRefusalsAndHint(t *testing.T) {
	f := newTUI4Fixture(t, nil, "session_configure")
	f.key("alt+t")
	if !strings.Contains(f.toastText(), "thinking_toggle") {
		t.Fatalf("toast %q", f.toastText())
	}
	f.key("tab")
	if f.toastText() != "Use alt+t to toggle thinking" {
		t.Fatalf("tab hint %q", f.toastText())
	}
	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("model.list", func(any) (any, error) {
			return map[string]any{"models": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "supports_thinking": true, "rejects_disabled_thinking": true}}}, nil
		})
	}, "session_configure", "thinking_toggle", "model_switch")
	g.m.s.SetExt("model_catalog", nil)
	g.command("/model")
	g.key("esc")
	g.key("alt+t")
	if !strings.HasPrefix(g.toastText(), "Thinking can't be turned off for") {
		t.Fatalf("toast %q", g.toastText())
	}
}
