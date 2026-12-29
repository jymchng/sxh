package theme

import (
	"sync/atomic"

	"github.com/charmbracelet/x/ansi"
)

// Claude Code keeps one RGB value per theme token and draws it as it is
// on a terminal it takes for 24-bit colour; on a 256-colour terminal it
// draws the palette index chalk makes of it (Ansi256). sxh's themes are
// the 256-colour tables (builtins.go); the RGB tables here stand in for
// them when UseTrueColor is on, which the launcher sets from
// term.Caps.TrueColor (Claude Code's own rules for COLORTERM, TERM,
// TERM_PROGRAM, FORCE_COLOR, NO_COLOR and tmux).
//
// The values were read from Claude Code 2.1.358 running in each theme on
// a 24-bit terminal, the same screens captured in 256 colours beside
// them (docs/cc-parity/captures/cc-2.1.358/colours). A token with no
// value here was not seen (or is sxh's own colour): it keeps its
// 256-colour index on a 24-bit terminal too.

var trueColor atomic.Bool

// UseTrueColor makes Builtin (and so Resolve and Load) return the themes
// with their RGB tables. It is set once at start-up; themes made before
// keep what they were made with.
func UseTrueColor(on bool) { trueColor.Store(on) }

// TrueColorOn reports UseTrueColor's state.
func TrueColorOn() bool { return trueColor.Load() }

// rgb is a 24-bit colour.
func rgb(r, g, b uint8) ansi.Color {
	return ansi.TrueColor(uint32(r)<<16 | uint32(g)<<8 | uint32(b))
}

// Ansi256 is the palette index Claude Code draws an RGB value with on a
// 256-colour terminal (chalk's conversion: a grey goes to the grey ramp,
// 16 below 8 and 231 above 248; anything else to the 6x6x6 cube, each
// channel rounded on its own). It is not the nearest palette colour:
// rgb(135,0,255) is index 93 exactly and is drawn as 129.
func Ansi256(r, g, b uint8) uint8 {
	if r == g && g == b {
		switch {
		case r < 8:
			return 16
		case r > 248:
			return 231
		}
		return uint8(roundHalfUp(float64(r-8)/247*24)) + 232
	}
	cube := func(v uint8) int { return roundHalfUp(float64(v) / 255 * 5) }
	return uint8(16 + 36*cube(r) + 6*cube(g) + cube(b))
}

// roundHalfUp is JavaScript's Math.round for positive numbers.
func roundHalfUp(f float64) int { return int(f + 0.5) }

// tc is one token's 24-bit colours (nil: as in the 256-colour table).
type tc struct{ fg, bg ansi.Color }

func fg(r, g, b uint8) tc { return tc{fg: rgb(r, g, b)} }
func bg(r, g, b uint8) tc { return tc{bg: rgb(r, g, b)} }

// withRGB returns the theme with its RGB table laid over the 256-colour
// one. The ANSI themes have none: Claude Code draws them with the 16
// colours on every terminal.
func (t *Theme) withRGB() *Theme {
	table := rgbTables[t.Name]
	if t.ANSI16 || t.NoColor || table == nil {
		return t
	}
	specs := t.specs
	for tok, c := range table {
		if c.fg != nil {
			specs[tok].FG = c.fg
		}
		if c.bg != nil {
			specs[tok].BG = c.bg
		}
	}
	nt := newTheme(t.Name, t.Dark, specs)
	nt.HighContrast, nt.TrueColor = t.HighContrast, true
	return nt
}

// BuiltinFor is Builtin with the colour depth given instead of
// UseTrueColor's.
func BuiltinFor(name string, truecolor bool) (*Theme, bool) {
	t, ok := builtin256(name)
	if ok && truecolor {
		t = t.withRGB()
	}
	return t, ok
}

// rgbTables holds, per theme, the tokens Claude Code 2.1.358 was seen to
// draw and their RGB values. Accent, AccentShimmer, the rate bar and the
// thinking ramp are sxh's own colours (plan A1) and the prompt band is
// the owner's softer one: they have no entry.
var rgbTables = map[string]map[Token]tc{
	"dark": {
		TextStrong:        fg(255, 255, 255),
		Subtle:            fg(168, 168, 168),
		ModeManual:        fg(168, 168, 168),
		Rule:              fg(136, 136, 136),
		RuleDashed:        fg(80, 80, 80),
		Suggestion:        fg(177, 185, 249),
		Success:           fg(78, 186, 101),
		Error:             fg(255, 107, 128),
		Stall:             fg(255, 107, 128),
		Warning:           fg(255, 193, 7),
		ModeAuto:          fg(255, 193, 7),
		ModeAcceptEdits:   fg(175, 135, 255),
		ModePlan:          fg(72, 150, 140),
		ShellBorder:       fg(253, 93, 177),
		DiffAddedBg:       bg(2, 40, 0),
		DiffAddedMarker:   fg(120, 225, 120),
		DiffAddedWord:     bg(4, 71, 0),
		DiffRemovedBg:     bg(61, 1, 0),
		DiffRemovedMarker: fg(225, 115, 115),
		DiffRemovedWord:   bg(92, 2, 0),
	},
	"light": {
		TextStrong:        fg(0, 0, 0),
		Subtle:            fg(95, 95, 95),
		ModeManual:        fg(95, 95, 95),
		Rule:              fg(138, 138, 138),
		RuleDashed:        fg(175, 175, 175),
		Suggestion:        fg(76, 76, 238),
		Success:           fg(25, 122, 59),
		Error:             fg(171, 0, 63),
		Warning:           fg(128, 76, 0),
		ModeAuto:          fg(128, 76, 0),
		ModeAcceptEdits:   fg(135, 0, 255),
		ModePlan:          fg(0, 76, 76),
		Stall:             fg(171, 0, 63),
		ShellBorder:       fg(217, 0, 128),
		BashMessageBg:     bg(250, 245, 250),
		DiffAddedBg:       bg(220, 255, 220),
		DiffAddedMarker:   fg(20, 110, 45),
		DiffAddedWord:     bg(178, 255, 178),
		DiffRemovedBg:     bg(255, 220, 220),
		DiffRemovedMarker: fg(185, 20, 35),
		DiffRemovedWord:   bg(255, 199, 199),
	},
	"dark-daltonized": {
		TextStrong:        fg(255, 255, 255),
		Subtle:            fg(168, 168, 168),
		ModeManual:        fg(168, 168, 168),
		Rule:              fg(136, 136, 136),
		RuleDashed:        fg(80, 80, 80),
		Suggestion:        fg(153, 204, 255),
		Success:           fg(51, 157, 255),
		Error:             fg(255, 102, 102),
		Stall:             fg(255, 102, 102),
		Warning:           fg(255, 204, 0),
		ModeAuto:          fg(255, 204, 0),
		ModeAcceptEdits:   fg(175, 135, 255),
		ModePlan:          fg(102, 153, 153),
		ShellBorder:       fg(60, 157, 255),
		DiffAddedBg:       bg(0, 27, 41),
		DiffAddedMarker:   fg(81, 160, 200),
		DiffAddedWord:     bg(0, 48, 71),
		DiffRemovedBg:     bg(61, 1, 0),
		DiffRemovedMarker: fg(225, 115, 115),
		DiffRemovedWord:   bg(92, 2, 0),
	},
	"light-daltonized": {
		TextStrong:        fg(0, 0, 0),
		Subtle:            fg(95, 95, 95),
		ModeManual:        fg(95, 95, 95),
		Rule:              fg(138, 138, 138),
		RuleDashed:        fg(175, 175, 175),
		Suggestion:        fg(25, 76, 248),
		Success:           fg(0, 25, 128),
		Error:             fg(133, 0, 0),
		Stall:             fg(133, 0, 0),
		Warning:           fg(178, 76, 0),
		ModeAuto:          fg(178, 76, 0),
		ModeAcceptEdits:   fg(135, 0, 255),
		ModePlan:          fg(45, 76, 90),
		ShellBorder:       fg(0, 25, 180),
		BashMessageBg:     bg(250, 245, 250),
		DiffAddedBg:       bg(219, 237, 255),
		DiffAddedMarker:   fg(36, 87, 138),
		DiffAddedWord:     bg(179, 217, 255),
		DiffRemovedBg:     bg(255, 220, 220),
		DiffRemovedMarker: fg(185, 20, 35),
		DiffRemovedWord:   bg(255, 199, 199),
	},
}
