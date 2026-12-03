package theme

import "testing"

// Every theme draws user prompts on a band with its own text colour
// (REND-02; Claude Code draws rgb(55,55,55), sxh a darker 235, owner choice), the
// 16-colour themes included: TERM=xterm selects ansi16, and a band left
// to downsampling would vanish. NO_COLOR drops the band; the prompt glyph
// is bold instead (transcript.TestUserPromptBandEveryTheme).
func TestUserBandInEveryTheme(t *testing.T) {
	names := append(Names(), "light-ansi", "dark-ansi", "ansi")
	for _, n := range names {
		base, ok := Builtin(n)
		if !ok {
			t.Fatalf("builtin %q missing", n)
		}
		for _, th := range []*Theme{base, base.WithHighContrast()} {
			sp := th.Spec(UserMessageBg)
			if sp.BG == nil || sp.FG == nil {
				t.Errorf("%s (high contrast %v): user band %+v needs both a background and a text colour", n, th.HighContrast, sp)
			}
			if sp.BG == sp.FG {
				t.Errorf("%s: user band text and background are the same colour", n)
			}
			if sub := th.Spec(Subtle).FG; !th.ANSI16 && sub == sp.BG {
				t.Errorf("%s: subtle text (queued prompts) is invisible on the band", n)
			}
		}
		if sp := base.WithNoColor().Spec(UserMessageBg); !sp.IsZero() {
			t.Errorf("%s under NO_COLOR: band %+v, want none", n, sp)
		}
	}
	dark, _ := Builtin("ansi16")
	light, _ := Builtin("light-ansi")
	if dark.Spec(UserMessageBg) == light.Spec(UserMessageBg) {
		t.Error("light-ansi uses the dark 16-colour band")
	}
}
