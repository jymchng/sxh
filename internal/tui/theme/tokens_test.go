package theme

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestEveryTokenInEveryTheme verifies all built-in themes token by token:
// 256-colour themes style everything except Text; ANSI themes may leave
// only background bands to the terminal (the +/- markers and the prompt
// glyph carry those signals), and use only the 16 named colours.
func TestEveryTokenInEveryTheme(t *testing.T) {
	ansiZero := map[Token]bool{Text: true, DiffAddedBg: true, DiffRemovedBg: true, UserMessageBg: true}
	for _, name := range []string{"dark", "light", "dark-daltonized", "light-daltonized", "ansi16", "light-ansi"} {
		th, ok := Builtin(name)
		if !ok {
			t.Fatalf("missing built-in %s", name)
		}
		for i := 0; i < NumTokens; i++ {
			tok := Token(i)
			zero := th.Spec(tok).IsZero()
			switch {
			case tok == Text && !zero:
				t.Errorf("%s: text must stay the terminal default", name)
			case th.ANSI16 && ansiZero[tok]:
			case tok != Text && zero:
				t.Errorf("%s: token %s has no style", name, tok)
			}
			if !th.ANSI16 {
				continue
			}
			for _, c := range []ansi.Color{th.Spec(tok).FG, th.Spec(tok).BG} {
				if c == nil {
					continue
				}
				if _, basic := c.(ansi.BasicColor); !basic {
					t.Errorf("%s: %s uses %T outside the 16 named colours", name, tok, c)
				}
			}
		}
	}
	for i := 0; i < NumTokens; i++ {
		if tok, ok := ParseToken(Token(i).String()); !ok || tok != Token(i) {
			t.Errorf("token %d name %q does not round-trip", i, Token(i).String())
		}
	}
}

func TestDaltonizedAgentsAvoidRedGreen(t *testing.T) {
	dark, _ := Builtin("dark")
	for _, name := range []string{"dark-daltonized", "light-daltonized"} {
		th, _ := Builtin(name)
		for _, tok := range Agents {
			if c, ok := th.Spec(tok).FG.(ansi.IndexedColor); ok && (c == 167 || c == 114 || c == 160 || c == 28) {
				t.Errorf("%s: %s uses red/green %d", name, tok, c)
			}
		}
		if th.Spec(Agent1) == dark.Spec(Agent1) {
			t.Errorf("%s keeps the red agent colour", name)
		}
	}
}

func TestHighContrastOverlay(t *testing.T) {
	dark, _ := Builtin("dark")
	hc := dark.WithHighContrast()
	if !hc.HighContrast || hc.Gen() == dark.Gen() {
		t.Fatal("overlay must produce a new theme value")
	}
	if hc.Spec(Subtle).FG != ansi.IndexedColor(250) || hc.Spec(Rule).FG != ansi.IndexedColor(250) || hc.Spec(RuleDashed).FG != ansi.IndexedColor(244) {
		t.Errorf("dark hc subtle/rule/dashed = %v %v %v", hc.Spec(Subtle).FG, hc.Spec(Rule).FG, hc.Spec(RuleDashed).FG)
	}
	if hc.Spec(DiffAddedBg).BG != ansi.IndexedColor(28) || hc.Spec(DiffRemovedBg).BG != ansi.IndexedColor(88) {
		t.Error("dark hc diff backgrounds")
	}
	if !hc.Spec(Suggestion).Bold || !hc.Spec(Suggestion).Underline {
		t.Error("selected rows must also be bold and underlined")
	}
	light, _ := Builtin("light")
	if lh := light.WithHighContrast(); lh.Spec(Subtle).FG != ansi.IndexedColor(240) {
		t.Errorf("light hc subtle = %v", lh.Spec(Subtle).FG)
	}
	a, _ := Builtin("ansi16")
	if a.WithHighContrast() != a {
		t.Error("ANSI themes follow the terminal palette")
	}
	if !hc.WithNoColor().HighContrast {
		t.Error("NO_COLOR must keep the flag")
	}
}

func TestColorful(t *testing.T) {
	dark, _ := Builtin("dark")
	a, _ := Builtin("ansi16")
	if !dark.Colorful() || a.Colorful() || dark.WithNoColor().Colorful() {
		t.Fatal("Colorful: dark true, ansi16 false, NO_COLOR false")
	}
}

func TestLoadSuggestsTokenNames(t *testing.T) {
	dir := t.TempDir()
	p := writeTheme(t, dir, "typo", `{"base":"dark","overrides":{"acent":"#ff0000","subtel":"ansi256(250)"}}`)
	_, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), `unknown token "acent" (did you mean "accent"?)`) ||
		!strings.Contains(err.Error(), `(did you mean "subtle"?)`) {
		t.Fatalf("err = %v", err)
	}
	p = writeTheme(t, dir, "badbase", `{"base":"drak"}`)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), `unknown base "drak" (use one of dark, light`) {
		t.Fatalf("base err = %v", err)
	}
	p = writeTheme(t, dir, "far", `{"base":"dark","overrides":{"zzzzzzzzzz":"#fff"}}`)
	if _, err := Load(p); err == nil || strings.Contains(err.Error(), "did you mean") {
		t.Fatalf("no suggestion expected: %v", err)
	}
	// A valid file with new tokens applies them.
	p = writeTheme(t, dir, "ok", `{"base":"light","overrides":{"thinkingRamp5":{"fg":"ansi256(160)","bold":true},"agent3":"ansi:cyan"}}`)
	th, err := Load(p)
	if err != nil || th.Spec(ThinkRamp5).FG != ansi.IndexedColor(160) || !th.Spec(ThinkRamp5).Bold || th.Spec(Agent3).FG != ansi.Cyan {
		t.Fatalf("custom new tokens: %v %+v", err, th.Spec(ThinkRamp5))
	}
}
