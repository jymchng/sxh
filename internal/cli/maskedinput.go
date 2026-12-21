package cli

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
)

// maskRune is drawn for each character of a secret typed at a prompt
// instead of hiding the input (owner instruction OWN-102, "Follow
// Claude Code"): Claude Code's key and code prompts draw one `*` per
// character (`mask:"*"`, 2.1.337 and 2.1.353 bundles).
const maskRune = "*"

// errMaskedInterrupted is returned when Ctrl+C ends a masked prompt.
var errMaskedInterrupted = errors.New("interrupted")

// readMaskedTerminal reads one line from the terminal in raw mode,
// drawing maskRune for every character. The terminal is restored on
// every path.
func readMaskedTerminal(in *os.File, out io.Writer) (string, error) {
	st, err := term.MakeRaw(in.Fd())
	if err != nil {
		return "", err
	}
	defer func() { _ = term.Restore(in.Fd(), st) }()
	return readMasked(in, out)
}

// readMasked reads keys until Enter and echoes maskRune per character.
// Backspace (DEL or ^H) removes the last character, Ctrl+U the whole
// line, Ctrl+C interrupts, Ctrl+D on an empty line is EOF; escape
// sequences (arrow keys) and other control characters are ignored. In
// raw mode the line ends with "\r\n".
func readMasked(r io.Reader, out io.Writer) (string, error) {
	br := bufio.NewReader(r)
	var key []rune
	erase := func(n int) {
		if n > 0 {
			_, _ = io.WriteString(out, strings.Repeat("\b \b", n))
		}
	}
	for {
		c, size, err := br.ReadRune()
		if err != nil {
			if errors.Is(err, io.EOF) && len(key) > 0 {
				_, _ = io.WriteString(out, "\r\n")
				return string(key), nil
			}
			return "", err
		}
		switch {
		case c == '\r' || c == '\n':
			_, _ = io.WriteString(out, "\r\n")
			return string(key), nil
		case c == 3: // Ctrl+C
			_, _ = io.WriteString(out, "\r\n")
			return "", errMaskedInterrupted
		case c == 4: // Ctrl+D
			if len(key) == 0 {
				_, _ = io.WriteString(out, "\r\n")
				return "", io.EOF
			}
		case c == 0x7f || c == 8: // Backspace
			if len(key) > 0 {
				key = key[:len(key)-1]
				erase(1)
			}
		case c == 0x15: // Ctrl+U
			erase(len(key))
			key = key[:0]
		case c == 0x1b: // escape sequence: ESC [ params final, or ESC O x
			skipEscape(br)
		case c == utf8.RuneError && size == 1, c < 0x20:
			// invalid byte or another control character: ignored
		default:
			key = append(key, c)
			_, _ = io.WriteString(out, maskRune)
		}
	}
}

// skipEscape drops the rest of an escape sequence after ESC.
func skipEscape(br *bufio.Reader) {
	b, err := br.ReadByte()
	if err != nil {
		return
	}
	switch b {
	case '[':
		for {
			f, err := br.ReadByte()
			if err != nil || (f >= 0x40 && f <= 0x7e) {
				return
			}
		}
	case 'O':
		_, _ = br.ReadByte()
	}
}
