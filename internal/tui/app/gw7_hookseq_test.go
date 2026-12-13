package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// 05:92: the TUI writes the sequence of a hook.terminal_sequence event
// to its terminal, and nothing for a sequence that is not allowed.
func TestHookTerminalSequenceIsWritten(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	raw := func(seq string) string {
		ev := f.eph(eventHookTerminalSequence, map[string]any{"sequence": seq, "event": "Stop"})
		out := ""
		for _, cmd := range f.m.eventHooks(ev) {
			if r, ok := cmd().(tea.RawMsg); ok {
				out += r.Msg.(string)
			}
		}
		return out
	}
	if got := raw("\x1b]0;from a hook\a"); got != "\x1b]0;from a hook\a" {
		t.Fatalf("title sequence written = %q", got)
	}
	if got := raw("\x1b]777;notify;sxh;done\x1b\\"); got != "\x1b]777;notify;sxh;done\a" {
		t.Fatalf("notification written = %q", got)
	}
	if got := raw("\x1b[2J\x1b]52;c;aGk=\a"); got != "" {
		t.Fatalf("a sequence outside the list was written: %q", got)
	}
	f.m.o.Term.InTmux = true
	if got := raw("\x1b]9;hi\a"); got != "\x1bPtmux;\x1b\x1b]9;hi\a\x1b\\" {
		t.Fatalf("tmux passthrough = %q", got)
	}
}
