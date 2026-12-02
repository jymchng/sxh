package harness

import (
	"fmt"
	"strings"
)

// Key is one key press (or mouse event) with its encodings.
//
// A real terminal encodes a key according to the keyboard mode the
// program negotiated. The pty backend does the same: it sends the kitty
// (CSI u) form while the program has kitty keyboard flags pushed, the
// xterm modifyOtherKeys form while that mode is on, and the legacy form
// otherwise. The tmux backend passes the tmux key name to `send-keys`,
// so tmux picks the encoding; keys without a tmux name are written as
// raw bytes.
type Key struct {
	Name   string
	legacy string // bytes in the legacy (default) keyboard mode
	kitty  string // bytes under the kitty keyboard protocol ("" = legacy)
	xterm  string // bytes under modifyOtherKeys ("" = legacy)
	tmux   string // tmux key name ("" = send the bytes)
}

func (k Key) String() string { return k.Name }

// Bytes returns the encoding of the key for the given keyboard modes.
func (k Key) Bytes(m Modes) string {
	switch {
	case m.KittyKeyboard && k.kitty != "":
		return k.kitty
	case m.ModifyOtherKeys && k.xterm != "":
		return k.xterm
	default:
		return k.legacy
	}
}

// Legacy returns the legacy encoding.
func (k Key) Legacy() string { return k.legacy }

// Kitty returns the kitty keyboard protocol encoding ("" when it equals
// the legacy one).
func (k Key) Kitty() string { return k.kitty }

// TmuxName returns the tmux key name ("" when the key is sent as bytes).
func (k Key) TmuxName() string { return k.tmux }

// Keys used by sxh-tui (design §5).
var (
	KeyEnter     = Key{Name: "enter", legacy: "\r", tmux: "Enter"}
	KeyTab       = Key{Name: "tab", legacy: "\t", tmux: "Tab"}
	KeyShiftTab  = Key{Name: "shift+tab", legacy: "\x1b[Z", kitty: "\x1b[9;2u", tmux: "BTab"}
	KeyEsc       = Key{Name: "esc", legacy: "\x1b", kitty: "\x1b[27u", tmux: "Escape"}
	KeySpace     = Key{Name: "space", legacy: " ", tmux: "Space"}
	KeyBackspace = Key{Name: "backspace", legacy: "\x7f", tmux: "BSpace"}
	KeyDelete    = Key{Name: "delete", legacy: "\x1b[3~", tmux: "DC"}

	// KeyShiftEnter is Shift+Enter as the terminal would send it in the
	// current mode: CSI u under kitty, CSI 27 under modifyOtherKeys, and
	// plain CR in a legacy terminal (where it cannot be told from Enter).
	KeyShiftEnter = Key{Name: "shift+enter", legacy: "\r", kitty: "\x1b[13;2u", xterm: "\x1b[27;2;13~", tmux: "S-Enter"}
	// Fixed encodings of Shift+Enter, sent regardless of the mode.
	KeyShiftEnterCSIu  = Raw("shift+enter(csi-u)", "\x1b[13;2u")    // CSI u (fixterms, kitty flag 1)
	KeyShiftEnterKitty = Raw("shift+enter(kitty)", "\x1b[13;2:1u")  // kitty with event types (press)
	KeyShiftEnterXterm = Raw("shift+enter(xterm)", "\x1b[27;2;13~") // xterm modifyOtherKeys
	// KeyAltEnter (ESC CR) and KeyCtrlJ (LF) are the newline fallbacks on
	// terminals without Shift+Enter reporting.
	KeyAltEnter = Key{Name: "alt+enter", legacy: "\x1b\r", kitty: "\x1b[13;3u", tmux: "M-Enter"}
	KeyCtrlJ    = Key{Name: "ctrl+j", legacy: "\n", kitty: "\x1b[106;5u", tmux: "C-j"}

	KeyUp    = Key{Name: "up", legacy: "\x1b[A", tmux: "Up"}
	KeyDown  = Key{Name: "down", legacy: "\x1b[B", tmux: "Down"}
	KeyRight = Key{Name: "right", legacy: "\x1b[C", tmux: "Right"}
	KeyLeft  = Key{Name: "left", legacy: "\x1b[D", tmux: "Left"}

	KeyCtrlUp     = Key{Name: "ctrl+up", legacy: "\x1b[1;5A", tmux: "C-Up"}
	KeyCtrlDown   = Key{Name: "ctrl+down", legacy: "\x1b[1;5B", tmux: "C-Down"}
	KeyCtrlRight  = Key{Name: "ctrl+right", legacy: "\x1b[1;5C", tmux: "C-Right"}
	KeyCtrlLeft   = Key{Name: "ctrl+left", legacy: "\x1b[1;5D", tmux: "C-Left"}
	KeyAltRight   = Key{Name: "alt+right", legacy: "\x1b[1;3C", tmux: "M-Right"}
	KeyAltLeft    = Key{Name: "alt+left", legacy: "\x1b[1;3D", tmux: "M-Left"}
	KeyShiftUp    = Key{Name: "shift+up", legacy: "\x1b[1;2A", tmux: "S-Up"}
	KeyShiftDown  = Key{Name: "shift+down", legacy: "\x1b[1;2B", tmux: "S-Down"}
	KeyShiftRight = Key{Name: "shift+right", legacy: "\x1b[1;2C", tmux: "S-Right"}
	KeyShiftLeft  = Key{Name: "shift+left", legacy: "\x1b[1;2D", tmux: "S-Left"}

	KeyPgUp     = Key{Name: "pgup", legacy: "\x1b[5~", tmux: "PPage"}
	KeyPgDn     = Key{Name: "pgdown", legacy: "\x1b[6~", tmux: "NPage"}
	KeyHome     = Key{Name: "home", legacy: "\x1b[H", tmux: "Home"}
	KeyEnd      = Key{Name: "end", legacy: "\x1b[F", tmux: "End"}
	KeyCtrlHome = Key{Name: "ctrl+home", legacy: "\x1b[1;5H", tmux: "C-Home"}
	KeyCtrlEnd  = Key{Name: "ctrl+end", legacy: "\x1b[1;5F", tmux: "C-End"}

	KeyF1 = F(1)

	// Common chords by name.
	KeyCtrlC = Ctrl('c')
	KeyCtrlD = Ctrl('d')
	KeyCtrlG = Ctrl('g')
	KeyCtrlL = Ctrl('l')
	KeyCtrlO = Ctrl('o')
	KeyCtrlR = Ctrl('r')
	KeyCtrlT = Ctrl('t')
	KeyCtrlX = Ctrl('x')
	KeyCtrlZ = Ctrl('z')
)

// Raw is a key sent as exactly these bytes on every backend and in every
// keyboard mode.
func Raw(name, bytes string) Key { return Key{Name: name, legacy: bytes} }

// Ctrl returns Ctrl+<letter> (a-z). In the legacy encoding it is the C0
// control byte; note Ctrl+I, Ctrl+M and Ctrl+[ are Tab, Enter and Esc
// there.
func Ctrl(letter rune) Key {
	if letter >= 'A' && letter <= 'Z' {
		letter += 'a' - 'A'
	}
	if letter < 'a' || letter > 'z' {
		panic(fmt.Sprintf("harness: Ctrl(%q): want a letter", letter))
	}
	return Key{
		Name:   "ctrl+" + string(letter),
		legacy: string(rune(letter & 0x1f)),
		kitty:  fmt.Sprintf("\x1b[%d;5u", letter),
		tmux:   "C-" + string(letter),
	}
}

// Alt returns Alt+<rune> (ESC prefix in the legacy encoding).
func Alt(r rune) Key {
	return Key{
		Name:   "alt+" + string(r),
		legacy: "\x1b" + string(r),
		kitty:  fmt.Sprintf("\x1b[%d;3u", r),
		tmux:   "M-" + string(r),
	}
}

var fnKeys = []string{"\x1bOP", "\x1bOQ", "\x1bOR", "\x1bOS", "\x1b[15~", "\x1b[17~", "\x1b[18~", "\x1b[19~", "\x1b[20~", "\x1b[21~", "\x1b[23~", "\x1b[24~"}

// F returns function key n (1-12).
func F(n int) Key {
	if n < 1 || n > len(fnKeys) {
		panic(fmt.Sprintf("harness: F(%d): want 1-12", n))
	}
	return Key{Name: fmt.Sprintf("f%d", n), legacy: fnKeys[n-1], tmux: fmt.Sprintf("F%d", n)}
}

// Mouse events in SGR (1006) encoding. x and y are 0-based cell
// coordinates. The program must have enabled mouse reporting for these to
// mean anything; they are sent as raw bytes on both backends.
const (
	mouseLeft      = 0
	mouseMiddle    = 1
	mouseRight     = 2
	mouseWheelUp   = 64
	mouseWheelDown = 65
)

func sgrMouse(button, x, y int, release bool) string {
	final := "M"
	if release {
		final = "m"
	}
	return fmt.Sprintf("\x1b[<%d;%d;%d%s", button, x+1, y+1, final)
}

// MouseWheelUp is one wheel notch up at cell (x, y).
func MouseWheelUp(x, y int) Key {
	return Raw(fmt.Sprintf("wheel-up@%d,%d", x, y), sgrMouse(mouseWheelUp, x, y, false))
}

// MouseWheelDown is one wheel notch down at cell (x, y).
func MouseWheelDown(x, y int) Key {
	return Raw(fmt.Sprintf("wheel-down@%d,%d", x, y), sgrMouse(mouseWheelDown, x, y, false))
}

// MouseClick is a left button press and release at cell (x, y).
func MouseClick(x, y int) Key {
	return Raw(fmt.Sprintf("click@%d,%d", x, y), sgrMouse(mouseLeft, x, y, false)+sgrMouse(mouseLeft, x, y, true))
}

// MouseRightClick is a right button press and release at cell (x, y).
func MouseRightClick(x, y int) Key {
	return Raw(fmt.Sprintf("right-click@%d,%d", x, y), sgrMouse(mouseRight, x, y, false)+sgrMouse(mouseRight, x, y, true))
}

// MousePress, MouseDrag and MouseRelease build a left-button drag.
func MousePress(x, y int) Key {
	return Raw(fmt.Sprintf("press@%d,%d", x, y), sgrMouse(mouseLeft, x, y, false))
}

// MouseDrag is left-button motion to cell (x, y) (button + 32).
func MouseDrag(x, y int) Key {
	return Raw(fmt.Sprintf("drag@%d,%d", x, y), sgrMouse(mouseLeft+32, x, y, false))
}

// MouseRelease releases the left button at cell (x, y).
func MouseRelease(x, y int) Key {
	return Raw(fmt.Sprintf("release@%d,%d", x, y), sgrMouse(mouseLeft, x, y, true))
}

var _ = mouseMiddle

// bracketed wraps text in bracketed-paste markers. Line feeds become
// carriage returns, as terminals send them.
func pasteBytes(text string, bracketed bool) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\r"), "\n", "\r")
	if !bracketed {
		return text
	}
	return "\x1b[200~" + text + "\x1b[201~"
}
