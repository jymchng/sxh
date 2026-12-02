package term

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// Caps describes what the terminal and environment support. It is probed
// once at start-up (Probe) and refined by bubbletea messages at runtime
// (keyboard enhancements, background colour, focus).
type Caps struct {
	Profile      colorprofile.Profile
	Glyphs       *GlyphSet
	NoColor      bool   // NO_COLOR set: attributes only, no colour SGR
	Linear       bool   // use linear (append-only) output instead of fullscreen
	LinearReason string // "flag" | "env" | "config" | "TERM=dumb" | "pipe"
	Mouse        bool   // mouse reporting allowed (SXH_TUI_DISABLE_MOUSE unset)
	InTmux       bool
	KittyKeys    bool // set at runtime from tea.KeyboardEnhancementsMsg
	DarkBG       bool // set at runtime from tea.BackgroundColorMsg (default true)
	Home         string
}

// Env is a lookup function for environment variables (os.LookupEnv in
// production, a map in tests).
type Env func(key string) (string, bool)

// MapEnv adapts a map to Env.
func MapEnv(m map[string]string) Env {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// Probe inspects the environment. stdoutTTY reports whether stdout is a
// terminal; linearFlag is the --linear flag.
func Probe(env Env, stdoutTTY, linearFlag bool) Caps {
	get := func(k string) string { v, _ := env(k); return v }
	truthy := func(k string) bool {
		v := strings.ToLower(strings.TrimSpace(get(k)))
		return v != "" && v != "0" && v != "false" && v != "no"
	}
	c := Caps{Glyphs: Unicode, Mouse: true, DarkBG: true, Home: get("HOME")}
	var environ []string
	for _, k := range []string{"TERM", "COLORTERM", "NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "TMUX", "TERM_PROGRAM"} {
		if v, ok := env(k); ok {
			environ = append(environ, k+"="+v)
		}
	}
	c.Profile = colorprofile.Env(environ)
	if _, ok := env("NO_COLOR"); ok && get("NO_COLOR") != "" {
		c.NoColor = true
		c.Profile = colorprofile.ASCII
	}
	termName := get("TERM")
	switch {
	case linearFlag:
		c.Linear, c.LinearReason = true, "flag"
	case truthy("SXH_TUI_SCREEN_READER"):
		c.Linear, c.LinearReason = true, "env"
	case termName == "" || termName == "dumb":
		c.Linear, c.LinearReason = true, "TERM=dumb"
	case !stdoutTTY:
		c.Linear, c.LinearReason = true, "pipe"
	}
	if truthy("SXH_TUI_ASCII") || truthy("RUNEWIDTH_EASTASIAN") {
		c.Glyphs = ASCIIGlyphs
	}
	if truthy("SXH_TUI_DISABLE_MOUSE") {
		c.Mouse = false
	}
	c.InTmux = get("TMUX") != ""
	return c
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

// CopyNative copies s with a native tool (wl-copy, xclip, pbcopy) or the
// tmux buffer, in that order (design §1.4.3). The caller falls back to
// OSC 52 (tea.SetClipboard) on ErrNoClipboardTool. Native tools are
// skipped over SSH, where they would write to the remote machine.
func CopyNative(env Env, s string) error {
	get := func(k string) string { v, _ := env(k); return v }
	var cands [][]string
	if get("SSH_TTY") == "" {
		if get("WAYLAND_DISPLAY") != "" {
			cands = append(cands, []string{"wl-copy"})
		}
		if get("DISPLAY") != "" {
			cands = append(cands, []string{"xclip", "-selection", "clipboard"})
		}
		cands = append(cands, []string{"pbcopy"})
	}
	if get("TMUX") != "" {
		cands = append(cands, []string{"tmux", "load-buffer", "-w", "-"})
	}
	for _, c := range cands {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdin = strings.NewReader(s)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	return ErrNoClipboardTool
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
