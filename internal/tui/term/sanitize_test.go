package term

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// Emoji fixtures shared with width_test.go.
const (
	family  = "\U0001F468\u200D\U0001F469\u200D\U0001F467" // 👨‍👩‍👧 (ZWJ sequence)
	flagJP  = "\U0001F1EF\U0001F1F5"                       // 🇯🇵 (regional indicators)
	eAcute  = "e\u0301"                                    // e + combining acute
	rlo     = "\u202E"                                     // RIGHT-TO-LEFT OVERRIDE
	zwsp    = "\u200B"                                     // ZERO WIDTH SPACE
	zwj     = "\u200D"                                     // ZERO WIDTH JOINER
	bom     = "\uFEFF"                                     // ZERO WIDTH NO-BREAK SPACE
	csiRed  = "\x1b[31m"                                   // 7-bit CSI
	csi8Red = "\u009b31m"                                  // 8-bit CSI (U+009B)
)

func TestSanitize(t *testing.T) {
	type row struct {
		name string
		in   string
		want map[SanitizeContext]string
	}
	all := func(s string) map[SanitizeContext]string {
		return map[SanitizeContext]string{Prose: s, ToolOutput: s, Subject: s, Inline: s}
	}
	rows := []row{
		{"empty", "", all("")},
		{"plain ascii fast path", "hello world", all("hello world")},
		{"utf8 passthrough", "naïve 漢字 " + eAcute, all("naïve 漢字 " + eAcute)},

		// Escape sequences, 7-bit and 8-bit introducers.
		{"csi sgr 7-bit", csiRed + "red\x1b[0m", map[SanitizeContext]string{
			Prose: "red", ToolOutput: "red", Inline: "red", Subject: `\e[31mred\e[0m`}},
		{"csi 8-bit", csi8Red + "red", map[SanitizeContext]string{
			Prose: "red", ToolOutput: "red", Inline: "red", Subject: `\u{009B}31mred`}},
		{"csi clear screen and cursor home", "a\x1b[2J\x1b[Hb", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\e[2J\e[Hb`}},
		{"csi private mode", "x\x1b[?1049hy", map[SanitizeContext]string{
			Prose: "xy", ToolOutput: "xy", Inline: "xy", Subject: `x\e[?1049hy`}},
		{"osc title BEL", "a\x1b]0;pwned\x07b", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\e]0;pwned\ab`}},
		{"osc title ST", "a\x1b]2;pwned\x1b\\b", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\e]2;pwned\e\b`}},
		{"osc 8-bit with 8-bit ST", "a\u009d0;t\u009cb", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\u{009D}0;t\u{009C}b`}},
		{"osc 52 clipboard write", "x\x1b]52;c;cm0gLXJmIH4=\x07y", map[SanitizeContext]string{
			Prose: "xy", ToolOutput: "xy", Inline: "xy", Subject: `x\e]52;c;cm0gLXJmIH4=\ay`}},
		{"osc 8 hyperlink keeps label only", "\x1b]8;;https://evil.example\x1b\\click\x1b]8;;\x1b\\", map[SanitizeContext]string{
			Prose: "click", ToolOutput: "click", Inline: "click",
			Subject: `\e]8;;https://evil.example\e\click\e]8;;\e\`}},
		{"dcs 7-bit", "a\x1bPq#0;2;0;0;0\x1b\\b", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\ePq#0;2;0;0;0\e\b`}},
		{"dcs 8-bit", "a\u0090q\u009cb", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\u{0090}q\u{009C}b`}},
		{"apc 7-bit (kitty graphics)", "a\x1b_Gf=100;AAAA\x1b\\b", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\e_Gf=100;AAAA\e\b`}},
		{"apc 8-bit", "a\u009fpayload\u009cb", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\u{009F}payload\u{009C}b`}},
		{"pm and sos 8-bit", "a\u009ep\u009cb\u0098s\u009cc", map[SanitizeContext]string{
			Prose: "abc", ToolOutput: "abc", Inline: "abc", Subject: `a\u{009E}p\u{009C}b\u{0098}s\u{009C}c`}},
		{"two-char escape", "a\x1b7b\x1bcc", map[SanitizeContext]string{
			Prose: "abc", ToolOutput: "abc", Inline: "abc", Subject: `a\e7b\ecc`}},
		{"charset designation", "a\x1b(Bb", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\e(Bb`}},
		{"unterminated osc swallows the rest", "safe\x1b]0;never ends", map[SanitizeContext]string{
			Prose: "safe", ToolOutput: "safe", Inline: "safe", Subject: `safe\e]0;never ends`}},
		{"malformed csi stops before newline", "a\x1b[12\nb", map[SanitizeContext]string{
			Prose: "a\nb", ToolOutput: "a\nb", Inline: "a b", Subject: "a\\e[12\nb"}},
		{"trailing lone ESC", "a\x1b", map[SanitizeContext]string{
			Prose: "a", ToolOutput: "a", Inline: "a", Subject: `a\e`}},

		// C0 and C1 controls.
		{"C0 caret notation", "a\x01b\x7fc", map[SanitizeContext]string{
			Prose: "a^Ab^?c", ToolOutput: "a^Ab^?c", Inline: "a^Ab^?c", Subject: `a\x01b\x7fc`}},
		{"BEL", "ding\x07", map[SanitizeContext]string{
			Prose: "ding^G", ToolOutput: "ding^G", Inline: "ding^G", Subject: `ding\x07`}},
		{"NUL", "a\x00b", map[SanitizeContext]string{
			Prose: "a^@b", ToolOutput: "a^@b", Inline: "a^@b", Subject: `a\x00b`}},
		{"lone C1 (NEL, ST)", "a\u0085b\u009cc", map[SanitizeContext]string{
			Prose: "abc", ToolOutput: "abc", Inline: "abc", Subject: `a\u{0085}b\u{009C}c`}},

		// Line endings.
		{"CRLF", "a\r\nb\r\n", map[SanitizeContext]string{
			Prose: "a\nb\n", ToolOutput: "a\nb\n", Inline: "a b ", Subject: "a\\r\nb\\r\n"}},
		{"newline", "a\nb", map[SanitizeContext]string{
			Prose: "a\nb", ToolOutput: "a\nb", Inline: "a b", Subject: "a\nb"}},

		// Bidi and zero-width characters (Trojan Source).
		{"bidi override", "access" + rlo + "level", map[SanitizeContext]string{
			Prose: "accesslevel", ToolOutput: "accesslevel", Inline: "accesslevel",
			Subject: `access\u{202E}level`}},
		{"bidi isolates and marks", "a\u2066b\u2069c\u200Fd\u061Ce", map[SanitizeContext]string{
			Prose: "abcde", ToolOutput: "abcde", Inline: "abcde",
			Subject: `a\u{2066}b\u{2069}c\u{200F}d\u{061C}e`}},
		{"zero-width space and BOM", "rm" + zwsp + " -rf" + bom, map[SanitizeContext]string{
			Prose: "rm -rf", ToolOutput: "rm -rf", Inline: "rm -rf", Subject: `rm\u{200B} -rf\u{FEFF}`}},
		{"ZWJ kept inside emoji", "hi " + family, map[SanitizeContext]string{
			Prose: "hi " + family, ToolOutput: "hi " + family, Inline: "hi " + family,
			Subject: "hi \U0001F468\\u{200D}\U0001F469\\u{200D}\U0001F467"}},
		{"ZWJ between letters removed", "a" + zwj + "b", map[SanitizeContext]string{
			Prose: "ab", ToolOutput: "ab", Inline: "ab", Subject: `a\u{200D}b`}},
		{"ZWJ at edges removed", zwj + "\U0001F468" + zwj, map[SanitizeContext]string{
			Prose: "\U0001F468", ToolOutput: "\U0001F468", Inline: "\U0001F468",
			Subject: "\\u{200D}\U0001F468\\u{200D}"}},
		{"flag and combining marks kept", flagJP + " caf" + eAcute, all(flagJP + " caf" + eAcute)},

		// Tabs.
		{"tab at line start", "\tx", map[SanitizeContext]string{
			Prose: "    x", ToolOutput: "        x", Inline: " x", Subject: "        x"}},
		{"tab mid-line aligns to stop", "ab\tc", map[SanitizeContext]string{
			Prose: "ab  c", ToolOutput: "ab      c", Inline: "ab c", Subject: "ab      c"}},
		{"tab after newline restarts column", "abcdef\n\tx", map[SanitizeContext]string{
			Prose: "abcdef\n    x", ToolOutput: "abcdef\n        x", Inline: "abcdef  x", Subject: "abcdef\n        x"}},
		{"tab after caret notation counts two columns", "\x01\tx", map[SanitizeContext]string{
			Prose: "^A  x", ToolOutput: "^A      x", Inline: "^A x", Subject: `\x01    x`}},

		// Invalid UTF-8.
		{"invalid utf8", "a\xffb\xc3", all("a\uFFFDb\uFFFD")},
		{"raw 8-bit CSI byte is not UTF-8", "a\x9b31mb", all("a\uFFFD31mb")},
	}
	ctxName := map[SanitizeContext]string{Prose: "Prose", ToolOutput: "ToolOutput", Subject: "Subject", Inline: "Inline"}
	for _, r := range rows {
		for _, ctx := range []SanitizeContext{Prose, ToolOutput, Subject, Inline} {
			want, ok := r.want[ctx]
			if !ok {
				t.Fatalf("%s: no expectation for %s", r.name, ctxName[ctx])
			}
			t.Run(r.name+"/"+ctxName[ctx], func(t *testing.T) {
				if got := Sanitize(r.in, ctx); got != want {
					t.Errorf("Sanitize(%q, %s)\n got %q\nwant %q", r.in, ctxName[ctx], got, want)
				}
			})
		}
	}
}

func TestSanitizeToolOutputOverwrite(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"progress bar collapses to final state",
			"downloading  10%\rdownloading  55%\rdownloading 100%\ndone\n",
			"downloading 100%\ndone\n"},
		{"shorter overwrite keeps the tail like a terminal", "abcdef\rXY", "XYcdef"},
		{"backspace deletes previous cell", "abc\b\bXY", "aXY"},
		{"backspace at column zero is ignored", "\b\bab", "ab"},
		{"spinner frames on one line", "| working\r/ working\r- working\r\\ done   \n", "\\ done\n"},
		{"CRLF is a line break not an overwrite", "one\r\ntwo\r\n", "one\ntwo\n"},
		{"cr per line only", "aaa\rb\nccc\rd", "baa\ndcc"},
		{"coloured progress bar", "\x1b[32m 10%\x1b[0m\r\x1b[32m100%\x1b[0m", "100%"},
		{"erase-line progress", "[=   ] 10%\r\x1b[K[====] 100%", "[====] 100%"},
		{"colour before overwrite does not leak parameters", "\x1b[33mprogress 10%\x1b[0m\rdone", "doneress 10%"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Sanitize(c.in, ToolOutput); got != c.want {
				t.Errorf("Sanitize(%q, ToolOutput) = %q, want %q", c.in, got, c.want)
			}
		})
	}
	// Prose does not simulate overwrites: a lone CR is a line break.
	if got := Sanitize("abc\rX", Prose); got != "abc\nX" {
		t.Errorf("Prose CR = %q, want %q", got, "abc\nX")
	}
	// Prose shows a backspace instead of applying it.
	if got := Sanitize("ab\bc", Prose); got != "ab^Hc" {
		t.Errorf("Prose BS = %q, want %q", got, "ab^Hc")
	}
	if got := Sanitize("ab\rc", Subject); got != `ab\rc` {
		t.Errorf("Subject CR = %q, want %q", got, `ab\rc`)
	}
}

func TestHiddenChars(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []rune
	}{
		{"clean", "ls -la\n\tok", nil},
		{"trojan source", "rm" + rlo + " -rf" + zwsp + " /" + rlo, []rune{0x202E, 0x200B}},
		{"controls", "a\x1b[31m\x07\x7f\u0085", []rune{0x1b, 0x07, 0x7f, 0x85}},
		{"zero-width family", "x" + zwj + bom + "\u2060\u200C", []rune{0x200D, 0xFEFF, 0x2060, 0x200C}},
		{"isolates", "\u2066\u2067\u2068\u2069\u200E", []rune{0x2066, 0x2067, 0x2068, 0x2069, 0x200E}},
		{"carriage return counts", "a\rb", []rune{'\r'}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HiddenChars(c.in); !slices.Equal(got, c.want) {
				t.Errorf("HiddenChars(%q) = %U, want %U", c.in, got, c.want)
			}
		})
	}
}

func TestIsBidiControlAndZeroWidth(t *testing.T) {
	for _, r := range []rune{0x202A, 0x202B, 0x202C, 0x202D, 0x202E, 0x2066, 0x2067, 0x2068, 0x2069, 0x200E, 0x200F, 0x061C} {
		if !IsBidiControl(r) {
			t.Errorf("IsBidiControl(%U) = false", r)
		}
	}
	for _, r := range []rune{'a', 0x2029, 0x202F, 0x2065, 0x206A, 0x05D0} {
		if IsBidiControl(r) {
			t.Errorf("IsBidiControl(%U) = true", r)
		}
	}
	for _, r := range []rune{0x200B, 0x200C, 0x200D, 0x2060, 0xFEFF} {
		if !IsZeroWidth(r) {
			t.Errorf("IsZeroWidth(%U) = false", r)
		}
	}
	for _, r := range []rune{' ', 0x00A0, 0x200A, 0x0301} {
		if IsZeroWidth(r) {
			t.Errorf("IsZeroWidth(%U) = true", r)
		}
	}
}

// checkSanitized asserts the invariants every Sanitize output must hold.
func checkSanitized(t *testing.T, in, out string, ctx SanitizeContext) {
	t.Helper()
	if !utf8.ValidString(out) {
		t.Fatalf("ctx %d: invalid UTF-8 output %q from %q", ctx, out, in)
	}
	rs := []rune(out)
	for i, r := range rs {
		switch {
		case r == 0x1b:
			t.Fatalf("ctx %d: ESC in output %q from %q", ctx, out, in)
		case r >= 0x80 && r <= 0x9f:
			t.Fatalf("ctx %d: C1 %U in output %q from %q", ctx, r, out, in)
		case r < 0x20 && r != '\n', r == 0x7f:
			t.Fatalf("ctx %d: control %U in output %q from %q", ctx, r, out, in)
		case IsBidiControl(r):
			t.Fatalf("ctx %d: bidi %U in output %q from %q", ctx, r, out, in)
		case r == 0x200d:
			if ctx == Subject || i == 0 || i == len(rs)-1 || !isEmojiish(rs[i-1]) || !isEmojiish(rs[i+1]) {
				t.Fatalf("ctx %d: stray ZWJ at %d in output %q from %q", ctx, i, out, in)
			}
		case IsZeroWidth(r):
			t.Fatalf("ctx %d: zero-width %U in output %q from %q", ctx, r, out, in)
		}
	}
	if ctx == Inline && strings.Contains(out, "\n") {
		t.Fatalf("Inline output has a newline: %q from %q", out, in)
	}
	if again := Sanitize(out, ctx); again != out {
		t.Fatalf("ctx %d: not idempotent:\n in %q\n 1st %q\n 2nd %q", ctx, in, out, again)
	}
}

func FuzzSanitize(f *testing.F) {
	seeds := []string{
		"", "plain", "a\nb", "a\r\nb", "abc\rX", "a\bb", "\t\tx",
		csiRed + "red\x1b[0m", csi8Red + "x", "\x1b]0;t\x07", "\x1b]8;;u\x1b\\l\x1b]8;;\x1b\\",
		"\x1b]52;c;Zm9v\x07", "\x1bPq\x1b\\", "\u0090q\u009c", "\x1b_G\x1b\\", "\u009fa\u009c",
		"\u009d0;x\u009c", "\u0098\u009e", "\x1b", "\x1b[", "\x1b]", "\x1b(", "\x1b[12\n",
		rlo + "evil", zwsp + bom + zwj, family, flagJP, eAcute, "\U0001F468" + zwj + zwj + "\U0001F469",
		"\U0001F468" + rlo + zwj + "\U0001F469", "\U0001F468" + zwj + "\x1b[m\U0001F469",
		"\xff\xfe", "\xc3", "a\x00b", "\x7f", "50%\r100%", "\x1b[32m10%\r\x1b[32m100%",
		"progress\r\x1b[K done", "ab \n", "é \n", "\u0085\u009c", "漢\t字",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, ctx := range []SanitizeContext{Prose, ToolOutput, Subject, Inline} {
			checkSanitized(t, s, Sanitize(s, ctx), ctx)
		}
	})
}
