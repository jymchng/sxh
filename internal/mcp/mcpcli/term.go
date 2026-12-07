package mcpcli

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Terminal describes the terminal "sxh mcp" writes to. Claude Code
// changes its output in a terminal: status symbols before its messages
// (✔ ✘ ⚠, chosen only when standard output and standard error are both
// terminals), errors in red, Ink's word wrapping at the terminal's width
// and the "Checking MCP server health…" line replaced by the result.
type Terminal struct {
	StdoutTTY, StderrTTY bool
	// Columns is the width of standard output (0: not a terminal).
	Columns int
	// ColorLevel is chalk's level for standard output: 0 none, 1 the 16
	// basic colours, 2 256 colours, 3 true colour.
	ColorLevel int
	// ScreenReader is the screen reader mode (SXH_TUI_SCREEN_READER), in
	// which the symbols give way to words ("Error: ", "Warning: ").
	ScreenReader bool
}

// Claude Code's symbols (figures).
const (
	symTick    = "✔"
	symCross   = "✘"
	symWarning = "⚠"
	symCircle  = "◯"
)

// tty is Claude Code's condition for the symbols: both standard output
// and standard error are terminals.
func (e *Env) tty() bool { return e.Term.StdoutTTY && e.Term.StderrTTY }

// mark is Claude Code's message marker (NM, hc, a_ with a fallback):
// "<symbol> msg" in a terminal, else alt+msg. With alt "" the symbol
// shows in a terminal even in screen reader mode.
func (e *Env) mark(symbol, msg, alt string) string {
	if e.tty() && (alt == "" || !e.Term.ScreenReader) {
		return symbol + " " + msg
	}
	return alt + msg
}

func (e *Env) ok(msg string) string            { return e.mark(symTick, msg, "") }
func (e *Env) cross(msg string) string         { return e.mark(symCross, msg, "") }
func (e *Env) crossAlt(msg, alt string) string { return e.mark(symCross, msg, alt) }
func (e *Env) warning(msg, alt string) string  { return e.mark(symWarning, msg, alt) }
func (e *Env) statusRejected() string {
	return e.rejectedSymbol() + " Rejected (see disabledMcpjsonServers in settings)"
}
func (e *Env) rejectedSymbol() string {
	if e.tty() {
		return symCircle
	}
	return symCross
}

// sgr wraps every line of s in an SGR pair, as chalk does (it closes the
// style before a line break and opens it again after).
func sgr(open, closing, s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = open + l + closing
		}
	}
	return strings.Join(lines, "\n")
}

// red is chalk.red (Claude Code's CLI errors).
func (e *Env) red(s string) string {
	if e.Term.ColorLevel == 0 {
		return s
	}
	return sgr("\x1b[31m", "\x1b[39m", s)
}

// Theme colours of Claude Code's dark theme (the default).
type rgb struct{ r, g, b int }

var (
	colSuccess    = rgb{78, 186, 101}
	colError      = rgb{255, 107, 128}
	colWarning    = rgb{255, 193, 7}
	colInactive   = rgb{153, 153, 153}
	colSuggestion = rgb{177, 185, 249}
)

// paint colours s with a theme colour at the terminal's level, as chalk
// converts rgb() (ansi-styles rgbToAnsi256 / ansi256ToAnsi).
func (e *Env) paint(c rgb, s string) string {
	switch e.Term.ColorLevel {
	case 0:
		return s
	case 3:
		return sgr(fmt.Sprintf("\x1b[38;2;%d;%d;%dm", c.r, c.g, c.b), "\x1b[39m", s)
	case 2:
		return sgr(fmt.Sprintf("\x1b[38;5;%dm", rgbToAnsi256(c)), "\x1b[39m", s)
	}
	return sgr(fmt.Sprintf("\x1b[%dm", ansi256ToAnsi(rgbToAnsi256(c))), "\x1b[39m", s)
}

func (e *Env) bold(s string) string {
	if e.Term.ColorLevel == 0 {
		return s
	}
	return sgr("\x1b[1m", "\x1b[22m", s)
}

func rgbToAnsi256(c rgb) int {
	if c.r == c.g && c.g == c.b {
		if c.r < 8 {
			return 16
		}
		if c.r > 248 {
			return 231
		}
		return int(roundHalf(float64(c.r-8)/247*24)) + 232
	}
	return 16 + 36*int(roundHalf(float64(c.r)/255*5)) + 6*int(roundHalf(float64(c.g)/255*5)) + int(roundHalf(float64(c.b)/255*5))
}

func roundHalf(f float64) float64 { return float64(int(f + 0.5)) }

func ansi256ToAnsi(code int) int {
	if code < 8 {
		return 30 + code
	}
	if code < 16 {
		return 90 + (code - 8)
	}
	var r, g, b float64
	if code >= 232 {
		r = (float64(code-232)*10 + 8) / 255
		g, b = r, r
	} else {
		code -= 16
		rem := code % 36
		r = float64(code/36) / 5
		g = float64(rem/6) / 5
		b = float64(rem%6) / 5
	}
	value := max(r, g, b) * 2
	if value == 0 {
		return 30
	}
	res := 30 + (int(roundHalf(b))<<2 | int(roundHalf(g))<<1 | int(roundHalf(r)))
	if value == 2 {
		res += 60
	}
	return res
}

// ink writes text as Claude Code's Ink output does: in a terminal its
// lines are wrapped at the terminal's width (wrap-ansi, hard, untrimmed;
// Ink trims the ends of the lines).
func (e *Env) ink(w io.Writer, text string) {
	if e.Term.StdoutTTY && e.Term.Columns > 0 {
		text = wrapText(text, e.Term.Columns)
	}
	fmt.Fprintln(w, text)
}

func wrapText(text string, columns int) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		for i, row := range wrapLine(line, columns) {
			if i > 0 {
				// A row that starts at the space of the break shows
				// without it, as in Claude Code.
				row = strings.TrimPrefix(row, " ")
			}
			out = append(out, strings.TrimRight(row, " "))
		}
	}
	return strings.Join(out, "\n")
}

// wrapLine is wrap-ansi's exec with {hard: true, trim: false}.
func wrapLine(line string, columns int) []string {
	words := strings.Split(line, " ")
	rows := []string{""}
	for i, word := range words {
		rowLen := ansi.StringWidth(rows[len(rows)-1])
		wlen := ansi.StringWidth(word)
		if i != 0 {
			if rowLen >= columns {
				rows = append(rows, "")
				rowLen = 0
			}
			rows[len(rows)-1] += " "
			rowLen++
		}
		if wlen > columns {
			remaining := columns - rowLen
			startingThis := 1 + (wlen-remaining-1)/columns
			startingNext := (wlen - 1) / columns
			if startingNext < startingThis {
				rows = append(rows, "")
			}
			for _, r := range word {
				cur := rows[len(rows)-1]
				if ansi.StringWidth(cur)+ansi.StringWidth(string(r)) > columns {
					rows = append(rows, "")
				}
				rows[len(rows)-1] += string(r)
			}
			continue
		}
		if rowLen+wlen > columns && rowLen > 0 && wlen > 0 {
			rows = append(rows, "")
		}
		rows[len(rows)-1] += word
	}
	return rows
}

var colorTermRE = regexp.MustCompile(`(?i)^(?:rxvt|screen|vt100|vt220|xterm)|ansi|color|cygwin|linux`)

var ciLevels = map[string]int{"GITHUB_ACTIONS": 3, "GITEA_ACTIONS": 3, "CIRCLECI": 3, "TRAVIS": 1, "APPVEYOR": 1, "GITLAB_CI": 1, "BUILDKITE": 1, "DRONE": 1}

// ColorLevel is chalk's colour level for standard output, with Claude
// Code's adjustments (NO_COLOR, true-colour terminals, tmux).
func ColorLevel(lookup func(string) (string, bool), stdoutTTY bool) int {
	get := func(k string) string { v, _ := lookup(k); return v }
	level := baseColorLevel(lookup, stdoutTTY)
	_, forced := lookup("FORCE_COLOR")
	if get("NO_COLOR") != "" && !forced && level > 0 {
		level = 0
	}
	if stdoutTTY && get("NO_COLOR") == "" && !forced && level < 3 {
		switch get("TERM") {
		case "alacritty", "contour", "foot", "ghostty", "rio", "wezterm", "xterm-ghostty", "xterm-kitty":
			level = 3
		}
	}
	if get("CLAUDE_CODE_TMUX_TRUECOLOR") == "" && get("SXH_TMUX_TRUECOLOR") == "" && (get("TMUX") != "" || get("STY") != "") && level > 2 {
		level = 2
	}
	return level
}

func baseColorLevel(lookup func(string) (string, bool), stdoutTTY bool) int {
	get := func(k string) string { v, _ := lookup(k); return v }
	forced := -1 // not forced
	if v, ok := lookup("FORCE_COLOR"); ok {
		switch v {
		case "", "true":
			forced = 1
		case "false":
			forced = 0
		default:
			n, err := strconv.Atoi(v)
			if err != nil {
				forced = -2 // NaN: forced, minimum 0
			} else {
				forced = n
			}
		}
	}
	if forced == 0 {
		return 0
	}
	if _, ok := lookup("TF_BUILD"); ok {
		if _, ok := lookup("AGENT_NAME"); ok {
			return 1
		}
	}
	if !stdoutTTY && forced == -1 {
		return 0
	}
	minimum := 0
	if forced > 0 {
		minimum = min(forced, 3)
	}
	term := get("TERM")
	if term == "dumb" {
		return minimum
	}
	if _, ok := lookup("CI"); ok {
		for k, l := range ciLevels {
			if _, ok := lookup(k); ok {
				return l
			}
		}
		if get("CI_NAME") == "codeship" {
			return 1
		}
		return minimum
	}
	if v, ok := lookup("TEAMCITY_VERSION"); ok {
		if regexp.MustCompile(`^(9\.(0*[1-9]\d*)\.|\d{2,}\.)`).MatchString(v) {
			return 1
		}
		return 0
	}
	if get("COLORTERM") == "truecolor" || term == "xterm-kitty" || term == "xterm-ghostty" || term == "wezterm" {
		return 3
	}
	switch get("TERM_PROGRAM") {
	case "iTerm.app":
		if n, _ := strconv.Atoi(get("TERM_PROGRAM_VERSION")); n >= 3 {
			return 3
		}
		return 2
	case "Apple_Terminal":
		return 2
	}
	if regexp.MustCompile(`(?i)-256(color)?$`).MatchString(term) {
		return 2
	}
	if _, ok := lookup("COLORTERM"); ok || colorTermRE.MatchString(term) {
		return 1
	}
	return minimum
}
