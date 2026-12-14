package tui

import (
	"os"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// OWN-060: /config keys and search as Claude Code 2.1.346 (live
// 2026-12-14, docs/cc-parity/config-2.1.346.md): Esc on the empty
// search line goes to the list, Tab is inert there, the search matches
// option values and lists label prefixes first, a miss is worded as
// Claude Code's, and the close record shows the values bold.
func TestConfig346Keys(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	term.Type("/config")
	term.WaitFor("/config")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("⌕ Search settings…", "Auto-compact", "↑ to switch tabs"))
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.All("❯ Auto-compact", "space to toggle"))
	term.Send(harness.KeyTab)
	term.WaitStable()
	term.WaitFor(harness.All("❯ Auto-compact", "space to toggle"))
	term.Type("/auto")
	term.WaitFor(harness.All("Question auto-continue timeout", "Time format", "esc to clear"))
	// Each Esc is awaited before typing: without the kitty keyboard
	// protocol (tmux before 3.5) Esc is the bare byte ESC, and an ESC
	// read together with the next letters is not an Esc.
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.All("⌕ Search settings…", harness.Not("esc to clear")))
	term.Type("zzq")
	term.WaitFor(`No settings match "zzq"`)
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.All("⌕ Search settings…", harness.Not("esc to clear")))
	term.Type("vim")
	term.WaitFor("Editor mode")
	term.Send(harness.KeyDown, harness.KeyRight)
	term.WaitFor("‹ vim ›")
	term.Send(harness.KeyEsc)
	term.WaitFor("Set Editor mode to vim")
	term.WaitGone("⌕ Search settings…")
}

// TestConfig346Capture walks /config as Claude Code 2.1.346 was walked
// live and keeps a checkpoint of every step (SXH_CONFIG_CAPTURE=1 only).
func TestConfig346Capture(t *testing.T) {
	if os.Getenv("SXH_CONFIG_CAPTURE") == "" {
		t.Skip("capture only")
	}
	f := newFixture(t)
	term := f.start(normal)
	term.Type("/config")
	term.WaitFor("/config")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("⌕ Search settings…", "Auto-compact"))
	term.Checkpoint("open")
	step := func(name string, keys ...harness.Key) {
		term.Send(keys...)
		term.Checkpoint(name)
	}
	typ := func(name, text string) {
		term.Type(text)
		term.Checkpoint(name)
	}
	step("down-into-list", harness.KeyDown)
	for i := 0; i < 31; i++ {
		term.Send(harness.KeyDown)
	}
	term.Checkpoint("down31")
	for i := 0; i < 14; i++ {
		term.Send(harness.KeyDown)
	}
	term.Checkpoint("down45")
	typ("search-auto", "/auto")
	step("esc-clears", harness.KeyEsc)
	step("esc-empty", harness.KeyEsc)
	typ("search-acw", "acw")
	step("esc-clear2", harness.KeyEsc)
	typ("search-editor", "editor")
	step("search-editor-down", harness.KeyDown)
	step("tab-in-list", harness.KeyTab)
	step("esc-in-list", harness.KeyEsc)
	term.Type("/config")
	term.Send(harness.KeyEnter)
	term.WaitFor("⌕ Search settings…")
	typ("search-proj", "always")
	step("esc-clear3", harness.KeyEsc)
	step("esc-to-list", harness.KeyEsc)
	step("down1", harness.KeyDown)
	step("acwin-open", harness.KeyEnter)
	step("acwin-pick", harness.KeyDown, harness.KeyDown, harness.KeyDown, harness.KeyDown, harness.KeyDown, harness.KeyEnter)
	typ("search-update", "/auto-update")
	step("update-down", harness.KeyDown)
	step("update-open", harness.KeyEnter)
	step("update-esc", harness.KeyEsc)
	step("clear", harness.KeyUp, harness.KeyEsc)
	typ("search-lang", "language")
	step("lang-down", harness.KeyDown)
	step("lang-open", harness.KeyEnter)
	typ("lang-typed", "French")
	step("lang-save", harness.KeyEnter)
	step("clear2", harness.KeyUp, harness.KeyEsc)
	typ("search-style", "output")
	step("style-open", harness.KeyDown, harness.KeyEnter)
	step("style-esc", harness.KeyEsc)
	step("clear3", harness.KeyUp, harness.KeyEsc)
	typ("search-msg", "messag")
	step("clear4", harness.KeyEsc)
	step("list", harness.KeyEsc)
	for i := 0; i < 39; i++ {
		term.Send(harness.KeyDown)
	}
	term.Checkpoint("down-msg")
	step("msg-open", harness.KeyEnter)
	step("msg-esc", harness.KeyEsc)
	step("close", harness.KeyEsc)
	step("close2", harness.KeyEsc)
}
