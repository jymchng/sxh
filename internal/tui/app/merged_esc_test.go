package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// KEY-01: Esc pressed twice (or more) before the first ESC byte was read
// reaches the decoder as "ESC ESC…" in one read, which it reports as one
// Alt+Esc. It acts as Esc; it is not lost. (tmux before 3.5 and other
// terminals without the kitty keyboard protocol send Esc as one byte.)
func TestMergedEscBytesActAsEsc(t *testing.T) {
	for _, seq := range []string{"\x1b", "\x1b\x1b", "\x1b\x1b\x1b", "\x1b[27u", "\x1b[27;3u"} {
		var d uv.EventDecoder
		n, ev := d.Decode([]byte(seq))
		kp, ok := ev.(uv.KeyPressEvent)
		if !ok || n != len(seq) {
			t.Fatalf("%q: decoded %T, %d of %d bytes", seq, ev, n, len(seq))
		}
		if got := keymap.Normalize(mergedEsc(tea.KeyPressMsg(kp))); got != "esc" {
			t.Errorf("%q: key %q, want esc", seq, got)
		}
	}
	// Other Alt chords keep their modifier.
	if got := keymap.Normalize(mergedEsc(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})); got != "alt+enter" {
		t.Errorf("alt+enter became %q", got)
	}
	if got := keymap.Normalize(mergedEsc(tea.KeyPressMsg{Code: tea.KeyEscape, Mod: tea.ModCtrl})); got != "ctrl+esc" {
		t.Errorf("ctrl+esc became %q", got)
	}

	// Through the model: a pane open, the merged bytes close it.
	f := contextFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/context")
	if f.topID() != "context" {
		t.Fatalf("top %q", f.topID())
	}
	f.send(tea.KeyPressMsg{Code: tea.KeyEscape, Mod: tea.ModAlt})
	if f.topID() == "context" {
		t.Fatal("ESC ESC in one read did not close the pane")
	}
}
