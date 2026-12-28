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
	ansiZero := map[Token]bool{Text: true, DiffAddedBg: true, DiffRemovedBg: true, UserMessageBg: true,
		DiffAddedWord: true, DiffRemovedWord: true} // no word emphasis on the ANSI themes (Claude Code 2.1.358, live)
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

// AGENT-18: the agent colours are Claude Code 2.1.337's, per theme
// (red, blue, green, yellow, purple, orange, pink, cyan).
func TestAgentColoursAsClaudeCode(t *testing.T) {
	want := map[string][8]ansi.Color{
		"dark":             {c(160), c(68), c(35), c(172), c(103), c(173), c(168), c(31)},
		"light":            {c(160), c(68), c(35), c(172), c(103), c(173), c(168), c(31)},
		"dark-daltonized":  {c(203), c(75), c(83), c(227), c(135), c(215), c(212), c(80)},
		"light-daltonized": {c(160), c(26), c(40), c(220), c(90), c(208), c(205), c(37)},
		"dark-ansi":        {ansi.BrightRed, ansi.BrightBlue, ansi.BrightGreen, ansi.BrightYellow, ansi.BrightMagenta, ansi.BrightRed, ansi.BrightMagenta, ansi.BrightCyan},
		"light-ansi":       {ansi.Red, ansi.Blue, ansi.Green, ansi.Yellow, ansi.Magenta, ansi.BrightRed, ansi.BrightMagenta, ansi.Cyan},
	}
	for name, cols := range want {
		th, _ := Builtin(name)
		for i, col := range cols {
			if got := th.Spec(Agents[i]).FG; got != col {
				t.Errorf("%s %s: %v, want %v", name, AgentColorNames[i], got, col)
			}
		}
	}
	if tok, ok := AgentColor("purple"); !ok || tok != Agent5 || tok.String() != "purple_FOR_SUBAGENTS_ONLY" {
		t.Fatalf("purple: %v %v", tok, ok)
	}
	if _, ok := AgentColor("teal"); ok {
		t.Fatal("teal is no agent colour")
	}
	if tok, ok := ParseToken("agent3"); !ok || tok != Agent3 {
		t.Fatal("the old agent3 name no longer parses")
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
