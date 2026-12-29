package term

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// Caps describes what the terminal and environment support. It is probed
// once at start-up (Probe) and refined by bubbletea messages at runtime
// (keyboard enhancements, background colour, focus).
type Caps struct {
	Profile colorprofile.Profile
	// TrueColor: Claude Code draws 24-bit colour in this environment
	// (ColorLevel), so the themes use their RGB tables and the renderer
	// passes them through; otherwise the 256-colour tables are drawn.
	TrueColor    bool
	Glyphs       *GlyphSet
	NoColor      bool   // NO_COLOR set: attributes only, no colour SGR
	Linear       bool   // use linear (append-only) output instead of fullscreen
	LinearReason string // "flag" | "env" | "settings" | "TERM=dumb" | "pipe"
	Mouse        bool   // mouse reporting allowed (SXH_TUI_DISABLE_MOUSE unset)
	// MouseClicks: clicks and drags are handled (SXH_TUI_DISABLE_MOUSE_CLICKS
	// unset); with it off only the wheel scrolls.
	MouseClicks bool
	Hyperlinks  bool // OSC 8 links are emitted (else "text (url)")
	Progress    bool // OSC 9;4 progress is understood
	InTmux      bool
	KittyKeys   bool // set at runtime from tea.KeyboardEnhancementsMsg
	DarkBG      bool // set at runtime from tea.BackgroundColorMsg (default true)
	Home        string
	// Env is the environment the probe read (clipboard, notifications).
	Env Env
}

// Env is a lookup function for environment variables (os.LookupEnv in
// production, a map in tests).
type Env func(key string) (string, bool)

// MapEnv adapts a map to Env.
func MapEnv(m map[string]string) Env {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// ScreenReaderEnv reads the screen-reader variable: Claude Code's
// CLAUDE_AX_SCREEN_READER (and SXH_AX_SCREEN_READER,
// SXH_TUI_SCREEN_READER). set reports that one of them has a value; on
// is that value. As in Claude Code 2.1.339 the variable, when set, stands
// in place of the axScreenReader setting: "0" turns off a mode the
// settings turn on. Only the --ax-screen-reader flag is above it.
func ScreenReaderEnv(env Env) (on, set bool) {
	for _, k := range []string{"SXH_TUI_SCREEN_READER", "SXH_AX_SCREEN_READER", "CLAUDE_AX_SCREEN_READER"} {
		v, ok := env(k)
		v = strings.ToLower(strings.TrimSpace(v))
		if !ok || v == "" {
			continue
		}
		return v != "0" && v != "false" && v != "no" && v != "off", true
	}
	return false, false
}

// Probe inspects the environment. stdoutTTY reports whether stdout is a
// terminal; linearFlag is the --linear flag.
func Probe(env Env, stdoutTTY, linearFlag bool) Caps {
	get := func(k string) string { v, _ := env(k); return v }
	truthy := func(k string) bool {
		v := strings.ToLower(strings.TrimSpace(get(k)))
		return v != "" && v != "0" && v != "false" && v != "no"
	}
	c := Caps{Glyphs: Unicode, Mouse: true, MouseClicks: true, DarkBG: true, Home: get("HOME"), Env: env}
	var environ []string
	for _, k := range []string{"TERM", "COLORTERM", "NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "TMUX", "TERM_PROGRAM"} {
		if v, ok := env(k); ok {
			environ = append(environ, k+"="+v)
		}
	}
	c.Profile = colorprofile.Env(environ)
	level := ColorLevel(env)
	forceVal, forced := env("FORCE_COLOR")
	switch {
	case forced && forceOff(forceVal), get("NO_COLOR") != "" && !forced:
		// NO_COLOR with a value, or FORCE_COLOR=0 (Claude Code
		// 2.1.358, live: "0" and "false" turn colour off).
		c.NoColor = true
		c.Profile = colorprofile.ASCII
	case get("NO_COLOR") != "":
		// Any other FORCE_COLOR keeps colour against NO_COLOR, which
		// colorprofile.Env read.
		var kept []string
		for _, kv := range environ {
			if !strings.HasPrefix(kv, "NO_COLOR=") {
				kept = append(kept, kv)
			}
		}
		c.Profile = colorprofile.Env(kept)
	}
	if level == LevelTrue && stdoutTTY && !c.NoColor {
		c.TrueColor = true
		c.Profile = colorprofile.TrueColor
	}
	termName := get("TERM")
	switch {
	case linearFlag:
		c.Linear, c.LinearReason = true, "flag"
	case truthy("SXH_TUI_SCREEN_READER"), truthy("SXH_AX_SCREEN_READER"), truthy("CLAUDE_AX_SCREEN_READER"),
		truthy("SXH_ACCESSIBILITY"), truthy("CLAUDE_CODE_ACCESSIBILITY"):
		// Claude Code's CLAUDE_AX_SCREEN_READER and
		// CLAUDE_CODE_ACCESSIBILITY, and their SXH_ names.
		c.Linear, c.LinearReason = true, "env"
	case termName == "" || termName == "dumb":
		c.Linear, c.LinearReason = true, "TERM=dumb"
	case !stdoutTTY:
		c.Linear, c.LinearReason = true, "pipe"
	}
	if truthy("SXH_TUI_ASCII") || truthy("RUNEWIDTH_EASTASIAN") {
		c.Glyphs = ASCIIGlyphs
	} else if termName == "xterm-ghostty" {
		c.Glyphs = Ghostty
	}
	if truthy("SXH_TUI_DISABLE_MOUSE") {
		c.Mouse = false
	}
	if !c.Mouse || truthy("SXH_TUI_DISABLE_MOUSE_CLICKS") {
		c.MouseClicks = false
	}
	c.InTmux = get("TMUX") != ""
	c.Hyperlinks = ProbeHyperlinks(env)
	c.Progress = ProbeProgress(env)
	return c
}

// forceOff reports a FORCE_COLOR value that turns colour off ("0",
// "false").
func forceOff(v string) bool {
	return v == "false" || leadingInt(v) != "" && strings.Trim(leadingInt(v), "+-0") == ""
}

// SanitizeTitle builds a safe window title: sanitised to one line and at
// most 60 cells.
func SanitizeTitle(s string) string {
	return Truncate(Sanitize(s, Inline), 60)
}

// OSC52 returns the escape sequence that sets the system clipboard to s.
// ansi.SetSystemClipboard base64-encodes the payload itself.
func OSC52(s string) string {
	return ansi.SetSystemClipboard(s)
}

// ErrNoClipboardTool is returned when no native clipboard tool exists.
var ErrNoClipboardTool = errors.New("term: no native clipboard tool")

// CopyNative copies s with a native tool (wl-copy, xclip, xsel, pbcopy)
// or the tmux buffer, in that order (design §1.4.3). The caller falls back
// to OSC 52 (tea.SetClipboard) on ErrNoClipboardTool. Native tools are
// skipped over SSH, where they would write to the remote machine.
func CopyNative(env Env, s string) error {
	_, err := Copy(env, s)
	return err
}

// RecoveryHint is printed after a crash: it restores a terminal left in
// alt-screen/raw state (design §6.5).
const RecoveryHint = `printf '\e[?1049l\e[?25h\e[<u\e[>4;0m\e[?2004l\e[?1000l\e[?1002l\e[?1003l\e[?1006l\e[?1004l'; stty sane`

// PanicMsg reports a panic recovered in a background goroutine. The root
// model answers it by quitting; main writes a crash log.
type PanicMsg struct {
	Value any
	Stack []byte
}

func (p PanicMsg) Error() string { return fmt.Sprintf("panic: %v", p.Value) }

// Go runs fn in a goroutine that recovers panics and reports them through
// report (typically program.Send) instead of crashing with the terminal
// still in raw mode.
func Go(report func(PanicMsg), fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if report != nil {
					report(PanicMsg{Value: r, Stack: debug.Stack()})
				}
			}
		}()
		fn()
	}()
}

// OSEnv is Env backed by the process environment.
func OSEnv(k string) (string, bool) { return os.LookupEnv(k) }

// Title stack (XTWINOPS 22/23, TERM-14): PushTitle saves the terminal's
// window and icon titles, PopTitle restores them. sxh pushes before its
// first paint and pops after its last, so the title the user had comes
// back on exit (the renderer clears the title it set). Terminals without
// the stack ignore both.
const (
	PushTitle = "\x1b[22;0t"
	PopTitle  = "\x1b[23;0t"
)
