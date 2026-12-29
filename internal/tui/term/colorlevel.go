package term

import (
	"regexp"
	"strconv"
	"strings"
)

// Colour levels of ColorLevel.
const (
	LevelNone = 0 // no colour
	Level16   = 1 // the 16 ANSI colours
	Level256  = 2 // the 256-colour palette
	LevelTrue = 3 // 24-bit colour
)

var (
	term256RE   = regexp.MustCompile(`(?i)-256(color)?$`)
	termBasicRE = regexp.MustCompile(`(?i)^screen|^xterm|^vt100|^vt220|^rxvt|color|ansi|cygwin|linux`)
	teamcityRE  = regexp.MustCompile(`^(9\.(0*[1-9]\d*)\.|\d{2,}\.)`)
)

// trueColorTerms are the TERM values Claude Code 2.1.358 draws 24-bit
// colour for with no other hint (live; the comparison is exact:
// "Alacritty", "kitty" and "foot-extra" get no colour at all).
var trueColorTerms = map[string]bool{
	"xterm-kitty": true, "xterm-ghostty": true, "ghostty": true, "wezterm": true,
	"alacritty": true, "foot": true, "rio": true, "contour": true,
}

// ColorLevel is the colour level Claude Code 2.1.358 draws with in a
// terminal whose environment is env (measured live on 150 environments,
// docs/cc-parity/captures/cc-2.1.358/colours/levels.txt; the rules are
// those of chalk's supports-color with three additions: NO_COLOR, more
// TERM names, and the tmux clamp):
//
//   - FORCE_COLOR, when present: "0" and "false" turn colour off; any
//     other value keeps colour on against NO_COLOR and gives the least
//     level ("", "true" and "1" 16 colours, "2" 256, "3" and more 24
//     bits) where nothing below knows the terminal. It never lowers what
//     the terminal is found to take.
//   - NO_COLOR with a value (even "0"), and no FORCE_COLOR: no colour.
//   - TF_BUILD with AGENT_NAME: 16 colours. TERM=dumb: the least level.
//   - CI: 24 bits under GITHUB_ACTIONS, GITEA_ACTIONS and CIRCLECI, 16
//     colours under TRAVIS, APPVEYOR, GITLAB_CI, BUILDKITE, DRONE and
//     CI_NAME=codeship, else the least level (COLORTERM is not read).
//     TEAMCITY_VERSION: 16 colours from 9.1, else none.
//   - COLORTERM=truecolor (that word only: not "24bit"): 24 bits. The
//     TERM names of trueColorTerms: 24 bits. TERM_PROGRAM=iTerm.app: 24
//     bits from version 3, else 256; Apple_Terminal: 256.
//   - TERM ending in -256 or -256color: 256. TERM like xterm, screen,
//     vt100, rxvt, linux, or holding "color" or "ansi": 16. Any other
//     TERM: 16 when COLORTERM is present, else the least level.
//   - WT_SESSION (Windows Terminal) raises 256 to 24 bits.
//   - Inside tmux or screen (TMUX or STY with a value) 24 bits become
//     256, unless CLAUDE_CODE_TMUX_TRUECOLOR has a value.
func ColorLevel(env Env) int {
	get := func(k string) string { v, _ := env(k); return v }
	has := func(k string) bool { _, ok := env(k); return ok }

	// least is the level FORCE_COLOR asks for at least; forced, that
	// the variable is present.
	least := LevelNone
	v, forced := env("FORCE_COLOR")
	switch {
	case !forced:
	case v == "true" || v == "":
		least = Level16
	case v == "false":
		return LevelNone
	default:
		// JavaScript's parseInt: the leading digits. A value with no
		// digit is present with no least level.
		if n, err := strconv.Atoi(leadingInt(v)); err == nil {
			if n == 0 {
				return LevelNone
			}
			least = max(min(n, LevelTrue), LevelNone)
		}
	}
	if get("NO_COLOR") != "" && !forced {
		return LevelNone
	}
	level := baseColorLevel(get, has, least)
	if level == Level256 && get("WT_SESSION") != "" {
		level = LevelTrue
	}
	if level > Level256 && (get("TMUX") != "" || get("STY") != "") && get("CLAUDE_CODE_TMUX_TRUECOLOR") == "" {
		level = Level256
	}
	return level
}

func baseColorLevel(get func(string) string, has func(string) bool, least int) int {
	if has("TF_BUILD") && has("AGENT_NAME") {
		return Level16
	}
	termName := get("TERM")
	if termName == "dumb" {
		return least
	}
	if has("CI") {
		for _, k := range []string{"GITHUB_ACTIONS", "GITEA_ACTIONS", "CIRCLECI"} {
			if has(k) {
				return LevelTrue
			}
		}
		for _, k := range []string{"TRAVIS", "APPVEYOR", "GITLAB_CI", "BUILDKITE", "DRONE"} {
			if has(k) {
				return Level16
			}
		}
		if get("CI_NAME") == "codeship" {
			return Level16
		}
		return least
	}
	if v, ok := get("TEAMCITY_VERSION"), has("TEAMCITY_VERSION"); ok {
		if teamcityRE.MatchString(v) {
			return Level16
		}
		return LevelNone
	}
	if get("COLORTERM") == "truecolor" || trueColorTerms[termName] {
		return LevelTrue
	}
	switch get("TERM_PROGRAM") {
	case "iTerm.app":
		major, _ := strconv.Atoi(leadingInt(strings.SplitN(get("TERM_PROGRAM_VERSION"), ".", 2)[0]))
		if major >= 3 {
			return LevelTrue
		}
		return Level256
	case "Apple_Terminal":
		return Level256
	}
	switch {
	case term256RE.MatchString(termName):
		return Level256
	case termBasicRE.MatchString(termName):
		return Level16
	case has("COLORTERM"):
		return Level16
	}
	return least
}

// leadingInt is the leading integer of s, as parseInt reads it ("" when
// there is none).
func leadingInt(s string) string {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || end == 0 && (s[end] == '-' || s[end] == '+')) {
		end++
	}
	return s[:end]
}
