package theme

import (
	"image/color"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func rgbOf(t *testing.T, c color.Color) (uint8, uint8, uint8) {
	t.Helper()
	tc, ok := c.(ansi.TrueColor)
	if !ok {
		t.Fatalf("%v (%T) is not a 24-bit colour", c, c)
	}
	return uint8(tc >> 16), uint8(tc >> 8), uint8(tc)
}

// TestAnsi256 pins Claude Code's palette index of an RGB value (pairs
// seen live in 2.1.358: the same screen in 24-bit and in 256 colours).
func TestAnsi256(t *testing.T) {
	for _, c := range []struct {
		r, g, b uint8
		want    uint8
	}{
		{168, 168, 168, 248}, {136, 136, 136, 244}, {80, 80, 80, 239}, {95, 95, 95, 240}, {138, 138, 138, 245},
		{175, 175, 175, 248}, {255, 255, 255, 231}, {0, 0, 0, 16}, {240, 240, 240, 255}, {232, 232, 232, 254},
		{50, 50, 50, 236}, {177, 185, 249, 153}, {78, 186, 101, 114}, {255, 107, 128, 211}, {255, 193, 7, 220},
		{175, 135, 255, 147}, {72, 150, 140, 73}, {253, 93, 177, 211}, {215, 119, 87, 174}, {235, 159, 127, 216},
		{135, 0, 255, 129}, {128, 76, 0, 130}, {217, 0, 128, 163}, {76, 76, 238, 63}, {25, 122, 59, 29},
		{171, 0, 63, 125}, {0, 76, 76, 23}, {250, 245, 250, 231}, {178, 76, 51, 131}, {153, 204, 255, 153},
		{51, 157, 255, 75}, {60, 157, 255, 75}, {255, 102, 102, 210}, {255, 204, 0, 220}, {102, 153, 153, 109},
		{255, 153, 51, 215}, {25, 76, 248, 27}, {0, 25, 128, 19}, {133, 0, 0, 124}, {178, 76, 0, 130},
		{45, 76, 90, 60}, {0, 25, 180, 20}, {133, 127, 189, 140}, {128, 25, 163, 127},
	} {
		if got := Ansi256(c.r, c.g, c.b); got != c.want {
			t.Errorf("Ansi256(%d,%d,%d) = %d, Claude Code draws %d", c.r, c.g, c.b, got, c.want)
		}
	}
}

// TestTrueColorTables: the RGB table of a theme and its 256-colour table
// say the same colours. Claude Code draws a theme token's RGB value on a
// 256-colour terminal as Ansi256 of it, so every RGB value here must
// give the index the 256-colour theme has for that token. A diff's bands
// and gutters are the highlighter's: it has a palette table of its own
// (rgb(20,110,45) is 22 there, not 29), measured live like the RGB one.
func TestTrueColorTables(t *testing.T) {
	own := map[Token]bool{DiffAddedBg: true, DiffAddedMarker: true, DiffAddedWord: true, DiffRemovedBg: true, DiffRemovedMarker: true, DiffRemovedWord: true}
	for _, name := range []string{"dark", "light", "dark-daltonized", "light-daltonized"} {
		t256, _ := BuiltinFor(name, false)
		trgb, _ := BuiltinFor(name, true)
		if t256.TrueColor || !trgb.TrueColor {
			t.Fatalf("%s: TrueColor flags %v, %v", name, t256.TrueColor, trgb.TrueColor)
		}
		if t256.Gen() == trgb.Gen() {
			t.Errorf("%s: the two depths share a generation (render caches would mix them)", name)
		}
		table := rgbTables[name]
		if len(table) < 19 {
			t.Fatalf("%s: only %d tokens have RGB values", name, len(table))
		}
		for tok := Token(0); tok < numTokens; tok++ {
			a, b := t256.Spec(tok), trgb.Spec(tok)
			c, has := table[tok]
			if !has {
				if a != b {
					t.Errorf("%s %s: no RGB value, yet %+v became %+v", name, tok, a, b)
				}
				continue
			}
			check := func(what string, idx, rgb color.Color) {
				if rgb == nil {
					return
				}
				r, g, bl := rgbOf(t, rgb)
				ix, ok := idx.(ansi.IndexedColor)
				if !ok {
					t.Errorf("%s %s %s: the 256-colour table has %v", name, tok, what, idx)
					return
				}
				if want := Ansi256(r, g, bl); !own[tok] && uint8(ix) != want {
					t.Errorf("%s %s %s: rgb(%d,%d,%d) is drawn as %d on 256 colours, the table has %d", name, tok, what, r, g, bl, want, uint8(ix))
				}
			}
			if c.fg != nil {
				check("fg", a.FG, b.FG)
				if b.FG != c.fg {
					t.Errorf("%s %s: fg %v, want %v", name, tok, b.FG, c.fg)
				}
			} else if a.FG != b.FG {
				t.Errorf("%s %s: fg changed with no RGB value", name, tok)
			}
			if c.bg != nil {
				check("bg", a.BG, b.BG)
				if b.BG != c.bg {
					t.Errorf("%s %s: bg %v, want %v", name, tok, b.BG, c.bg)
				}
			} else if a.BG != b.BG {
				t.Errorf("%s %s: bg changed with no RGB value", name, tok)
			}
			// Attributes are the same at both depths.
			a.FG, a.BG, b.FG, b.BG = nil, nil, nil, nil
			if a != b {
				t.Errorf("%s %s: attributes differ: %+v, %+v", name, tok, a, b)
			}
		}
	}
}

// TestUseTrueColor: the switch decides what Builtin, Resolve and a
// custom theme's base give; the ANSI themes and NO_COLOR have no RGB.
func TestUseTrueColor(t *testing.T) {
	defer UseTrueColor(false)
	want := rgb(177, 185, 249)
	for _, on := range []bool{false, true} {
		UseTrueColor(on)
		if TrueColorOn() != on {
			t.Fatal("TrueColorOn")
		}
		th, _ := Builtin("dark")
		if got := th.Spec(Suggestion).FG; (got == want) != on {
			t.Errorf("UseTrueColor(%v): Builtin dark suggestion = %v", on, got)
		}
		rt, err := Resolve("dark", "", false)
		if err != nil || rt.TrueColor != on {
			t.Errorf("UseTrueColor(%v): Resolve gives TrueColor=%v (%v)", on, rt.TrueColor, err)
		}
		// Derived themes keep the depth.
		if hc := th.WithHighContrast(); hc.TrueColor != on {
			t.Errorf("UseTrueColor(%v): high contrast lost the depth", on)
		}
		if ov := th.WithOverrides("x", map[Token]Spec{Accent: {FG: c(1)}}); ov.TrueColor != on || (ov.Spec(Suggestion).FG == want) != on {
			t.Errorf("UseTrueColor(%v): an override lost the depth", on)
		}
		for _, name := range []string{"ansi16", "light-ansi"} {
			at, _ := Builtin(name)
			a0, _ := BuiltinFor(name, false)
			if at.TrueColor {
				t.Errorf("%s: an ANSI theme has no RGB table", name)
			}
			for tok := Token(0); tok < numTokens; tok++ {
				if at.Spec(tok) != a0.Spec(tok) {
					t.Errorf("UseTrueColor(%v) %s %s: %+v, want %+v", on, name, tok, at.Spec(tok), a0.Spec(tok))
				}
			}
		}
		nc, _ := Resolve("dark", "", true)
		for tok := Token(0); tok < numTokens; tok++ {
			if sp := nc.Spec(tok); sp.FG != nil || sp.BG != nil {
				t.Fatalf("UseTrueColor(%v): NO_COLOR theme has a colour for %s", on, tok)
			}
		}
	}
	// sxh's own colours and the owner's prompt band stay as they are.
	UseTrueColor(true)
	th, _ := Builtin("dark")
	d0, _ := BuiltinFor("dark", false)
	for _, tok := range []Token{Accent, AccentShimmer, UserMessageBg, RateFill, ThinkRamp1} {
		if th.Spec(tok) != d0.Spec(tok) {
			t.Errorf("%s changed on a 24-bit terminal: %+v", tok, th.Spec(tok))
		}
	}
}

// TestAnsiThemesAsClaudeCode pins the values Claude Code 2.1.358 draws in
// its dark-ansi and light-ansi themes (live).
func TestAnsiThemesAsClaudeCode(t *testing.T) {
	dark, _ := Builtin("ansi16")
	light, _ := Builtin("light-ansi")
	for _, c := range []struct {
		tok         Token
		dark, light Spec
	}{
		{Subtle, Spec{FG: ansi.White, Faint: true}, Spec{FG: ansi.BrightBlack}},
		{Rule, Spec{FG: ansi.White}, Spec{FG: ansi.White}},
		{RuleDashed, Spec{FG: ansi.White}, Spec{FG: ansi.BrightBlack}},
		{TextStrong, Spec{FG: ansi.BrightWhite}, Spec{FG: ansi.Black}},
		{Suggestion, Spec{FG: ansi.BrightBlue}, Spec{FG: ansi.Blue}},
		{Success, Spec{FG: ansi.BrightGreen}, Spec{FG: ansi.Green}},
		{Error, Spec{FG: ansi.BrightRed}, Spec{FG: ansi.Red}},
		{Stall, Spec{FG: ansi.BrightRed}, Spec{FG: ansi.Red}},
		{Warning, Spec{FG: ansi.BrightYellow}, Spec{FG: ansi.Yellow}},
		{ModeAuto, Spec{FG: ansi.BrightYellow}, Spec{FG: ansi.Yellow}},
		{ModeAcceptEdits, Spec{FG: ansi.BrightMagenta}, Spec{FG: ansi.Magenta}},
		{ModePlan, Spec{FG: ansi.BrightCyan}, Spec{FG: ansi.Cyan}},
		{ModeManual, Spec{FG: ansi.White}, Spec{FG: ansi.BrightBlack}},
		{ShellBorder, Spec{FG: ansi.BrightMagenta}, Spec{FG: ansi.Magenta}},
		{UserMessageBg, Spec{FG: ansi.BrightWhite, BG: ansi.BrightBlack}, Spec{FG: ansi.Black, BG: ansi.White}},
		{BashMessageBg, Spec{FG: ansi.BrightWhite, BG: ansi.Black}, Spec{FG: ansi.Black, BG: ansi.BrightWhite}},
		{DiffContext, Spec{FG: ansi.White, Faint: true}, Spec{FG: ansi.Black, Faint: true}},
		{DiffAddedMarker, Spec{FG: ansi.BrightGreen}, Spec{FG: ansi.BrightGreen}},
		{DiffRemovedMarker, Spec{FG: ansi.BrightRed}, Spec{FG: ansi.BrightRed}},
	} {
		if got := dark.Spec(c.tok); got != c.dark {
			t.Errorf("dark-ansi %s = %+v, want %+v", c.tok, got, c.dark)
		}
		if got := light.Spec(c.tok); got != c.light {
			t.Errorf("light-ansi %s = %+v, want %+v", c.tok, got, c.light)
		}
	}
}

// TestThemes256AsClaudeCode pins the indexes Claude Code 2.1.358 draws on
// a 256-colour terminal where sxh had the nearest palette colour.
func TestThemes256AsClaudeCode(t *testing.T) {
	for name, want := range map[string]map[Token]uint8{
		"dark":             {Stall: 211, Error: 211, Success: 114, ModePlan: 73},
		"light":            {ModeAcceptEdits: 129, Warning: 130, ModeAuto: 130, ShellBorder: 163, RuleDashed: 248, TextStrong: 16, Stall: 125},
		"dark-daltonized":  {Success: 75, Error: 210, ModePlan: 109, ShellBorder: 75, Stall: 210, Warning: 220},
		"light-daltonized": {Success: 19, Error: 124, ModePlan: 60, ShellBorder: 20, Stall: 124, ModeAcceptEdits: 129, Suggestion: 27},
	} {
		th, _ := BuiltinFor(name, false)
		for tok, idx := range want {
			if got := th.Spec(tok).FG; got != ansi.IndexedColor(idx) {
				t.Errorf("%s %s = %v, want %d", name, tok, got, idx)
			}
		}
	}
	l, _ := BuiltinFor("light", false)
	if l.Spec(BashMessageBg).BG != ansi.IndexedColor(231) {
		t.Errorf("light \"!\" band = %v, want 231", l.Spec(BashMessageBg).BG)
	}
}

// Bold over a dim spec is bold alone (the ANSI themes' grey text is dim).
func TestMergeBoldOverDim(t *testing.T) {
	th, _ := Builtin("ansi16")
	got := th.Spec(Subtle).Merge(Spec{Bold: true})
	if !got.Bold || got.Faint || got.FG != ansi.White {
		t.Errorf("bold over the dim grey = %+v, want white and bold", got)
	}
	if both := (Spec{Faint: true}).Merge(Spec{Bold: true, Faint: true}); !both.Bold || !both.Faint {
		t.Errorf("an overlay that asks for both keeps both: %+v", both)
	}
	if dim := (Spec{Bold: true}).Merge(Spec{Faint: true}); !dim.Bold || !dim.Faint {
		t.Errorf("dim over bold keeps both: %+v", dim)
	}
}
