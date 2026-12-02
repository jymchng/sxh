package keymap

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// Keystroke grammar (design §5.9): `[mod+]*key`. Modifiers ctrl, alt (alias
// meta, opt, option), shift, super (alias cmd, command, win), hyper. Keys:
// named keys (enter, esc, tab, space, backspace, delete, up, down, left,
// right, home, end, pgup, pgdown, insert, f1–f63), letters, digits or one
// punctuation character. Chords are keystrokes separated by spaces.
//
// Canonical form (used for matching both config keys and key presses):
//   - modifiers in the order ctrl, alt, shift, hyper, super;
//   - a printable key typed with only shift is written as the character it
//     produces: "G" (not "shift+g"), "?" (not "shift+/");
//   - with ctrl/alt/super, letters are lower case and keep "shift+"
//     ("ctrl+shift+c"); shifted punctuation is written as the shifted
//     character on a US layout ("ctrl+shift+-" == "ctrl+_");
//   - named keys keep every modifier ("shift+tab", "ctrl+end").
//
// Config parsing is case-insensitive for modifier and key names, but a
// lone upper-case letter means that letter with shift ("G" == "shift+g").

const (
	modCtrl uint8 = 1 << iota
	modAlt
	modShift
	modHyper
	modSuper
)

// usShift maps unshifted US-layout characters to their shifted form.
var usShift = map[rune]rune{
	'`': '~', '1': '!', '2': '@', '3': '#', '4': '$', '5': '%', '6': '^', '7': '&',
	'8': '*', '9': '(', '0': ')', '-': '_', '=': '+', '[': '{', ']': '}', '\\': '|',
	';': ':', '\'': '"', ',': '<', '.': '>', '/': '?',
}

var shiftedChars = func() map[rune]bool {
	m := map[rune]bool{}
	for _, v := range usShift {
		m[v] = true
	}
	return m
}()

// namedKeys maps config spellings (and aliases) to canonical names.
var namedKeys = map[string]string{
	"enter": "enter", "return": "enter", "ret": "enter",
	"esc": "esc", "escape": "esc",
	"tab":   "tab",
	"space": "space", "spacebar": "space",
	"backspace": "backspace", "bs": "backspace",
	"delete": "delete", "del": "delete",
	"insert": "insert", "ins": "insert",
	"up": "up", "down": "down", "left": "left", "right": "right",
	"home": "home", "end": "end",
	"pgup": "pgup", "pageup": "pgup", "page_up": "pgup",
	"pgdown": "pgdown", "pgdn": "pgdown", "pagedown": "pgdown", "page_down": "pgdown",
	"begin": "begin",
}

var modNames = map[string]uint8{
	"ctrl": modCtrl, "control": modCtrl,
	"alt": modAlt, "meta": modAlt, "opt": modAlt, "option": modAlt,
	"shift": modShift,
	"super": modSuper, "cmd": modSuper, "command": modSuper, "win": modSuper,
	"hyper": modHyper,
}

// errBadKey is wrapped by every keystroke parse error.
var errBadKey = errors.New("malformed keystroke")

// canon builds the canonical keystroke string. key is either a canonical
// named key or a single rune.
func canon(mods uint8, key string) string {
	if r, size := utf8.DecodeRuneInString(key); size == len(key) && size > 0 && r != ' ' && unicode.IsPrint(r) {
		other := mods &^ modShift
		switch {
		case unicode.IsLetter(r):
			if mods&modShift != 0 {
				if other == 0 {
					key = string(unicode.ToUpper(r))
					mods = 0
				} else {
					key = string(unicode.ToLower(r))
				}
			} else if other != 0 {
				key = string(unicode.ToLower(r))
			}
		case mods&modShift != 0:
			if s, ok := usShift[r]; ok {
				key = string(s)
				mods &^= modShift
			} else if shiftedChars[r] {
				mods &^= modShift // the character already implies shift
			}
		}
	}
	var b strings.Builder
	if mods&modCtrl != 0 {
		b.WriteString("ctrl+")
	}
	if mods&modAlt != 0 {
		b.WriteString("alt+")
	}
	if mods&modShift != 0 {
		b.WriteString("shift+")
	}
	if mods&modHyper != 0 {
		b.WriteString("hyper+")
	}
	if mods&modSuper != 0 {
		b.WriteString("super+")
	}
	b.WriteString(key)
	return b.String()
}

// ParseKeystroke parses one keystroke ("ctrl+shift+_", "G", "pgdn") into
// canonical form.
func ParseKeystroke(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("%w: empty", errBadKey)
	}
	// Split "mod+mod+key". The key itself may be "+": "+" and "ctrl++".
	keyTok, modPart, hasMods := s, "", false
	if strings.HasSuffix(s, "++") {
		modPart, keyTok, hasMods = s[:len(s)-2], "+", true
	} else if i := strings.LastIndex(s, "+"); i >= 0 && s != "+" {
		modPart, keyTok, hasMods = s[:i], s[i+1:], true
	}
	var mods uint8
	if hasMods {
		for _, m := range strings.Split(modPart, "+") {
			bit, ok := modNames[strings.ToLower(strings.TrimSpace(m))]
			if !ok {
				return "", fmt.Errorf("%w: unknown modifier %q in %q", errBadKey, m, s)
			}
			mods |= bit
		}
	}
	if keyTok == "" {
		return "", fmt.Errorf("%w: missing key in %q", errBadKey, s)
	}
	low := strings.ToLower(keyTok)
	if name, ok := namedKeys[low]; ok {
		return canon(mods, name), nil
	}
	if len(low) >= 2 && low[0] == 'f' {
		var n int
		if _, err := fmt.Sscanf(low[1:], "%d", &n); err == nil && n >= 1 && n <= 63 && fmt.Sprint(n) == low[1:] {
			return canon(mods, low), nil
		}
	}
	r, size := utf8.DecodeRuneInString(keyTok)
	if size != len(keyTok) || !unicode.IsPrint(r) || unicode.IsSpace(r) {
		return "", fmt.Errorf("%w: unknown key %q in %q", errBadKey, keyTok, s)
	}
	if unicode.IsLetter(r) && unicode.IsUpper(r) && mods&^modShift != 0 {
		r = unicode.ToLower(r) // config is case-insensitive with ctrl/alt/super
	}
	return canon(mods, string(r)), nil
}

// ParseKeys parses a keystroke or a space-separated chord into canonical
// form ("ctrl+X  ctrl+K" -> "ctrl+x ctrl+k").
func ParseKeys(s string) (string, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", fmt.Errorf("%w: empty", errBadKey)
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		k, err := ParseKeystroke(f)
		if err != nil {
			return "", err
		}
		out = append(out, k)
	}
	return strings.Join(out, " "), nil
}

// isPrinting reports a canonical keystroke that types text (no ctrl, alt,
// super or hyper; a single character or space). Chords cannot start with
// one.
func isPrinting(stroke string) bool {
	if stroke == "space" {
		return true
	}
	r, size := utf8.DecodeRuneInString(stroke)
	return size == len(stroke) && size > 0 && unicode.IsPrint(r)
}

// Normalize returns the canonical keystroke for a key press, so bindings
// match the same key in legacy and kitty keyboard encodings:
//
//	'?' (Text "?")                    -> "?"
//	'G' (Code 'g', Mod shift)         -> "G"
//	0x1f legacy (Code '_', Mod ctrl)  -> "ctrl+_"
//	kitty ctrl+shift+- (shifted '_')  -> "ctrl+_"
//	kitty shift+enter                 -> "shift+enter"
func Normalize(msg tea.KeyPressMsg) string {
	var mods uint8
	if msg.Mod&tea.ModCtrl != 0 {
		mods |= modCtrl
	}
	if msg.Mod&(tea.ModAlt|tea.ModMeta) != 0 {
		mods |= modAlt
	}
	if msg.Mod&tea.ModShift != 0 {
		mods |= modShift
	}
	if msg.Mod&tea.ModHyper != 0 {
		mods |= modHyper
	}
	if msg.Mod&tea.ModSuper != 0 {
		mods |= modSuper
	}
	// Text keys typed with no modifier other than shift: the produced text
	// is the key ("?", "G", "{", "é", keypad "+").
	if mods&^modShift == 0 && msg.Text != "" && msg.Text != " " {
		if r, size := utf8.DecodeRuneInString(msg.Text); size == len(msg.Text) && unicode.IsPrint(r) {
			if !unicode.IsLetter(r) {
				mods = 0 // the text is already the shifted character
			}
			return canon(mods, string(r))
		}
		if utf8.RuneCountInString(msg.Text) > 1 {
			return msg.Text // multi-rune grapheme (emoji, IME commit): never bound, but stable
		}
	}
	if name, ok := specialName(msg.Code); ok {
		return canon(mods, name)
	}
	code := msg.Code
	switch {
	case mods&^modShift != 0 && msg.BaseCode != 0 && unicode.IsPrint(msg.BaseCode):
		// kitty alternate keys: the US-layout key, so ctrl/alt combos do
		// not depend on the keyboard layout.
		code = msg.BaseCode
	case mods&modShift != 0 && msg.ShiftedCode != 0 && unicode.IsPrint(msg.ShiftedCode) && !unicode.IsLetter(msg.ShiftedCode):
		// kitty alternate keys: ctrl+shift+- reports '-' shifted to '_'.
		code = msg.ShiftedCode
		mods &^= modShift
	}
	if code != tea.KeyExtended && utf8.ValidRune(code) && unicode.IsPrint(code) && code != ' ' {
		return canon(mods, string(code))
	}
	if msg.Text != "" {
		return canon(mods, msg.Text)
	}
	return ""
}

// specialName names non-text keys (enter, f5, pgup, …) using bubbletea's
// own key names, so keypad and kitty variants map to the same name.
func specialName(code rune) (string, bool) {
	switch code {
	case tea.KeyEnter, tea.KeyTab, tea.KeyBackspace, tea.KeyEscape, tea.KeySpace:
	default:
		if code <= tea.KeyExtended {
			return "", false
		}
	}
	name := tea.Key{Code: code}.Keystroke()
	if name == "" {
		return "", false
	}
	if n, ok := namedKeys[name]; ok {
		name = n
	}
	return name, true
}

// FormatKeys renders canonical keys for hints and /keybindings:
// "pgdown" is shown as "pgdn" and "ctrl+_" as "ctrl+shift+_" (the keys a
// user actually presses); chords keep their space.
func FormatKeys(keys string) string {
	fields := strings.Fields(keys)
	for i, f := range fields {
		switch {
		case f == "ctrl+_":
			fields[i] = "ctrl+shift+_"
		case strings.HasSuffix(f, "pgdown"):
			fields[i] = strings.TrimSuffix(f, "pgdown") + "pgdn"
		}
	}
	return strings.Join(fields, " ")
}
