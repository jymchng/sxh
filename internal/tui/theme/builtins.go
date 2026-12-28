package theme

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// c is shorthand for a 256-colour index.
func c(n uint8) ansi.Color { return ansi.IndexedColor(n) }

// Values from design §3.1 (dark observed in Claude Code captures; the
// others proposed with the same roles and contrast targets). Accent is
// sxh's amber (plan A1).
func darkSpecs() [numTokens]Spec {
	var s [numTokens]Spec
	s[Accent] = Spec{FG: c(179)}
	s[AccentShimmer] = Spec{FG: c(222)}
	s[Text] = Spec{}
	s[TextStrong] = Spec{FG: c(231)}
	// Claude Code 2.1.348 raised the dark themes' gray text ("inactive")
	// from rgb(153,153,153) to rgb(168,168,168), 248 (live 2.1.351,
	// captures/cc-2.1.351/tui/theme-*).
	s[Subtle] = Spec{FG: c(248)}
	s[Rule] = Spec{FG: c(244)}
	s[RuleDashed] = Spec{FG: c(239)}
	s[Suggestion] = Spec{FG: c(153)}
	s[Link] = Spec{FG: ansi.BrightBlue, Underline: true}
	s[Success] = Spec{FG: c(114)}
	s[Error] = Spec{FG: c(211)}
	s[Warning] = Spec{FG: c(220)}
	s[ModeAuto] = Spec{FG: c(220)}
	s[ModeAcceptEdits] = Spec{FG: c(147)}
	s[ModePlan] = Spec{FG: c(73)}
	s[ModeManual] = Spec{FG: c(248)}
	s[ShellBorder] = Spec{FG: c(211)}
	s[DiffAddedBg] = Spec{BG: c(22)}
	s[DiffAddedMarker] = Spec{FG: c(114)} // Claude Code 2.1.358, live: 114 on 22, 174 on 52
	s[DiffAddedWord] = Spec{BG: c(28)}
	s[DiffRemovedBg] = Spec{BG: c(52)}
	s[DiffRemovedMarker] = Spec{FG: c(174)}
	s[DiffRemovedWord] = Spec{BG: c(52)} // the band's own colour in 256 colours
	s[DiffContext] = Spec{Faint: true}
	// The user band: Claude Code draws prompts on rgb(55,55,55) (about
	// 237); sxh uses a softer 236 with light-grey text (owner: "fade the
	// highlight, it is a bit too bright", 2026-12-03).
	s[UserMessageBg] = Spec{FG: c(252), BG: c(235)}
	// The "!" band, a shade lighter than the prompt band (Claude Code:
	// rgb(65,60,65) against rgb(55,55,55)).
	s[BashMessageBg] = Spec{FG: c(252), BG: c(236)}
	// Claude Code: rgb(122,180,232) and rgb(215,119,87).
	s[BriefLabelYou] = Spec{FG: c(110)}
	s[Background] = Spec{FG: c(44)}
	s[DiffPanelBg] = Spec{BG: c(235)}
	s[IDE] = Spec{FG: c(74)}
	s[BriefLabelClaude] = Spec{FG: c(173)}
	s[SelectionBg] = Spec{BG: c(24)}
	s[SearchCurrent] = Spec{FG: c(16), BG: c(220)}
	s[Stall] = Spec{FG: c(211)} // Claude Code 2.1.358: its error colour, rgb(255,107,128), drawn as 211 (live)
	// Thinking escalation 180 → 179 → 215 → 215 bold → 220 bold [O].
	s[ThinkRamp1] = Spec{FG: c(180)}
	s[ThinkRamp2] = Spec{FG: c(179)}
	s[ThinkRamp3] = Spec{FG: c(215)}
	s[ThinkRamp4] = Spec{FG: c(215), Bold: true}
	s[ThinkRamp5] = Spec{FG: c(220), Bold: true}
	s[PulseLow] = Spec{FG: c(246)}
	s[PulseHigh] = Spec{FG: c(250)}
	s[CompactShimmer] = Spec{FG: c(147)}
	s[CompactShimmerHi] = Spec{FG: c(153)}
	ccAgents(&s)
	s[RateFill] = Spec{FG: c(179)}
	s[RateEmpty] = Spec{FG: c(239)}
	ansiCode(&s)
	return s
}

// ccAgents sets the agent colours of Claude Code 2.1.337's dark and
// light themes (the same in both): rgb(220,38,38), rgb(106,155,204),
// rgb(22,163,74), rgb(202,138,4), rgb(130,125,189), rgb(217,119,87),
// rgb(196,102,134), rgb(8,145,178), as their nearest 256-colour indexes.
func ccAgents(s *[numTokens]Spec) { agents(s, 160, 68, 35, 172, 103, 173, 168, 31) }

// agents sets the eight agent colours.
func agents(s *[numTokens]Spec, idx ...uint8) {
	for i, n := range idx {
		s[Agents[i]] = Spec{FG: c(n)}
	}
}

// lightSpecs: the coloured words and gray text are Claude Code 2.1.358's
// light theme as it draws them on a 256-colour terminal (live,
// captures/cc-2.1.358/colours; the RGB values are in truecolor.go):
// inactive 240, suggestion and permission 63, success 29, error 125,
// warning and auto mode 130, accept edits 129, plan mode 23, the "!"
// border 163, dashed rules 248, the assistant's bullet 16. These are
// chalk's indexes (Ansi256), not the nearest palette colours: accept
// edits is rgb(135,0,255), index 93 exactly, and is drawn as 129.
func lightSpecs() [numTokens]Spec {
	var s [numTokens]Spec
	s[Accent] = Spec{FG: c(136)}
	s[AccentShimmer] = Spec{FG: c(172)}
	s[Text] = Spec{}
	s[TextStrong] = Spec{FG: c(16)}
	// Claude Code 2.1.358 on a 256-colour terminal (live): grey text
	// 240, the prompt's rules 245.
	s[Subtle] = Spec{FG: c(240)}
	s[Rule] = Spec{FG: c(245)}
	s[RuleDashed] = Spec{FG: c(248)}
	s[Suggestion] = Spec{FG: c(63)}
	s[Link] = Spec{FG: c(26), Underline: true}
	s[Success] = Spec{FG: c(29)}
	s[Error] = Spec{FG: c(125)}
	s[Warning] = Spec{FG: c(130)}
	s[ModeAuto] = Spec{FG: c(130)}
	s[ModeAcceptEdits] = Spec{FG: c(129)}
	s[ModePlan] = Spec{FG: c(23)}
	s[ModeManual] = Spec{FG: c(240)}
	s[ShellBorder] = Spec{FG: c(163)}
	s[DiffAddedBg] = Spec{BG: c(194)}
	s[DiffAddedMarker] = Spec{FG: c(22)} // Claude Code 2.1.358, live: 22 on 194, 124 on 224
	s[DiffAddedWord] = Spec{BG: c(157)}
	s[DiffRemovedBg] = Spec{BG: c(224)}
	s[DiffRemovedMarker] = Spec{FG: c(124)}
	s[DiffRemovedWord] = Spec{BG: c(224)}
	s[DiffContext] = Spec{Faint: true}
	s[UserMessageBg] = Spec{FG: c(237), BG: c(255)}
	// Claude Code's "!" band is rgb(250,245,250), drawn as 231.
	s[BashMessageBg] = Spec{FG: c(237), BG: c(231)}
	// Claude Code: rgb(37,99,235) and rgb(215,119,87).
	s[BriefLabelYou] = Spec{FG: c(27)}
	s[Background] = Spec{FG: c(30)}
	s[DiffPanelBg] = Spec{BG: c(254)}
	s[IDE] = Spec{FG: c(74)}
	s[BriefLabelClaude] = Spec{FG: c(173)}
	s[SelectionBg] = Spec{BG: c(153)}
	s[SearchCurrent] = Spec{BG: c(220)}
	s[Stall] = Spec{FG: c(125)} // the error colour, as in every theme (live 2.1.358)
	s[ThinkRamp1] = Spec{FG: c(173)}
	s[ThinkRamp2] = Spec{FG: c(172)}
	s[ThinkRamp3] = Spec{FG: c(166)}
	s[ThinkRamp4] = Spec{FG: c(166), Bold: true}
	s[ThinkRamp5] = Spec{FG: c(130), Bold: true}
	s[PulseLow] = Spec{FG: c(243)}
	s[PulseHigh] = Spec{FG: c(239)}
	s[CompactShimmer] = Spec{FG: c(98)}
	s[CompactShimmerHi] = Spec{FG: c(62)}
	ccAgents(&s)
	s[RateFill] = Spec{FG: c(136)}
	s[RateEmpty] = Spec{FG: c(251)}
	ansiCode(&s)
	// On the light themes a keyword of an answer's code is blue (34), not
	// bright blue (Claude Code 2.1.358, live).
	s[CodeKeyword] = Spec{FG: ansi.Blue}
	return s
}

// ansiCode sets the syntax and Markdown tokens shared by every theme: code
// uses the 16 ANSI colours so the user's palette decides the hue
// (observed in Claude Code: keyword 94, function 33, string 31, number 32).
func ansiCode(s *[numTokens]Spec) {
	s[CodeKeyword] = Spec{FG: ansi.BrightBlue}
	s[CodeFunction] = Spec{FG: ansi.Yellow}
	s[CodeString] = Spec{FG: ansi.Red}
	s[CodeNumber] = Spec{FG: ansi.Green}
	s[CodeBuiltin] = Spec{FG: ansi.Cyan}
	s[CodeComment] = Spec{FG: ansi.Green} // Claude Code: green, upright (2.1.358, live)
	s[Heading1] = Spec{Bold: true, Italic: true, Underline: true}
	s[Heading] = Spec{Bold: true}
	s[Quote] = Spec{Italic: true}
}

func daltonize(s [numTokens]Spec, dark bool) [numTokens]Spec {
	if dark {
		// Claude Code 2.1.358 (live): success rgb(51,157,255) 75, error
		// rgb(255,102,102) 210, which a stalled row fades to.
		s[Success] = Spec{FG: c(75)}
		s[Error] = Spec{FG: c(210)}
		s[Stall] = Spec{FG: c(210)}
		s[DiffAddedBg] = Spec{BG: c(17)} // Claude Code 2.1.358, live: 74 on 17, word 24; removed as dark
		s[DiffAddedMarker] = Spec{FG: c(74)}
		s[DiffAddedWord] = Spec{BG: c(24)}
		s[DiffRemovedBg] = Spec{BG: c(52)}
		s[DiffRemovedMarker] = Spec{FG: c(174)}
		s[DiffRemovedWord] = Spec{BG: c(52)}
		// Claude Code's dark-daltonized agent colours: rgb(255,102,102),
		// rgb(102,178,255), rgb(102,255,102), rgb(255,255,102),
		// rgb(178,102,255), rgb(255,178,102), rgb(255,153,204),
		// rgb(102,204,204).
		agents(&s, 203, 75, 83, 227, 135, 215, 212, 80)
		// Claude Code 2.1.358 (live): auto mode and warnings
		// rgb(255,204,0) 220, plan mode rgb(102,153,153) 109, the "!"
		// border rgb(60,157,255) 75.
		s[Warning] = Spec{FG: c(220)}
		s[ModeAuto] = Spec{FG: c(220)}
		s[ModePlan] = Spec{FG: c(109)}
		s[ShellBorder] = Spec{FG: c(75)}
		return s
	}
	// Claude Code 2.1.358's light colorblind-friendly theme on a
	// 256-colour terminal (live): success rgb(0,25,128) 19, suggestion
	// rgb(25,76,248) 27, error rgb(133,0,0) 124, warning and auto mode
	// rgb(178,76,0) 130, plan mode rgb(45,76,90) 60, the "!" border
	// rgb(0,25,180) 20.
	s[Success] = Spec{FG: c(19)}
	s[Suggestion] = Spec{FG: c(27)}
	s[Error] = Spec{FG: c(124)}
	s[Warning] = Spec{FG: c(130)}
	s[ModeAuto] = Spec{FG: c(130)}
	s[ModePlan] = Spec{FG: c(60)}
	s[ShellBorder] = Spec{FG: c(20)}
	s[Stall] = Spec{FG: c(124)}
	s[DiffAddedBg] = Spec{BG: c(195)} // Claude Code 2.1.358, live: 24 on 195, word 153; removed as light
	s[DiffAddedMarker] = Spec{FG: c(24)}
	s[DiffAddedWord] = Spec{BG: c(153)}
	s[DiffRemovedBg] = Spec{BG: c(224)}
	s[DiffRemovedMarker] = Spec{FG: c(124)}
	s[DiffRemovedWord] = Spec{BG: c(224)}
	// Claude Code's light-daltonized agent colours: rgb(204,0,0),
	// rgb(0,102,204), rgb(0,204,0), rgb(255,204,0), rgb(128,0,128),
	// rgb(255,128,0), rgb(255,102,178), rgb(0,178,178).
	agents(&s, 160, 26, 40, 220, 90, 208, 205, 37)
	return s
}

// ansi16Specs are the themes of the 16 ANSI colours, as Claude Code
// 2.1.358 draws its dark-ansi and light-ansi themes (live, the same on
// 256-colour and 24-bit terminals; captures/cc-2.1.358/colours). Dark:
// grey text is white and dim, rules white, the assistant's bullet and a
// prompt's text bright white, the coloured words the bright colours
// (suggestion 94, success 92, error 91, warning and auto mode 93, accept
// edits and the "!" border 95, plan mode 96). Light: grey text bright
// black, rules white and dashed rules bright black, the bullet black,
// the coloured words the plain colours (34, 32, 31, 33, 35, 36).
func ansi16Specs(dark bool) [numTokens]Spec {
	var s [numTokens]Spec
	s[Accent] = Spec{FG: ansi.Yellow}
	s[AccentShimmer] = Spec{FG: ansi.Yellow}
	s[TextStrong] = Spec{FG: ansi.BrightWhite}
	s[Subtle] = Spec{FG: ansi.White, Faint: true}
	s[Rule] = Spec{FG: ansi.White}
	s[RuleDashed] = Spec{FG: ansi.White}
	s[Suggestion] = Spec{FG: ansi.BrightBlue}
	s[Link] = Spec{FG: ansi.BrightBlue, Underline: true}
	s[Success] = Spec{FG: ansi.BrightGreen}
	s[Error] = Spec{FG: ansi.BrightRed}
	s[Warning] = Spec{FG: ansi.BrightYellow}
	s[ModeAuto] = Spec{FG: ansi.BrightYellow}
	s[ModeAcceptEdits] = Spec{FG: ansi.BrightMagenta}
	s[ModePlan] = Spec{FG: ansi.BrightCyan}
	s[ModeManual] = Spec{FG: ansi.White}
	s[ShellBorder] = Spec{FG: ansi.BrightMagenta}
	if !dark {
		s[TextStrong] = Spec{FG: ansi.Black}
		s[Subtle] = Spec{FG: ansi.BrightBlack}
		s[RuleDashed] = Spec{FG: ansi.BrightBlack}
		s[Suggestion] = Spec{FG: ansi.Blue}
		s[Link] = Spec{FG: ansi.Blue, Underline: true}
		s[Success] = Spec{FG: ansi.Green}
		s[Error] = Spec{FG: ansi.Red}
		s[Warning] = Spec{FG: ansi.Yellow}
		s[ModeAuto] = Spec{FG: ansi.Yellow}
		s[ModeAcceptEdits] = Spec{FG: ansi.Magenta}
		s[ModePlan] = Spec{FG: ansi.Cyan}
		s[ModeManual] = Spec{FG: ansi.BrightBlack}
		s[ShellBorder] = Spec{FG: ansi.Magenta}
	}
	s[DiffAddedMarker] = Spec{FG: ansi.BrightGreen} // Claude Code 2.1.358, live: 92 and 91, no band, no word emphasis
	s[DiffAddedWord] = Spec{}
	s[DiffRemovedMarker] = Spec{FG: ansi.BrightRed}
	s[DiffRemovedWord] = Spec{}
	// An unchanged row's number is the text's colour, dim: white, black
	// when light.
	s[DiffContext] = Spec{FG: ansi.White, Faint: true}
	if !dark {
		s[DiffContext] = Spec{FG: ansi.Black, Faint: true}
	}
	// The user band in 16 colours (TERM=xterm, PuTTY, many SSH clients):
	// bright black is the one grey both dark palettes draw distinct from
	// the background; light terminals get white (light grey) with black.
	// The text is bright white, as Claude Code's.
	s[UserMessageBg] = Spec{FG: ansi.BrightWhite, BG: ansi.BrightBlack}
	// Claude Code draws the "!" band on ANSI black (bright white when
	// light).
	s[BashMessageBg] = Spec{FG: ansi.BrightWhite, BG: ansi.Black}
	s[BriefLabelYou] = Spec{FG: ansi.BrightWhite}
	s[Background] = Spec{FG: ansi.BrightCyan}
	s[DiffPanelBg] = Spec{BG: ansi.Black}
	s[IDE] = Spec{FG: ansi.Blue}
	s[BriefLabelClaude] = Spec{FG: ansi.BrightRed}
	if !dark {
		s[BriefLabelYou] = Spec{FG: ansi.Blue}
		s[Background] = Spec{FG: ansi.Cyan}
		s[DiffPanelBg] = Spec{BG: ansi.BrightWhite}
		s[UserMessageBg] = Spec{FG: ansi.Black, BG: ansi.White}
		s[BashMessageBg] = Spec{FG: ansi.Black, BG: ansi.BrightWhite}
	}
	s[SelectionBg] = Spec{Reverse: true}
	s[SearchCurrent] = Spec{Reverse: true, Bold: true}
	s[Stall] = s[Error] // the error colour, as in every theme
	// No colour animation in ANSI-16: the ramp goes accent → yellow →
	// yellow bold, the pulse stays subtle.
	s[ThinkRamp1] = Spec{FG: ansi.Yellow}
	s[ThinkRamp2] = Spec{FG: ansi.Yellow}
	s[ThinkRamp3] = Spec{FG: ansi.BrightYellow}
	s[ThinkRamp4] = Spec{FG: ansi.BrightYellow, Bold: true}
	s[ThinkRamp5] = Spec{FG: ansi.BrightYellow, Bold: true}
	s[PulseLow] = Spec{FG: ansi.BrightBlack}
	s[PulseHigh] = Spec{FG: ansi.BrightBlack}
	s[CompactShimmer] = Spec{FG: ansi.Magenta}
	s[CompactShimmerHi] = Spec{FG: ansi.BrightMagenta}
	// Claude Code's dark-ansi and light-ansi agent colours.
	cols := []ansi.BasicColor{ansi.BrightRed, ansi.BrightBlue, ansi.BrightGreen, ansi.BrightYellow, ansi.BrightMagenta, ansi.BrightRed, ansi.BrightMagenta, ansi.BrightCyan}
	if !dark {
		cols = []ansi.BasicColor{ansi.Red, ansi.Blue, ansi.Green, ansi.Yellow, ansi.Magenta, ansi.BrightRed, ansi.BrightMagenta, ansi.Cyan}
	}
	for i, col := range cols {
		s[Agents[i]] = Spec{FG: col}
	}
	s[RateFill] = Spec{Bold: true}
	s[RateEmpty] = Spec{FG: ansi.BrightBlack}
	ansiCode(&s)
	if !dark {
		s[CodeKeyword] = Spec{FG: ansi.Blue} // as the light themes
	}
	return s
}

// Builtin returns a built-in theme by name: dark, light, dark-daltonized,
// light-daltonized, ansi16 (alias dark-ansi, light-ansi, ansi).
//
// On a 24-bit terminal (UseTrueColor) the four RGB themes come with
// Claude Code's RGB values (truecolor.go).
func Builtin(name string) (*Theme, bool) { return BuiltinFor(name, trueColor.Load()) }

// builtin256 is a built-in theme as its 256-colour table.
func builtin256(name string) (*Theme, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "dark", "auto":
		return newTheme("dark", true, darkSpecs()), true
	case "light":
		return newTheme("light", false, lightSpecs()), true
	case "dark-daltonized":
		return newTheme("dark-daltonized", true, daltonize(darkSpecs(), true)), true
	case "light-daltonized":
		return newTheme("light-daltonized", false, daltonize(lightSpecs(), false)), true
	case "ansi16", "ansi", "dark-ansi":
		t := newTheme("ansi16", true, ansi16Specs(true))
		t.ANSI16 = true
		return t, true
	case "light-ansi":
		t := newTheme("light-ansi", false, ansi16Specs(false))
		t.ANSI16 = true
		return t, true
	}
	return nil, false
}

// Names lists the built-in theme names.
func Names() []string {
	return []string{"dark", "light", "dark-daltonized", "light-daltonized", "ansi16"}
}

// Default is the dark theme.
func Default() *Theme { t, _ := Builtin("dark"); return t }

// File is the custom theme file shape: {"base": "dark", "overrides":
// {"accent": "#d77757", "subtle": "ansi256(247)"}}. An override value is
// either a colour string (foreground) or an object
// {"fg","bg","bold","faint","italic","underline","reverse"}.
type File struct {
	Base      string                     `json:"base"`
	Overrides map[string]json.RawMessage `json:"overrides"`
}

type specJSON struct {
	FG        string `json:"fg"`
	BG        string `json:"bg"`
	Bold      bool   `json:"bold"`
	Faint     bool   `json:"faint"`
	Italic    bool   `json:"italic"`
	Underline bool   `json:"underline"`
	Reverse   bool   `json:"reverse"`
}

// Load reads a custom theme file. Unknown tokens and bad colours are
// reported as one error listing every problem, but the theme is still
// returned with the valid overrides applied (a broken file never prevents
// start-up).
func Load(path string) (*Theme, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("theme %s: %w", path, err)
	}
	base, ok := Builtin(f.Base)
	if !ok {
		return nil, fmt.Errorf("theme %s: unknown base %q (use one of %s)", path, f.Base, strings.Join(append(Names(), "light-ansi"), ", "))
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	ov := map[Token]Spec{}
	var problems []string
	keys := make([]string, 0, len(f.Overrides))
	for k := range f.Overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := f.Overrides[k]
		tok, ok := ParseToken(k)
		if !ok {
			msg := fmt.Sprintf("unknown token %q", k)
			if near := nearestToken(k); near != "" {
				msg += fmt.Sprintf(" (did you mean %q?)", near)
			}
			problems = append(problems, msg)
			continue
		}
		sp := base.Spec(tok)
		var s string
		if json.Unmarshal(v, &s) == nil {
			col, err := ParseColor(s)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", k, err))
				continue
			}
			if isBgToken(tok) {
				sp.BG = col
			} else {
				sp.FG = col
			}
			ov[tok] = sp
			continue
		}
		var sj specJSON
		if err := json.Unmarshal(v, &sj); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", k, err))
			continue
		}
		sp = Spec{Bold: sj.Bold, Faint: sj.Faint, Italic: sj.Italic, Underline: sj.Underline, Reverse: sj.Reverse}
		bad := false
		if sj.FG != "" {
			if sp.FG, err = ParseColor(sj.FG); err != nil {
				problems = append(problems, fmt.Sprintf("%s.fg: %v", k, err))
				bad = true
			}
		}
		if sj.BG != "" {
			if sp.BG, err = ParseColor(sj.BG); err != nil {
				problems = append(problems, fmt.Sprintf("%s.bg: %v", k, err))
				bad = true
			}
		}
		if bad { // like a bad string colour: keep the base style
			continue
		}
		ov[tok] = sp
	}
	t := base.WithOverrides(name, ov)
	if len(problems) > 0 {
		return t, fmt.Errorf("theme %s: %s", path, strings.Join(problems, "; "))
	}
	return t, nil
}

// nearestToken suggests the token name closest to a misspelt one (edit
// distance at most 3), or "".
func nearestToken(name string) string {
	best, bestD := "", 4
	for _, n := range tokenNames {
		if d := editDistance(strings.ToLower(name), strings.ToLower(n)); d < bestD {
			best, bestD = n, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func isBgToken(t Token) bool {
	switch t {
	case DiffAddedBg, DiffRemovedBg, DiffAddedWord, DiffRemovedWord, UserMessageBg, SelectionBg, BashMessageBg:
		return true
	}
	return false
}

var ansiNames = map[string]ansi.BasicColor{
	"black": ansi.Black, "red": ansi.Red, "green": ansi.Green, "yellow": ansi.Yellow,
	"blue": ansi.Blue, "magenta": ansi.Magenta, "cyan": ansi.Cyan, "white": ansi.White,
	"brightblack": ansi.BrightBlack, "brightred": ansi.BrightRed, "brightgreen": ansi.BrightGreen,
	"brightyellow": ansi.BrightYellow, "brightblue": ansi.BrightBlue, "brightmagenta": ansi.BrightMagenta,
	"brightcyan": ansi.BrightCyan, "brightwhite": ansi.BrightWhite,
}

// ParseColor accepts #rrggbb, #rgb, rgb(r,g,b), ansi256(n) and
// ansi:<name> (black, red, …, brightWhite).
func ParseColor(s string) (ansi.Color, error) {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "#"):
		hex := low[1:]
		if len(hex) == 3 {
			hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
		}
		if len(hex) != 6 {
			return nil, fmt.Errorf("bad hex colour %q", s)
		}
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return nil, fmt.Errorf("bad hex colour %q", s)
		}
		return ansi.TrueColor(uint32(v)), nil
	case strings.HasPrefix(low, "rgb(") && strings.HasSuffix(low, ")"):
		parts := strings.Split(low[4:len(low)-1], ",")
		if len(parts) != 3 {
			return nil, fmt.Errorf("bad rgb colour %q", s)
		}
		var v [3]uint64
		for i, p := range parts {
			n, err := strconv.ParseUint(strings.TrimSpace(p), 10, 8)
			if err != nil {
				return nil, fmt.Errorf("bad rgb colour %q", s)
			}
			v[i] = n
		}
		return ansi.TrueColor(uint32(v[0]<<16 | v[1]<<8 | v[2])), nil
	case strings.HasPrefix(low, "ansi256(") && strings.HasSuffix(low, ")"):
		n, err := strconv.ParseUint(strings.TrimSpace(low[8:len(low)-1]), 10, 8)
		if err != nil {
			return nil, fmt.Errorf("bad ansi256 colour %q", s)
		}
		return ansi.IndexedColor(uint8(n)), nil
	case strings.HasPrefix(low, "ansi:"):
		if bc, ok := ansiNames[strings.ReplaceAll(low[5:], "_", "")]; ok {
			return bc, nil
		}
		return nil, fmt.Errorf("unknown ANSI colour name %q", s)
	}
	return nil, fmt.Errorf("unrecognised colour %q (use #rrggbb, rgb(r,g,b), ansi256(n) or ansi:<name>)", s)
}

// IsPluginName reports whether a theme name names a plugin's theme
// ("<plugin>:<theme>", EXT-13) rather than a custom theme file.
func IsPluginName(name string) bool {
	p, t, ok := strings.Cut(name, ":")
	return ok && p != "" && t != "" && !strings.ContainsAny(name, `/\`)
}

// Resolve picks the theme for a name: a built-in, or a custom theme file
// <dir>/<name>.json. noColor applies WithNoColor. The error (if any) is a
// diagnostic; the returned theme is always usable.
func Resolve(name, dir string, noColor bool) (*Theme, error) {
	t, ok := Builtin(name)
	var err error
	switch {
	case !ok && IsPluginName(name):
		// A plugin's theme ("<plugin>:<theme>"): the app loads it once
		// the daemon lists it; until then the default theme is drawn.
		t = Default()
	case !ok:
		path := filepath.Join(dir, name+".json")
		t, err = Load(path)
		if t == nil {
			t = Default()
		}
	}
	if noColor {
		t = t.WithNoColor()
	}
	return t, err
}
