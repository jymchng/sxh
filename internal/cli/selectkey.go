package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
)

// The numbered list Claude Code's commands ask with outside a session
// (`claude purge` without a path, `claude purge -i`; 2.1.358, live):
//
//	❯ 1. Delete
//	  2. Skip
//
// The arrow keys, j/k and Ctrl+N/Ctrl+P move and wrap around, Enter
// takes the row, a digit takes its row at once, Esc and Ctrl+C give up.
// The rows stay on the screen with the pointer on the row taken.

// selectRow is one row: its label, the note after it, and whether it
// is the row marked with a check (the current value).
type selectRow struct {
	label, note string
	current     bool
}

// Colours of the list in Claude Code's dark theme.
const (
	selPointer = "\x1b[38;5;153m"
	selDim     = "\x1b[38;5;248m"
	selCurrent = "\x1b[38;5;114m"
	selFgOff   = "\x1b[39m"
)

// keySource hands out the keys of a terminal one at a time. One reader
// goroutine feeds it for the life of the command, so that a lone Esc
// can be told from the start of an arrow key by waiting a moment.
type keySource struct {
	ch chan byte
}

func newKeySource(r io.Reader) *keySource {
	k := &keySource{ch: make(chan byte, 64)}
	go func() {
		defer close(k.ch)
		buf := make([]byte, 64)
		for {
			n, err := r.Read(buf)
			for _, b := range buf[:n] {
				k.ch <- b
			}
			if err != nil {
				return
			}
		}
	}()
	return k
}

// Keys of the list.
const (
	keyNone = iota
	keyUp
	keyDown
	keyEnter
	keyCancel
)

// next returns the next key: one of the key constants, or a digit
// ('1'..'9'). The end of the input cancels.
func (k *keySource) next() int {
	for {
		b, ok := <-k.ch
		if !ok {
			return keyCancel
		}
		switch {
		case b == '\r' || b == '\n':
			return keyEnter
		case b == 3 || b == 4: // Ctrl+C, Ctrl+D
			return keyCancel
		case b == 'k' || b == 0x10: // k, Ctrl+P
			return keyUp
		case b == 'j' || b == 0x0e: // j, Ctrl+N
			return keyDown
		case b >= '1' && b <= '9':
			return int(b)
		case b == 0x1b:
			select {
			case b2, ok := <-k.ch:
				if !ok {
					return keyCancel
				}
				if b2 != '[' && b2 != 'O' {
					continue // Alt+key: ignored
				}
				final := byte(0)
				for {
					f, ok := <-k.ch
					if !ok {
						return keyCancel
					}
					if b2 == 'O' || (f >= 0x40 && f <= 0x7e) {
						final = f
						break
					}
				}
				switch final {
				case 'A':
					return keyUp
				case 'B':
					return keyDown
				}
			case <-time.After(50 * time.Millisecond):
				return keyCancel // Esc alone
			}
		}
	}
}

// selectLines draws the rows with the pointer on row focus.
func selectLines(rows []selectRow, focus int, color bool) []string {
	paint := func(code, s string) string {
		if !color || s == "" {
			return s
		}
		return code + s + selFgOff
	}
	width := 0
	for _, r := range rows {
		w := utf8.RuneCountInString(r.label)
		if r.current {
			w += 2
		}
		if w > width {
			width = w
		}
	}
	notes := false
	for _, r := range rows {
		notes = notes || r.note != ""
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		var b strings.Builder
		if i == focus {
			b.WriteString(paint(selPointer, "❯") + " ")
		} else {
			b.WriteString("  ")
		}
		b.WriteString(paint(selDim, fmt.Sprintf("%d.", i+1)) + " ")
		used := utf8.RuneCountInString(r.label)
		switch {
		case r.current:
			b.WriteString(paint(selCurrent, r.label) + " " + paint(selCurrent, "✔"))
			used += 2
		case i == focus:
			b.WriteString(paint(selPointer, r.label))
		default:
			b.WriteString(r.label)
		}
		if notes && r.note != "" {
			b.WriteString(strings.Repeat(" ", width-used+2) + paint(selDim, r.note))
		}
		out[i] = b.String()
	}
	return out
}

// selectOne asks with the rows on screen and returns the row taken, or
// false when the person gave up. The screen is a terminal in raw mode:
// lines end with "\r\n".
func selectOne(keys *keySource, screen io.Writer, rows []selectRow, focus int, color bool) (int, bool) {
	draw := func(first bool) {
		var b strings.Builder
		if !first {
			fmt.Fprintf(&b, "\x1b[%dA", len(rows))
		}
		for _, l := range selectLines(rows, focus, color) {
			b.WriteString("\r\x1b[2K" + l + "\r\n")
		}
		_, _ = io.WriteString(screen, b.String())
	}
	draw(true)
	for {
		switch key := keys.next(); {
		case key == keyUp:
			focus = (focus + len(rows) - 1) % len(rows)
		case key == keyDown:
			focus = (focus + 1) % len(rows)
		case key == keyEnter:
			return focus, true
		case key == keyCancel:
			return focus, false
		case key >= '1' && key <= '9':
			if n := key - '1'; n < len(rows) {
				focus = n
				draw(false)
				return focus, true
			}
			continue
		default:
			continue
		}
		draw(false)
	}
}

// errNoKeyboard and errNoScreen are why a list cannot be asked.
var (
	errNoKeyboard = errors.New("no keyboard")
	errNoScreen   = errors.New("no screen")
)

// Claude Code's words for them.
const (
	noKeyboardText = "sxh can't read the keyboard here: stdin is not a terminal (it is piped, redirected, or supplied by the program that launched sxh), and the terminal device (/dev/tty) couldn't be opened to read the keyboard instead.\n" +
		"Start sxh directly from a terminal."
	noScreenText = "sxh can't show a prompt here: stdout and stderr are both piped or redirected.\n" +
		"Run sxh with at least one of them going to the terminal."
)

// askTerminal is the terminal a list is asked on.
type askTerminal struct {
	keys   *keySource
	screen io.Writer
	color  bool
	// raw puts the keyboard in raw mode for one question and returns
	// what puts it back; close ends the use of the terminal.
	raw   func() func()
	close func()
}

// ask shows the rows and returns the row taken (false: given up).
func (t *askTerminal) ask(rows []selectRow, focus int) (int, bool) {
	restore := t.raw()
	defer restore()
	return selectOne(t.keys, t.screen, rows, focus, t.color)
}

// openAskTerminal finds the keyboard (stdin when it is a terminal,
// /dev/tty otherwise, as Claude Code does) and the screen (stdout, or
// stderr when stdout is redirected). Replaced in tests.
var openAskTerminal = func() (*askTerminal, error) {
	// The keyboard is looked for first, as Claude Code does.
	in, closeIn := os.Stdin, func() {}
	if !term.IsTerminal(in.Fd()) {
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return nil, errNoKeyboard
		}
		in, closeIn = tty, func() { _ = tty.Close() }
	}
	var screen *os.File
	switch {
	case term.IsTerminal(os.Stdout.Fd()):
		screen = os.Stdout
	case term.IsTerminal(os.Stderr.Fd()):
		screen = os.Stderr
	default:
		closeIn()
		return nil, errNoScreen
	}
	return &askTerminal{
		keys: newKeySource(in), screen: screen, color: os.Getenv("NO_COLOR") == "",
		raw: func() func() {
			st, err := term.MakeRaw(in.Fd())
			if err != nil {
				return func() {}
			}
			return func() { _ = term.Restore(in.Fd(), st) }
		},
		close: closeIn,
	}, nil
}
