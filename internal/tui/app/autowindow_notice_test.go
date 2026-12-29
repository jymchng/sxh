package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-122: Claude Code 2.1.358 tells a session on the automatic window
// once that it compacts near 400k tokens, above the answer whose request
// first used 232,000 tokens (live with the parity stub: 231,000 shows
// nothing; captures cc-2.1.358/sessions/auto-compact.txt). It is kept in
// the global state (lowerAutoWindowToldTo) and not shown again. sxh
// showed nothing.
func TestLowerAutoWindowNotice(t *testing.T) {
	policy := map[string]any{"model": "claude-opus-5-6", "context_window": 1000000, "context_window_source": "catalog",
		"auto_compact": true, "auto_compact_auto_window": 400000}
	fix := func(t *testing.T, files map[string]string) *fixture {
		f := cfgFixture(t, files, func(l *daemonlink.FakeLink) {
			l.Handle("session.context", func(any) (any, error) { return policy, nil })
		}, "context_accounting")
		user := f.ev("message.created", map[string]any{"item_id": "it-u", "turn_id": "turn-1", "type": state.ItemUser})
		user.Item = item("it-u", "turn-1", state.ItemUser, 1, map[string]any{"text": "fill it"})
		f.emit(user)
		return f
	}
	use := func(f *fixture, n int) {
		f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "turn-1", "provider": "anthropic", "model": "claude-opus-5-6", "input_tokens": n}))
		f.advance(0)
	}
	const notice = "This session is on auto, which now autocompacts near 400k tokens instead of 1m"
	f := fix(t, nil)
	use(f, 231000)
	f.lacks("autocompacts near")
	use(f, 232000)
	msg := f.ev("message.created", map[string]any{"item_id": "it-a", "turn_id": "turn-1", "type": state.ItemAssistant})
	msg.Item = item("it-a", "turn-1", state.ItemAssistant, 2, map[string]any{"text": "filled"})
	f.emit(msg)
	scr := f.screen()
	for _, want := range []string{"∷ " + notice, "  to lower the cost of long sessions. To opt out, run /autocompact 1m."} {
		if !strings.Contains(scr, want) {
			t.Fatalf("screen lacks %q:\n%s", want, scr)
		}
	}
	if p, n, a := strings.Index(scr, "❯ fill it"), strings.Index(scr, "∷ "+notice), strings.Index(scr, "● filled"); !(p >= 0 && p < n && n < a) {
		t.Fatalf("the notice is not between the prompt and its answer:\n%s", scr)
	}
	if got := globalJSON(t, f)["lowerAutoWindowToldTo"]; got == nil {
		t.Fatal("lowerAutoWindowToldTo was not written to the global state")
	}
	// Once: a later crossing shows no second row.
	use(f, 100)
	use(f, 395000)
	if n := strings.Count(f.screen(), "autocompacts near"); n != 1 {
		t.Fatalf("%d notices after a second crossing", n)
	}

	// Told before: nothing.
	f = fix(t, nil)
	f.run(f.m.setPref(lowerAutoWindowToldTo, []string{"sxh"}), 0)
	use(f, 395000)
	f.lacks("autocompacts near")

	// A window that was set (or no lower automatic window): nothing.
	policy = map[string]any{"model": "claude-opus-5-6", "context_window": 1000000, "context_window_source": "catalog",
		"auto_compact": true, "auto_compact_auto_window": 400000, "auto_compact_window": 1000000, "auto_compact_window_source": "settings"}
	f = fix(t, nil)
	use(f, 395000)
	f.lacks("autocompacts near")
	policy = map[string]any{"model": "gpt-6-luna", "context_window": 400000, "context_window_source": "catalog", "auto_compact": true}
	f = fix(t, nil)
	use(f, 395000)
	f.lacks("autocompacts near")

	// A window raised for the load (Claude Code 2.1.358, live, terminal
	// probe t2: a first reply of 300k raises it to 631.7k): nothing.
	policy = map[string]any{"model": "claude-opus-5-6", "context_window": 1000000, "context_window_source": "catalog",
		"auto_compact": true, "auto_compact_auto_window": 400000, "load_raise": map[string]any{"from_window": 400000, "to_window": 631700}}
	f = fix(t, nil)
	use(f, 300011)
	f.lacks("autocompacts near")
	if got := globalJSON(t, f)["lowerAutoWindowToldTo"]; got != nil {
		t.Fatal("lowerAutoWindowToldTo was written for a notice that was not shown")
	}
}
