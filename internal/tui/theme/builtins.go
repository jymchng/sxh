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
	s[Subtle] = Spec{FG: c(246)}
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
	s[ModeManual] = Spec{FG: c(246)}
	s[ShellBorder] = Spec{FG: c(211)}
	s[DiffAddedBg] = Spec{BG: c(22)}
	s[DiffAddedMarker] = Spec{FG: c(77)}
	s[DiffAddedWord] = Spec{BG: c(28)}
	s[DiffRemovedBg] = Spec{BG: c(52)}
	s[DiffRemovedMarker] = Spec{FG: c(167)}
	s[DiffRemovedWord] = Spec{BG: c(88)}
	s[DiffContext] = Spec{Faint: true}
	s[UserMessageBg] = Spec{BG: c(237)}
	s[SelectionBg] = Spec{BG: c(24)}
	s[SearchCurrent] = Spec{FG: c(16), BG: c(220)}
	s[Stall] = Spec{FG: c(210)}
	ansiCode(&s)
	return s
}

func lightSpecs() [numTokens]Spec {
	var s [numTokens]Spec
	s[Accent] = Spec{FG: c(136)}
	s[AccentShimmer] = Spec{FG: c(172)}
	s[Text] = Spec{}
	s[TextStrong] = Spec{FG: c(235)}
	s[Subtle] = Spec{FG: c(243)}
	s[Rule] = Spec{FG: c(247)}
	s[RuleDashed] = Spec{FG: c(251)}
	s[Suggestion] = Spec{FG: c(25)}
	s[Link] = Spec{FG: c(26), Underline: true}
	s[Success] = Spec{FG: c(28)}
	s[Error] = Spec{FG: c(161)}
	s[Warning] = Spec{FG: c(136)}
	s[ModeAuto] = Spec{FG: c(136)}
	s[ModeAcceptEdits] = Spec{FG: c(98)}
	s[ModePlan] = Spec{FG: c(30)}
	s[ModeManual] = Spec{FG: c(243)}
	s[ShellBorder] = Spec{FG: c(161)}
	s[DiffAddedBg] = Spec{BG: c(194)}
	s[DiffAddedMarker] = Spec{FG: c(28)}
	s[DiffAddedWord] = Spec{BG: c(157)}
	s[DiffRemovedBg] = Spec{BG: c(224)}
	s[DiffRemovedMarker] = Spec{FG: c(160)}
	s[DiffRemovedWord] = Spec{BG: c(217)}
	s[DiffContext] = Spec{Faint: true}
	s[UserMessageBg] = Spec{BG: c(254)}
	s[SelectionBg] = Spec{BG: c(153)}
	s[SearchCurrent] = Spec{BG: c(220)}
	s[Stall] = Spec{FG: c(160)}
	ansiCode(&s)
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
	s[CodeComment] = Spec{FG: ansi.BrightBlack, Italic: true}
	s[Heading1] = Spec{Bold: true, Italic: true, Underline: true}
	s[Heading] = Spec{Bold: true}
	s[Quote] = Spec{Italic: true}
}

func daltonize(s [numTokens]Spec, dark bool) [numTokens]Spec {
	if dark {
		s[Success] = Spec{FG: c(39)}
		s[Error] = Spec{FG: c(208)}
		s[ShellBorder] = Spec{FG: c(208)}
		s[Stall] = Spec{FG: c(208)}
		s[DiffAddedBg] = Spec{BG: c(24)}
		s[DiffAddedMarker] = Spec{FG: c(75)}
		s[DiffAddedWord] = Spec{BG: c(31)}
		s[DiffRemovedBg] = Spec{BG: c(94)}
		s[DiffRemovedMarker] = Spec{FG: c(214)}
		s[DiffRemovedWord] = Spec{BG: c(130)}
		return s
	}
	s[Success] = Spec{FG: c(25)}
	s[Error] = Spec{FG: c(166)}
	s[ShellBorder] = Spec{FG: c(166)}
	s[Stall] = Spec{FG: c(166)}
	s[DiffAddedBg] = Spec{BG: c(153)}
	s[DiffAddedMarker] = Spec{FG: c(25)}
	s[DiffAddedWord] = Spec{BG: c(117)}
	s[DiffRemovedBg] = Spec{BG: c(223)}
	s[DiffRemovedMarker] = Spec{FG: c(166)}
	s[DiffRemovedWord] = Spec{BG: c(216)}
	return s
}

func ansi16Specs() [numTokens]Spec {
	var s [numTokens]Spec
	s[Accent] = Spec{FG: ansi.Yellow}
	s[AccentShimmer] = Spec{FG: ansi.Yellow}
	s[TextStrong] = Spec{Bold: true}
	s[Subtle] = Spec{FG: ansi.BrightBlack}
	s[Rule] = Spec{FG: ansi.BrightBlack}
	s[RuleDashed] = Spec{FG: ansi.BrightBlack, Faint: true}
	s[Suggestion] = Spec{FG: ansi.BrightBlue}
	s[Link] = Spec{FG: ansi.BrightBlue, Underline: true}
	s[Success] = Spec{FG: ansi.Green}
	s[Error] = Spec{FG: ansi.Red}
	s[Warning] = Spec{FG: ansi.Yellow}
	s[ModeAuto] = Spec{FG: ansi.Yellow}
	s[ModeAcceptEdits] = Spec{FG: ansi.Magenta}
	s[ModePlan] = Spec{FG: ansi.Cyan}
	s[ModeManual] = Spec{FG: ansi.BrightBlack}
	s[ShellBorder] = Spec{FG: ansi.Red}
	s[DiffAddedMarker] = Spec{FG: ansi.Green}
	s[DiffAddedWord] = Spec{FG: ansi.Green, Bold: true, Underline: true}
	s[DiffRemovedMarker] = Spec{FG: ansi.Red}
	s[DiffRemovedWord] = Spec{FG: ansi.Red, Bold: true, Underline: true}
	s[DiffContext] = Spec{Faint: true}
	s[SelectionBg] = Spec{Reverse: true}
	s[SearchCurrent] = Spec{Reverse: true, Bold: true}
	s[Stall] = Spec{FG: ansi.Red}
	ansiCode(&s)
	return s
}

// Builtin returns a built-in theme by name: dark, light, dark-daltonized,
// light-daltonized, ansi16 (alias dark-ansi, light-ansi, ansi).
func Builtin(name string) (*Theme, bool) {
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
		t := newTheme("ansi16", true, ansi16Specs())
		t.ANSI16 = true
		return t, true
	case "light-ansi":
		t := newTheme("light-ansi", false, ansi16Specs())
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
		return nil, fmt.Errorf("theme %s: unknown base %q", path, f.Base)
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
			problems = append(problems, fmt.Sprintf("unknown token %q", k))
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

func isBgToken(t Token) bool {
	switch t {
	case DiffAddedBg, DiffRemovedBg, DiffAddedWord, DiffRemovedWord, UserMessageBg, SelectionBg:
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

// Resolve picks the theme for a name: a built-in, or a custom theme file
// <dir>/<name>.json. noColor applies WithNoColor. The error (if any) is a
// diagnostic; the returned theme is always usable.
func Resolve(name, dir string, noColor bool) (*Theme, error) {
	t, ok := Builtin(name)
	var err error
	if !ok {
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
