package transcript

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

var sgrParamsRe = regexp.MustCompile(`\x1b\[([0-9;:]*)m`)

// sgrBG reports whether the SGR parameters leave a background set,
// starting from on.
func sgrBG(params string, on bool) bool {
	ps := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	if len(ps) == 0 {
		return false // ESC[m resets
	}
	for i := 0; i < len(ps); i++ {
		n, _ := strconv.Atoi(ps[i])
		switch {
		case n == 0 || n == 49:
			on = false
		case (n >= 40 && n <= 47) || (n >= 100 && n <= 107):
			on = true
		case n == 48:
			on = true
			if i+1 < len(ps) && ps[i+1] == "5" {
				i += 2
			} else if i+1 < len(ps) && ps[i+1] == "2" {
				i += 4
			}
		case n == 38:
			if i+1 < len(ps) && ps[i+1] == "5" {
				i += 2
			} else if i+1 < len(ps) && ps[i+1] == "2" {
				i += 4
			}
		}
	}
	return on
}

// bandCells returns how many cells of a rendered row have a background.
func bandCells(row string) int {
	n, on := 0, false
	idx := sgrParamsRe.FindAllStringSubmatchIndex(row, -1)
	prev := 0
	for _, m := range idx {
		if on {
			n += ansi.StringWidth(row[prev:m[0]])
		}
		on = sgrBG(row[m[2]:m[3]], on)
		prev = m[1]
	}
	if on {
		n += ansi.StringWidth(row[prev:])
	}
	return n
}

// A user message is on the band across the full width on every row:
// wrapped lines, explicit newlines and blank lines of a multi-line
// prompt, in every theme; under NO_COLOR there is no band and the prompt
// glyph is bold (REND-02, A11Y-04).
func TestUserPromptBandEveryTheme(t *testing.T) {
	text := "first line that is long enough to wrap twice at forty columns, really\n\nthird line with `code` in it"
	names := append(theme.Names(), "light-ansi")
	for _, n := range names {
		th, _ := theme.Builtin(n)
		for _, w := range []int{40, 80} {
			o := Options{Theme: th, Glyphs: term.Unicode}
			rows := UserPrompt(text, w, o, UserPromptStyle{Glyph: true})
			if want := map[int]int{40: 4, 80: 3}[w]; len(rows) != want {
				t.Fatalf("%s %d: %d rows, want %d (the wrap and the blank line):\n%s", n, w, len(rows), want, strings.Join(rows, "\n"))
			}
			for i, r := range rows {
				if got := bandCells(r); got != w {
					t.Errorf("%s at %d: row %d has %d band cells, want %d: %q", n, w, i, got, w, r)
				}
			}
			if !strings.HasPrefix(ansi.Strip(rows[0]), "❯ first") {
				t.Errorf("%s: first row %q", n, ansi.Strip(rows[0]))
			}
			for _, r := range rows[1:] {
				if !strings.HasPrefix(ansi.Strip(r), "  ") {
					t.Errorf("%s: continuation row %q is not indented two columns", n, ansi.Strip(r))
				}
			}
		}
		nc := th.WithNoColor()
		rows := UserPrompt(text, 40, Options{Theme: nc, Glyphs: term.Unicode}, UserPromptStyle{Glyph: true})
		for _, r := range rows {
			if bandCells(r) != 0 {
				t.Errorf("%s NO_COLOR: row has a background: %q", n, r)
			}
		}
		if !strings.HasPrefix(rows[0], "\x1b[1m❯") {
			t.Errorf("%s NO_COLOR: prompt glyph not bold: %q", n, rows[0])
		}
	}
}

// The transcript's user item renders through UserPrompt, at full width.
func TestUserItemOnBand(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "line one\nline two")
	rows := m.View(f.s, 50, 12, Options{})
	got := 0
	for _, r := range rows {
		if p := ansi.Strip(r); strings.HasPrefix(p, "❯ line one") || strings.HasPrefix(p, "  line two") {
			got++
			if c := bandCells(r); c != 50 {
				t.Errorf("row %q: %d band cells, want 50", p, c)
			}
		}
	}
	if got != 2 {
		t.Fatalf("user rows found: %d\n%s", got, strings.Join(strip(rows), "\n"))
	}
}

// Backticked text in a prompt is coloured as inline code and keeps its
// backticks; unmatched or cross-line backticks stay plain text.
func TestUserPromptInlineCode(t *testing.T) {
	th, _ := theme.Builtin("dark")
	code := th.Spec(theme.Suggestion)
	cases := []struct {
		in   string
		code []string
	}{
		{"run `go test` now", []string{"`go test`"}},
		{"``a ` b`` and `c`", []string{"``a ` b``", "`c`"}},
		{"a ` lone tick", nil},
		{"open `here\nclosed` there", nil},
		{"```", nil},
	}
	for _, c := range cases {
		var got []string
		var all strings.Builder
		for _, s := range userSpans(c.in, th) {
			all.WriteString(s.text)
			if s.sp == code {
				got = append(got, s.text)
			}
		}
		if all.String() != c.in {
			t.Errorf("%q: spans rebuild %q", c.in, all.String())
		}
		if strings.Join(got, "|") != strings.Join(c.code, "|") {
			t.Errorf("%q: code spans %q, want %q", c.in, got, c.code)
		}
	}
	row := UserPrompt("run `go test`", 30, Options{Theme: th}, UserPromptStyle{Glyph: true})[0]
	if want := code.Merge(theme.Spec{BG: th.Spec(theme.UserMessageBg).BG}); !strings.Contains(row, want.Style().Styled("`go test`")) {
		t.Errorf("inline code not drawn as code on the band: %q", row)
	}
}

// Queued prompts: subtle text on the band, first two lines then "… +N
// lines"; in 16 colours the text is faint (subtle is the band's colour).
func TestUserPromptQueuedStyle(t *testing.T) {
	for _, n := range []string{"dark", "light", "ansi16", "light-ansi"} {
		th, _ := theme.Builtin(n)
		rows := UserPrompt("one\ntwo\nthree\nfour", 30, Options{Theme: th}, UserPromptStyle{Dim: true, MaxLines: 2})
		var plain []string
		for _, r := range strip(rows) {
			plain = append(plain, strings.TrimRight(r, " "))
		}
		if len(rows) != 3 || plain[0] != "  one" || plain[2] != "  … +2 lines" {
			t.Fatalf("%s: %q", n, plain)
		}
		for _, r := range rows {
			if bandCells(r) != 30 {
				t.Errorf("%s: queued row not on the band: %q", n, r)
			}
		}
		if th.ANSI16 != strings.Contains(rows[0], "\x1b[2;") {
			t.Errorf("%s: faint only in 16 colours: %q", n, rows[0])
		}
	}
}
