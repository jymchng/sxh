package term

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Terminal integration helpers (design §1.4.3, §1.4.7, TERM-13…22): the
// capability guesses that have no reliable query (hyperlinks, progress),
// the clipboard chain, desktop notifications, tmux passthrough and the
// tmux option checks. Nothing here runs at render time; callers run the
// I/O ones from commands or at start-up.

// ProbeHyperlinks guesses whether the terminal renders OSC 8 hyperlinks.
// There is no query for it, so known terminals are listed;
// SXH_TUI_HYPERLINKS=1/0 overrides, then FORCE_HYPERLINK. Unknown terminals get the plain
// "text (url)" fallback, which is always readable.
func ProbeHyperlinks(env Env) bool {
	get := func(k string) string { v, _ := env(k); return v }
	switch strings.ToLower(strings.TrimSpace(get("SXH_TUI_HYPERLINKS"))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	// FORCE_HYPERLINK, as Claude Code's terminal check reads it: 0 (or
	// false) turns links off, any other value on.
	if v, ok := env("FORCE_HYPERLINK"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "0", "false":
			return false
		}
		return true
	}
	switch get("TERM_PROGRAM") {
	case "iTerm.app", "WezTerm", "vscode", "ghostty", "Hyper", "Tabby", "rio", "WarpTerminal":
		return true
	}
	if get("WT_SESSION") != "" || get("KITTY_WINDOW_ID") != "" || get("KONSOLE_VERSION") != "" ||
		get("GHOSTTY_RESOURCES_DIR") != "" || get("WEZTERM_EXECUTABLE") != "" {
		return true
	}
	if v, err := strconv.Atoi(get("VTE_VERSION")); err == nil && v >= 5000 {
		return true
	}
	t := get("TERM")
	return strings.Contains(t, "kitty") || strings.Contains(t, "foot") || strings.Contains(t, "wezterm") ||
		strings.Contains(t, "ghostty") || strings.Contains(t, "alacritty")
}

// ProbeProgress guesses whether the terminal understands the OSC 9;4
// progress sequence. Older iTerm2 versions show OSC 9 as a notification,
// so only terminals known to implement 9;4 are listed;
// SXH_TUI_PROGRESS=1/0 overrides.
func ProbeProgress(env Env) bool {
	get := func(k string) string { v, _ := env(k); return v }
	switch strings.ToLower(strings.TrimSpace(get("SXH_TUI_PROGRESS"))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	if get("WT_SESSION") != "" || get("ConEmuPID") != "" || get("GHOSTTY_RESOURCES_DIR") != "" {
		return true
	}
	switch get("TERM_PROGRAM") {
	case "ghostty", "WezTerm":
		return true
	}
	return strings.Contains(get("TERM"), "ghostty")
}

// ---- clipboard ----

// CopyMethod says how a copy reached the clipboard.
type CopyMethod string

const (
	CopyNativeTool CopyMethod = "native" // wl-copy, xclip, xsel or pbcopy
	CopyTmux       CopyMethod = "tmux"   // tmux load-buffer -w
	CopyOSC52      CopyMethod = "osc52"  // the terminal, through tea.SetClipboard
)

// CopyCommand runs one clipboard command with s on stdin (replaced in
// tests).
var CopyCommand = func(ctx context.Context, argv []string, s string) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(s)
	return cmd.Run()
}

// LookPath finds a clipboard tool (replaced in tests).
var LookPath = exec.LookPath

// ClipboardChain lists the commands Copy tries, in order (design §1.4.3):
// a native tool when not over SSH (wl-copy on Wayland, xclip or xsel on
// X11, pbcopy on macOS), then the tmux buffer only when $TMUX is set.
// OSC 52 is the caller's last step. tmux is never required. wl-copy is
// told the type: it guesses one from the content otherwise, and other
// apps do not paste a certificate or a Perl script that is offered as
// such (Claude Code 2.1.354, D354-102).
func ClipboardChain(env Env) [][]string {
	get := func(k string) string { v, _ := env(k); return v }
	var cands [][]string
	if get("SSH_TTY") == "" && get("SSH_CONNECTION") == "" {
		if get("WAYLAND_DISPLAY") != "" {
			cands = append(cands, []string{"wl-copy", "--type", "text/plain"})
		}
		if get("DISPLAY") != "" {
			cands = append(cands, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
		}
		cands = append(cands, []string{"pbcopy"})
	}
	if get("TMUX") != "" {
		cands = append(cands, []string{"tmux", "load-buffer", "-w", "-"})
	}
	return cands
}

// primaryOf is the command that puts the same text in the primary
// selection (the middle mouse button's paste) after argv filled the
// clipboard, as Claude Code does on Wayland and X11; nil for the others.
func primaryOf(argv []string) []string {
	switch argv[0] {
	case "wl-copy":
		return []string{"wl-copy", "--primary", "--type", "text/plain"}
	case "xclip":
		return []string{"xclip", "-selection", "primary"}
	case "xsel":
		return []string{"xsel", "--primary", "--input"}
	}
	return nil
}

// Copy copies s through the first working command of ClipboardChain. It
// returns ErrNoClipboardTool when none worked: the caller then emits
// OSC 52 (tea.SetClipboard), which works over SSH and in most terminals.
// Each command gets 2 s. A failure of
// the primary selection's command is not an error.
func Copy(env Env, s string) (CopyMethod, error) {
	run := func(argv []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return CopyCommand(ctx, argv, s)
	}
	for _, c := range ClipboardChain(env) {
		if _, err := LookPath(c[0]); err != nil {
			continue
		}
		if err := run(c); err == nil {
			if p := primaryOf(c); p != nil {
				_ = run(p)
			}
			if c[0] == "tmux" {
				return CopyTmux, nil
			}
			return CopyNativeTool, nil
		}
	}
	return CopyOSC52, ErrNoClipboardTool
}

// ---- notifications ----

// NotifyChannel selects how a desktop notification is sent (TERM-16).
type NotifyChannel string

const (
	NotifyNone   NotifyChannel = "none"
	NotifyBell   NotifyChannel = "bell"
	NotifyOSC9   NotifyChannel = "osc9"   // iTerm2, Ghostty, WezTerm, Windows Terminal
	NotifyOSC777 NotifyChannel = "osc777" // rxvt-unicode, foot, Ghostty, VTE
	NotifyAuto   NotifyChannel = "auto"   // OSC 9 or 777 for known terminals, else the bell
)

// ParseNotifyChannel maps a config value; unknown values are "none".
func ParseNotifyChannel(s string) NotifyChannel {
	switch NotifyChannel(strings.ToLower(strings.TrimSpace(s))) {
	case NotifyBell:
		return NotifyBell
	case NotifyOSC9, "osc":
		return NotifyOSC9
	case NotifyOSC777:
		return NotifyOSC777
	case NotifyAuto, "on", "true":
		return NotifyAuto
	}
	return NotifyNone
}

// ResolveNotify turns "auto" into a concrete channel for the terminal.
func ResolveNotify(ch NotifyChannel, env Env) NotifyChannel {
	if ch != NotifyAuto {
		return ch
	}
	get := func(k string) string { v, _ := env(k); return v }
	switch get("TERM_PROGRAM") {
	case "iTerm.app", "WezTerm", "ghostty":
		return NotifyOSC9
	}
	if get("WT_SESSION") != "" || get("KITTY_WINDOW_ID") != "" {
		return NotifyOSC9
	}
	if get("VTE_VERSION") != "" || strings.Contains(get("TERM"), "foot") || strings.Contains(get("TERM"), "rxvt") {
		return NotifyOSC777
	}
	return NotifyBell
}

// notifyField makes untrusted text safe inside an OSC string: sanitised to
// one line, without ';' (the OSC 777 field separator), at most n cells.
func notifyField(s string, n int) string {
	s = Sanitize(s, Inline)
	s = strings.ReplaceAll(s, ";", ",")
	return Truncate(strings.TrimSpace(s), n)
}

// NotifySeq returns the bytes that raise a notification on channel ch
// ("" for none). Title and body are sanitised and capped. Inside tmux the
// OSC forms are wrapped in a DCS passthrough (tmux needs
// allow-passthrough on); the bell needs no wrapping.
func NotifySeq(ch NotifyChannel, title, body string, inTmux bool) string {
	title, body = notifyField(title, 60), notifyField(body, 120)
	var seq string
	switch ch {
	case NotifyBell:
		return "\a"
	case NotifyOSC9:
		msg := title
		if body != "" {
			msg += ": " + body
		}
		seq = ansi.Notify(msg)
	case NotifyOSC777:
		seq = "\x1b]777;notify;" + title + ";" + body + "\x07"
	default:
		return ""
	}
	if inTmux {
		return TmuxPassthrough(seq)
	}
	return seq
}

// TmuxPassthrough wraps seq so tmux forwards it to the outer terminal.
func TmuxPassthrough(seq string) string {
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}

// ---- tmux hints (TERM-22, LAUNCH-18) ----

// ErrNoTmux is returned by TmuxWarnings outside tmux.
var ErrNoTmux = errors.New("term: not inside tmux")

// TmuxRunner runs `tmux <args>` and returns its trimmed stdout.
type TmuxRunner func(args ...string) (string, error)

// ExecTmux is the production TmuxRunner (1 s timeout).
func ExecTmux(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", args...).Output()
	return strings.TrimSpace(string(out)), err
}

// TmuxWarnings checks the tmux options sxh benefits from, once at
// start-up (design §5.7). It only reads options: tmux configuration is
// never written. A failed query produces no warning.
func TmuxWarnings(env Env, run TmuxRunner) []string {
	if v, _ := env("TMUX"); v == "" || run == nil {
		return nil
	}
	var out []string
	if v, err := run("show-options", "-gv", "focus-events"); err == nil && v == "off" {
		out = append(out, "tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf and reattach for focus tracking")
	}
	if v, err := run("show-options", "-sv", "extended-keys"); err == nil && v == "off" {
		out = append(out, "tmux extended-keys off · add 'set -s extended-keys on' to ~/.tmux.conf for shift+enter (/terminal-setup)")
	}
	return out
}

// AlignTabColumns lines up tab-separated columns (directory listings,
// `ls -l`-style tables) across consecutive lines that contain tabs: each
// column is padded to its widest cell (display width) plus two spaces.
// Lines without tabs end a table. Tabs in a single line become 2 spaces
// of gap. Text without tabs is returned unchanged.
func AlignTabColumns(s string) string {
	if strings.IndexByte(s, '\t') < 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines); {
		if !strings.Contains(lines[i], "\t") {
			i++
			continue
		}
		j := i
		for j < len(lines) && strings.Contains(lines[j], "\t") {
			j++
		}
		var widths []int
		rows := make([][]string, j-i)
		for k := i; k < j; k++ {
			cells := strings.Split(lines[k], "\t")
			rows[k-i] = cells
			for c, cell := range cells[:len(cells)-1] {
				if c >= len(widths) {
					widths = append(widths, 0)
				}
				widths[c] = max(widths[c], Width(cell))
			}
		}
		for k, cells := range rows {
			var b strings.Builder
			for c, cell := range cells {
				b.WriteString(cell)
				if c < len(cells)-1 {
					b.WriteString(strings.Repeat(" ", widths[c]-Width(cell)+2))
				}
			}
			lines[i+k] = strings.TrimRight(b.String(), " ")
		}
		i = j
	}
	return strings.Join(lines, "\n")
}

// ---- a hook's terminal sequence (hook.terminal_sequence) ----

// hookSeqMax caps a hook's terminal sequence.
const hookSeqMax = 4096

// HookSequence checks an escape sequence a hook asked the client to
// write (the hook output field terminalSequence, Claude Code's rule:
// only the title and notification sequences OSC 0, 1, 2, 9, 99 and 777,
// and BEL) and returns what to write to the terminal ("" when any part
// is not allowed). The daemon checks it first; the terminal's owner
// checks it again, because whatever it writes the terminal obeys. Each
// sequence is ended with BEL; control characters in a payload go.
// Inside tmux the notification sequences (9, 99, 777) are wrapped in
// its passthrough; the title ones are tmux's own to handle.
func HookSequence(s string, inTmux bool) string {
	if s == "" || len(s) > hookSeqMax {
		return ""
	}
	var out strings.Builder
	for s != "" {
		if s[0] == '\a' {
			out.WriteByte('\a')
			s = s[1:]
			continue
		}
		if !strings.HasPrefix(s, "\x1b]") {
			return ""
		}
		body := s[2:]
		end, skip := -1, 0
		for i := 0; i < len(body); i++ {
			if body[i] == '\a' {
				end, skip = i, 1
				break
			}
			if body[i] == '\x1b' {
				if i+1 < len(body) && body[i+1] == '\\' {
					end, skip = i, 2
				}
				break
			}
		}
		if end < 0 {
			return ""
		}
		num, payload, has := strings.Cut(body[:end], ";")
		switch num {
		case "0", "1", "2", "9", "99", "777":
		default:
			return ""
		}
		payload = strings.Map(func(r rune) rune {
			if r < 32 || r == 127 || (r >= 128 && r <= 159) {
				return -1
			}
			return r
		}, payload)
		seq := "\x1b]" + num
		if has {
			seq += ";" + payload
		}
		seq += "\a"
		if inTmux && num != "0" && num != "1" && num != "2" {
			seq = TmuxPassthrough(seq)
		}
		out.WriteString(seq)
		s = body[end+skip:]
	}
	return out.String()
}
