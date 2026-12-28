package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs/scrollspeed"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// /scroll-speed (Claude Code 2.1.337): the "Scroll speed" dialog sets the
// lines one mouse-wheel notch scrolls. The speed applies while the dialog
// is open; Enter saves it as env.CLAUDE_CODE_SCROLL_SPEED of the user
// settings ("Scroll speed set to N lines per notch · saved to
// `~/.sxh/settings.json`"), r then Enter removes it ("Scroll speed reset
// to auto (N lines per notch) · removed from …"), Esc keeps what was in
// force ("Scroll speed unchanged"). Claude Code enables it only in its
// fullscreen renderer (sxh's only one) and not in JetBrains terminals.

// scrollSpeedEnv is the variable the speed is kept in.
const scrollSpeedEnv = "CLAUDE_CODE_SCROLL_SPEED"

var scrollSpeedPref = prefs.U("env", scrollSpeedEnv)

// scrollLive is the speed the open dialog applies.
type scrollLive struct {
	active bool
	auto   bool
	speed  float64
}

func scrollLiveOf(m *Model) *scrollLive { return feature[scrollLive](m, "scroll-speed.live") }

// scrollGetenv and scrollLookup read the client's environment (tests
// replace them).
var (
	scrollGetenv = os.Getenv
	scrollLookup = envx.Lookup
)

// jetBrainsTerminal reports a JetBrains IDE terminal.
func jetBrainsTerminal() bool { return scrollGetenv("TERMINAL_EMULATOR") == "JetBrains-JediTerm" }

// wheelProfile is Claude Code's per-terminal wheel profile (2.1.337,
// the class behind pSe()).
type wheelProfile struct {
	// xtermJS: an xterm.js terminal (Claude Code's nW: TERM_PROGRAM is
	// vscode, or the XTVERSION reply starts with "xterm.js").
	xtermJS bool
	// flood: the terminal sends wheel events at a high rate (N6i).
	flood bool
	// wt: Windows Terminal (WT_SESSION).
	wt bool
	// jedi: a JetBrains terminal.
	jedi bool
	// decay: the decay acceleration curve is used instead of the window
	// one (useDecayCurve).
	decay bool
}

// xtversionState is the terminal's XTVERSION reply ("" before it
// arrives, or when the terminal sends none).
type xtversionState struct{ name string }

func init() {
	// Ask the terminal for its name and version (XTVERSION), as Claude
	// Code does: an xterm.js terminal that sets no TERM_PROGRAM (for
	// example over SSH) is still recognised.
	RegisterSetupHook(func(m *Model) tea.Cmd {
		if !m.o.Term.Mouse {
			return nil
		}
		return tea.RequestTerminalVersion
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(tea.TerminalVersionMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			name := msg.(tea.TerminalVersionMsg).Name
			feature[xtversionState](m, "xtversion").name = name
			if term.ITermShowsImages(name) {
				return tea.Raw("\x1b[16t") // the cell's pixels, for thumbnails
			}
			return nil
		}
	})
}

// wheelFloodVersion is Claude Code's b(): `1.92.0` as 1092000 (-1 when
// the text does not start with three numbers).
func wheelFloodVersion(v string) int {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 3 {
		return -1
	}
	n := 0
	for i, p := range parts {
		if i == 2 { // the patch number ends at the first non-digit
			j := 0
			for j < len(p) && p[j] >= '0' && p[j] <= '9' {
				j++
			}
			p = p[:j]
		}
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return -1
		}
		n = n*1000 + x
	}
	return n
}

// wheel is the terminal's wheel profile.
func (m *Model) wheel() wheelProfile {
	xt := feature[xtversionState](m, "xtversion").name
	isXT := strings.HasPrefix(xt, "xterm.js")
	p := wheelProfile{
		xtermJS: scrollGetenv("TERM_PROGRAM") == "vscode" || isXT,
		wt:      scrollGetenv("WT_SESSION") != "",
		jedi:    jetBrainsTerminal(),
	}
	// N6i: Cursor (local or remote), VS Code 1.92.0 up to 1.104.x, or an
	// XTVERSION reply of xterm.js.
	switch {
	case scrollGetenv("CURSOR_TRACE_ID") != "",
		strings.Contains(scrollGetenv("VSCODE_GIT_ASKPASS_MAIN"), "cursor"):
		p.flood = true
	case scrollGetenv("TERM_PROGRAM") == "vscode" && wheelFloodVersion(scrollGetenv("TERM_PROGRAM_VERSION")) >= 0:
		v := wheelFloodVersion(scrollGetenv("TERM_PROGRAM_VERSION"))
		p.flood = v >= 1092000 && v < 1105000
	default:
		p.flood = isXT
	}
	p.decay = !p.flood && (p.xtermJS || runtime.GOOS == "windows" || p.wt)
	return p
}

// auto is Claude Code's N$s: 3 lines in an xterm.js terminal, on
// Windows or in Windows Terminal, unless the terminal floods wheel
// events; else 1.
func (p wheelProfile) auto() float64 {
	if !p.flood && (p.xtermJS || runtime.GOOS == "windows" || p.wt) {
		return 3
	}
	return 1
}

// minSpeed is the lowest stop /scroll-speed offers: 1 with the decay
// curve (Claude Code's ee), else 0.25 (te).
func (p wheelProfile) minSpeed() float64 {
	if p.decay {
		return 1
	}
	return 0.25
}

// autoScrollBase is the wheel's base step with no scroll speed set.
func (m *Model) autoScrollBase() float64 { return m.wheel().auto() }

// scrollSpeedSetting is CLAUDE_CODE_SCROLL_SPEED from the user settings'
// env, else the environment ("" when unset).
func (m *Model) scrollSpeedSetting() (string, bool) {
	if raw, ok := m.prefs.Raw(scrollSpeedPref); ok {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s, true
		}
	}
	return scrollLookup(scrollSpeedEnv)
}

// scrollBase is the base step of the wheel (Claude Code's T): the live
// speed of the dialog, else a positive CLAUDE_CODE_SCROLL_SPEED (at most
// 20), else the auto speed.
func (m *Model) scrollBase() float64 {
	if jetBrainsTerminal() {
		return 2
	}
	if l := scrollLiveOf(m); l.active {
		if l.auto {
			return m.autoScrollBase()
		}
		return l.speed
	}
	if v, ok := m.scrollSpeedSetting(); ok && v != "" {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f > 0 {
			return min(f, 20)
		}
	}
	return m.autoScrollBase()
}

func init() {
	commands.Register(&commands.Command{
		Name: "scroll-speed", Description: "Adjust mouse wheel scroll speed",
		// Claude Code's isEnabled: not in a JetBrains terminal.
		Enabled: func(commands.Host) bool { return !jetBrainsTerminal() },
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			// The record shows the line as typed (Claude Code 2.1.358,
			// live: "❯ /scroll-speed foo"); the arguments do nothing.
			feature[scrollArgs](m, "scroll-speed.args").args = strings.TrimSpace(args)
			return m.openScrollSpeed()
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case scrollspeed.Live:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				l := msg.(scrollspeed.Live)
				*scrollLiveOf(m) = scrollLive{active: true, auto: l.Auto, speed: l.Speed}
				return nil
			}
		case scrollspeed.Done:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.scrollSpeedDone(msg.(scrollspeed.Done)) }
		}
		return nil
	})
}

func (m *Model) openScrollSpeed() tea.Cmd {
	_, set := m.scrollSpeedSetting()
	return m.Push(scrollspeed.New(scrollspeed.Options{
		Auto: m.autoScrollBase(), Current: m.scrollBase(), Set: set, MinSpeed: m.wheel().minSpeed(),
		Terminal: terminalRow(m.wheel()), Editor: editorRow(m.o.Term.Home),
		Rows: func() int { return m.h },
	}))
}

// scrollArgs are the arguments /scroll-speed was typed with.
type scrollArgs struct{ args string }

func (m *Model) scrollOut(text string) tea.Cmd {
	return m.record("scroll-speed", feature[scrollArgs](m, "scroll-speed.args").args, text, recUser, toastFallback(text, 6*time.Second))
}

func (m *Model) scrollSpeedDone(d scrollspeed.Done) tea.Cmd {
	if d.Cancel {
		*scrollLiveOf(m) = scrollLive{}
		return m.scrollOut("Scroll speed unchanged")
	}
	var val any
	if !d.Auto {
		val = scrollspeed.Format(d.Speed)
	}
	where := "`" + prefs.User.String() + "`"
	return m.setPrefsThen(func(m *Model, err error) tea.Cmd {
		*scrollLiveOf(m) = scrollLive{}
		if err != nil {
			return m.scrollOut("Couldn't save scroll speed: " + prefError(err))
		}
		if d.Auto {
			a := m.autoScrollBase()
			return m.scrollOut("Scroll speed reset to auto (" + scrollspeed.Format(a) + " " + lineWord(a) + " per notch) · removed from " + where)
		}
		return m.scrollOut("Scroll speed set to " + scrollspeed.Format(d.Speed) + " " + lineWord(d.Speed) + " per notch · saved to " + where)
	}, prefs.Change{Pref: scrollSpeedPref, Value: val})
}

func lineWord(v float64) string {
	if v == 1 {
		return "line"
	}
	return "lines"
}

// terminalRow is Claude Code's ge: the terminal, the platform and the
// wheel quirk.
func terminalRow(p wheelProfile) string {
	parts := []string{terminalName(), platformName(runtime.GOOS)}
	switch {
	case p.flood:
		parts = append(parts, "high-rate wheel events")
	case p.xtermJS:
		parts = append(parts, "xterm.js")
	case p.wt:
		parts = append(parts, "Windows Terminal")
	}
	return strings.Join(parts, " · ")
}

// terminalName is Claude Code's ot.
func terminalName() string {
	if scrollGetenv("CURSOR_TRACE_ID") != "" {
		return "Cursor"
	}
	if strings.Contains(scrollGetenv("VSCODE_GIT_ASKPASS_MAIN"), "cursor") {
		return "Cursor (remote)"
	}
	if strings.Contains(scrollGetenv("VSCODE_GIT_ASKPASS_MAIN"), "antigravity") {
		return "Antigravity"
	}
	tp, tv := scrollGetenv("TERM_PROGRAM"), scrollGetenv("TERM_PROGRAM_VERSION")
	switch tp {
	case "vscode":
		if tv != "" {
			return "VS Code " + tv
		}
		return "VS Code"
	case "":
		if scrollGetenv("WT_SESSION") != "" || runtime.GOOS == "windows" {
			return "Windows console"
		}
		return "terminal"
	case "iTerm.app":
		return "iTerm2"
	case "Apple_Terminal":
		return "Terminal.app"
	case "ghostty":
		return "Ghostty"
	case "WezTerm":
		return "WezTerm"
	case "WarpTerminal":
		return "Warp"
	}
	return tp
}

// platformName is Claude Code's INt.
func platformName(goos string) string {
	switch goos {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	}
	return goos
}

// editorRow is Claude Code's ye: the wheel sensitivity of the VS Code
// family editor the terminal runs in ("" outside one, or over SSH).
func editorRow(home string) string {
	editor, dir := "", ""
	switch {
	case scrollGetenv("CURSOR_TRACE_ID") != "":
		editor, dir = "Cursor", "Cursor"
	case scrollGetenv("TERM_PROGRAM") == "vscode":
		editor, dir = "VS Code", "Code"
	default:
		return ""
	}
	if scrollGetenv("SSH_CONNECTION") != "" || home == "" {
		return ""
	}
	var base string
	switch runtime.GOOS {
	case "darwin":
		base = filepath.Join(home, "Library", "Application Support", dir, "User")
	case "windows":
		base = filepath.Join(home, "AppData", "Roaming", dir, "User")
	default:
		base = filepath.Join(home, ".config", dir, "User")
	}
	const key, recommended = "terminal.integrated.mouseWheelScrollSensitivity", 3
	var cfg map[string]any
	raw, err := os.ReadFile(filepath.Join(base, "settings.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	n, ok := cfg[key].(float64)
	switch {
	case !ok:
		return editor + " wheel sensitivity unset · /terminal-setup sets it to " + strconv.Itoa(recommended)
	case n >= recommended:
		return editor + " wheel sensitivity " + strconv.FormatFloat(n, 'f', -1, 64)
	}
	return editor + " wheel sensitivity " + strconv.FormatFloat(n, 'f', -1, 64) + " · /terminal-setup raises it to " + strconv.Itoa(recommended)
}
