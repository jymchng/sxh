package keymap

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestParseKeystroke(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ctrl+x", "ctrl+x"},
		{"Ctrl+X", "ctrl+x"},
		{"CONTROL+x", "ctrl+x"},
		{"meta+p", "alt+p"},
		{"opt+p", "alt+p"},
		{"shift+alt+ctrl+k", "ctrl+alt+shift+k"},
		{"cmd+k", "super+k"},
		{"G", "G"},
		{"shift+g", "G"},
		{"shift+G", "G"},
		{"g", "g"},
		{"?", "?"},
		{"shift+/", "?"},
		{"shift+?", "?"},
		{"{", "{"},
		{"shift+[", "{"},
		{"ctrl+_", "ctrl+_"},
		{"ctrl+shift+_", "ctrl+_"},
		{"ctrl+shift+-", "ctrl+_"},
		{"ctrl+/", "ctrl+/"},
		{"ctrl+shift+c", "ctrl+shift+c"},
		{"ctrl+shift+C", "ctrl+shift+c"},
		{"Enter", "enter"},
		{"return", "enter"},
		{"shift+enter", "shift+enter"},
		{"alt+enter", "alt+enter"},
		{"Escape", "esc"},
		{"pgdn", "pgdown"},
		{"PageUp", "pgup"},
		{"ctrl+end", "ctrl+end"},
		{"shift+tab", "shift+tab"},
		{"space", "space"},
		{"F5", "f5"},
		{"f12", "f12"},
		{"ctrl+f63", "ctrl+f63"},
		{"+", "+"},
		{"ctrl++", "ctrl++"},
		{"ctrl+shift+=", "ctrl++"},
		{"1", "1"},
		{"[", "["},
		{`\`, `\`},
	}
	for _, c := range cases {
		got, err := ParseKeystroke(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParseKeystroke(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestParseKeysErrors(t *testing.T) {
	for _, in := range []string{"", "  ", "ctrl+", "+a", "hyperz+a", "ctrl+foo", "f0", "f64", "f05", "ctrl+xy", "ctrl+x ctrl+", "\x01"} {
		got, err := ParseKeys(in)
		if err == nil {
			t.Errorf("ParseKeys(%q) = %q; want an error", in, got)
		} else if !errors.Is(err, errBadKey) {
			t.Errorf("ParseKeys(%q) error %v does not wrap errBadKey", in, err)
		}
	}
	got, err := ParseKeys("  ctrl+X   ctrl+K ")
	if err != nil || got != "ctrl+x ctrl+k" {
		t.Errorf("ParseKeys chord = %q, %v", got, err)
	}
}

// TestParseKeysIdempotent: canonical output parses to itself, so stored
// keys and printed JSON round-trip.
func TestParseKeysIdempotent(t *testing.T) {
	k := Default()
	for _, c := range k.Contexts() {
		for _, b := range k.Bindings(c) {
			again, err := ParseKeys(b.Keys)
			if err != nil || again != b.Keys {
				t.Errorf("%s %q re-parses to %q, %v", c, b.Keys, again, err)
			}
		}
	}
}

// TestNormalizeMsgs builds tea.KeyPressMsg values the way bubbletea v2
// reports them in legacy and kitty encodings.
func TestNormalizeMsgs(t *testing.T) {
	cases := []struct {
		name string
		msg  tea.KeyPressMsg
		want string
	}{
		{"legacy ?", tea.KeyPressMsg{Code: '?', Text: "?"}, "?"},
		{"kitty shift+/ alt key", tea.KeyPressMsg{Code: '/', ShiftedCode: '?', Mod: tea.ModShift, Text: "?"}, "?"},
		{"kitty shift+/ no alt key", tea.KeyPressMsg{Code: '/', Mod: tea.ModShift, Text: "/"}, "/"},
		{"legacy G", tea.KeyPressMsg{Code: 'g', ShiftedCode: 'G', Mod: tea.ModShift, Text: "G"}, "G"},
		{"G code only", tea.KeyPressMsg{Code: 'g', Mod: tea.ModShift}, "G"},
		{"caps lock G", tea.KeyPressMsg{Code: 'g', Mod: tea.ModCapsLock, Text: "G"}, "G"},
		{"g", tea.KeyPressMsg{Code: 'g', Text: "g"}, "g"},
		{"legacy {", tea.KeyPressMsg{Code: '{', Text: "{"}, "{"},
		{"kitty {", tea.KeyPressMsg{Code: '[', ShiftedCode: '{', Mod: tea.ModShift, Text: "{"}, "{"},
		{"legacy 0x1f", tea.KeyPressMsg{Code: '_', Mod: tea.ModCtrl}, "ctrl+_"},
		{"kitty ctrl+shift+- alt key", tea.KeyPressMsg{Code: '-', ShiftedCode: '_', Mod: tea.ModCtrl | tea.ModShift}, "ctrl+_"},
		{"kitty ctrl+shift+- plain", tea.KeyPressMsg{Code: '-', Mod: tea.ModCtrl | tea.ModShift}, "ctrl+_"},
		{"modifyOtherKeys ctrl+_", tea.KeyPressMsg{Code: '_', Mod: tea.ModCtrl | tea.ModShift}, "ctrl+_"},
		{"kitty ctrl+/", tea.KeyPressMsg{Code: '/', Mod: tea.ModCtrl}, "ctrl+/"},
		{"ctrl+o", tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}, "ctrl+o"},
		{"ctrl+shift+c", tea.KeyPressMsg{Code: 'c', ShiftedCode: 'C', Mod: tea.ModCtrl | tea.ModShift}, "ctrl+shift+c"},
		{"ctrl+C upper code", tea.KeyPressMsg{Code: 'C', Mod: tea.ModCtrl | tea.ModShift}, "ctrl+shift+c"},
		{"alt+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModAlt}, "alt+p"},
		{"meta+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModMeta}, "alt+p"},
		{"alt+P", tea.KeyPressMsg{Code: 'p', ShiftedCode: 'P', Mod: tea.ModAlt | tea.ModShift}, "alt+shift+p"},
		{"layout-independent ctrl+c", tea.KeyPressMsg{Code: 'с', BaseCode: 'c', Mod: tea.ModCtrl}, "ctrl+c"},
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}, "enter"},
		{"keypad enter", tea.KeyPressMsg{Code: tea.KeyKpEnter}, "enter"},
		{"shift+enter", tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift}, "shift+enter"},
		{"alt+enter", tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}, "alt+enter"},
		{"tab", tea.KeyPressMsg{Code: tea.KeyTab}, "tab"},
		{"shift+tab", tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, "shift+tab"},
		{"esc", tea.KeyPressMsg{Code: tea.KeyEscape}, "esc"},
		{"space", tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, "space"},
		{"ctrl+space", tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl}, "ctrl+space"},
		{"backspace", tea.KeyPressMsg{Code: tea.KeyBackspace}, "backspace"},
		{"pgup", tea.KeyPressMsg{Code: tea.KeyPgUp}, "pgup"},
		{"pgdown", tea.KeyPressMsg{Code: tea.KeyPgDown}, "pgdown"},
		{"ctrl+end", tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl}, "ctrl+end"},
		{"keypad home", tea.KeyPressMsg{Code: tea.KeyKpHome, Mod: tea.ModCtrl}, "ctrl+home"},
		{"f5", tea.KeyPressMsg{Code: tea.KeyF5}, "f5"},
		{"keypad +", tea.KeyPressMsg{Code: tea.KeyKpPlus, Text: "+"}, "+"},
		{"digit", tea.KeyPressMsg{Code: '3', Text: "3"}, "3"},
		{"non-ascii", tea.KeyPressMsg{Code: 'é', Text: "é"}, "é"},
		{"emoji grapheme", tea.KeyPressMsg{Code: tea.KeyExtended, Text: "👍🏽"}, "👍🏽"},
	}
	for _, c := range cases {
		if got := Normalize(c.msg); got != c.want {
			t.Errorf("%s: Normalize(%+v) = %q, want %q", c.name, c.msg, got, c.want)
		}
	}
}

// TestNormalizeDecoded runs real byte sequences through ultraviolet's
// decoder (what bubbletea v2 uses), in legacy, xterm modifyOtherKeys and
// kitty encodings, and checks that each normalises to the config spelling.
func TestNormalizeDecoded(t *testing.T) {
	cases := []struct {
		name, seq, want string
	}{
		{"legacy ?", "?", "?"},
		{"legacy G", "G", "G"},
		{"legacy {", "{", "{"},
		{"legacy }", "}", "}"},
		{"legacy ctrl+_ (0x1f)", "\x1f", "ctrl+_"},
		{"legacy ctrl+j", "\n", "ctrl+j"},
		{"legacy ctrl+x", "\x18", "ctrl+x"},
		{"legacy ctrl+o", "\x0f", "ctrl+o"},
		{"legacy enter", "\r", "enter"},
		{"legacy tab", "\t", "tab"},
		{"legacy shift+tab", "\x1b[Z", "shift+tab"},
		{"legacy esc", "\x1b", "esc"},
		{"legacy alt+enter", "\x1b\r", "alt+enter"},
		{"legacy alt+p", "\x1bp", "alt+p"},
		{"legacy space", " ", "space"},
		{"legacy backspace", "\x7f", "backspace"},
		{"legacy pgup", "\x1b[5~", "pgup"},
		{"legacy pgdown", "\x1b[6~", "pgdown"},
		{"legacy ctrl+home", "\x1b[1;5H", "ctrl+home"},
		{"legacy ctrl+end", "\x1b[1;5F", "ctrl+end"},
		{"legacy 7", "7", "7"},
		{"xterm shift+enter", "\x1b[27;2;13~", "shift+enter"},
		{"xterm ctrl+_", "\x1b[27;6;95~", "ctrl+_"},
		{"xterm ctrl+/", "\x1b[27;5;47~", "ctrl+/"},
		{"kitty ?", "\x1b[47:63;2u", "?"},
		{"kitty G", "\x1b[103:71;2u", "G"},
		{"kitty {", "\x1b[91:123;2u", "{"},
		{"kitty ctrl+shift+- alt key", "\x1b[45:95;6u", "ctrl+_"},
		{"kitty ctrl+shift+-", "\x1b[45;6u", "ctrl+_"},
		{"kitty ctrl+/", "\x1b[47;5u", "ctrl+/"},
		{"kitty shift+enter", "\x1b[13;2u", "shift+enter"},
		{"kitty ctrl+shift+c", "\x1b[99:67;6u", "ctrl+shift+c"},
		{"kitty ctrl+x", "\x1b[120;5u", "ctrl+x"},
		{"kitty alt+p", "\x1b[112;3u", "alt+p"},
		{"kitty esc", "\x1b[27u", "esc"},
		{"kitty shift+tab", "\x1b[9;2u", "shift+tab"},
		{"kitty layout-independent ctrl+c", "\x1b[1089::99;5u", "ctrl+c"},
	}
	for _, c := range cases {
		var d uv.EventDecoder
		n, ev := d.Decode([]byte(c.seq))
		if n != len(c.seq) {
			t.Errorf("%s: decoder consumed %d of %d bytes", c.name, n, len(c.seq))
			continue
		}
		kp, ok := ev.(uv.KeyPressEvent)
		if !ok {
			t.Errorf("%s: decoded %T, want a key press", c.name, ev)
			continue
		}
		if got := Normalize(tea.KeyPressMsg(kp)); got != c.want {
			t.Errorf("%s: Normalize(%q → %+v) = %q, want %q", c.name, c.seq, kp, got, c.want)
		}
	}
}

func TestFormatKeys(t *testing.T) {
	cases := map[string]string{
		"pgdown":        "pgdn",
		"pgup":          "pgup",
		"ctrl+_":        "ctrl+shift+_",
		"ctrl+end":      "ctrl+end",
		"ctrl+x ctrl+k": "ctrl+x ctrl+k",
		"shift+pgdown":  "shift+pgdn",
	}
	for in, want := range cases {
		if got := FormatKeys(in); got != want {
			t.Errorf("FormatKeys(%q) = %q, want %q", in, got, want)
		}
	}
}
