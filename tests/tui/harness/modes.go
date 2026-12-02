package harness

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// modeTracker derives terminal modes from the bytes a program writes. It
// is how both backends know about the kitty keyboard stack and
// modifyOtherKeys (neither emulator models them), and how the tmux
// backend learns the modes tmux does not expose as formats.
//
// Feed may be called with arbitrary chunks; an escape sequence split
// across chunks is carried over.
type modeTracker struct {
	carry []byte

	alt, cursorHidden, paste bool
	mouse                    map[int]bool
	mouseSGR                 bool
	kitty                    []int // flag stack; the top entry is current
	modKeys                  int
}

func newModeTracker() *modeTracker {
	return &modeTracker{mouse: map[int]bool{}, kitty: []int{0}}
}

var csiRe = regexp.MustCompile(`\x1b\[([<>=?]?)([0-9;:]*)([a-zA-Z])|\x1bc`)

// maxSeq bounds how many trailing bytes are held back as a possibly
// incomplete sequence.
const maxSeq = 64

func (m *modeTracker) Feed(p []byte) {
	buf := append(m.carry, p...)
	m.carry = nil
	last := 0
	for _, loc := range csiRe.FindAllSubmatchIndex(buf, -1) {
		last = loc[1]
		if loc[2] < 0 { // ESC c: full reset
			m.reset()
			continue
		}
		m.apply(string(buf[loc[2]:loc[3]]), string(buf[loc[4]:loc[5]]), buf[loc[6]])
	}
	// Keep an unterminated sequence at the end for the next chunk.
	if i := bytes.LastIndexByte(buf[last:], 0x1b); i >= 0 && len(buf)-(last+i) <= maxSeq {
		m.carry = append([]byte(nil), buf[last+i:]...)
	}
}

func (m *modeTracker) reset() {
	m.alt, m.cursorHidden, m.paste, m.mouseSGR = false, false, false, false
	m.mouse = map[int]bool{}
	m.kitty = []int{0}
	m.modKeys = 0
}

func (m *modeTracker) apply(prefix, params string, final byte) {
	nums := splitParams(params)
	arg := func(i, def int) int {
		if i < len(nums) && nums[i] >= 0 {
			return nums[i]
		}
		return def
	}
	switch {
	case prefix == "?" && (final == 'h' || final == 'l'):
		on := final == 'h'
		for _, n := range nums {
			switch n {
			case 47, 1047, 1049:
				m.alt = on
			case 25:
				m.cursorHidden = !on
			case 2004:
				m.paste = on
			case 1000, 1002, 1003:
				m.mouse[n] = on
			case 1006:
				m.mouseSGR = on
			}
		}
	case prefix == ">" && final == 'u': // push flags
		m.kitty = append(m.kitty, arg(0, 0))
	case prefix == "<" && final == 'u': // pop n entries
		n := arg(0, 1)
		for ; n > 0 && len(m.kitty) > 1; n-- {
			m.kitty = m.kitty[:len(m.kitty)-1]
		}
		if n > 0 {
			m.kitty[0] = 0 // popping an empty stack resets the flags
		}
	case prefix == "=" && final == 'u': // set flags on the current entry
		top := &m.kitty[len(m.kitty)-1]
		switch flags := arg(0, 0); arg(1, 1) {
		case 1:
			*top = flags
		case 2:
			*top |= flags
		case 3:
			*top &^= flags
		}
	case prefix == ">" && final == 'm': // XTMODKEYS
		if arg(0, -1) == 4 {
			m.modKeys = arg(1, 0)
		}
	case prefix == ">" && final == 'n': // disable key modifier options
		if arg(0, -1) == 4 {
			m.modKeys = 0
		}
	}
}

func splitParams(s string) []int {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ";")
	out := make([]int, len(parts))
	for i, p := range parts {
		if j := strings.IndexByte(p, ':'); j >= 0 {
			p = p[:j]
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			n = -1
		}
		out[i] = n
	}
	return out
}

func (m *modeTracker) kittyFlags() int { return m.kitty[len(m.kitty)-1] }

func (m *modeTracker) mouseOn() bool {
	for _, on := range m.mouse {
		if on {
			return true
		}
	}
	return false
}

// modes returns the tracked modes (Cooked is not derivable from output
// and is left false).
func (m *modeTracker) modes() Modes {
	return Modes{
		AltScreen:       m.alt,
		CursorVisible:   !m.cursorHidden,
		BracketedPaste:  m.paste,
		Mouse:           m.mouseOn(),
		MouseSGR:        m.mouseSGR,
		KittyKeyboard:   m.kittyFlags() != 0,
		ModifyOtherKeys: m.modKeys > 0,
	}
}
