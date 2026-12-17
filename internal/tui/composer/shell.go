package composer

import (
	"strings"
	"time"
)

// "!" shell mode (COMP-19). Typing "!" at the start of an empty draft
// switches the composer to shell mode: the prompt glyph becomes "!", the
// rules take the shellBorder colour and the footer says `! for shell
// mode`. Enter submits the command as a Submission with Shell set (the
// app runs it with session.shell). Backspace on an empty command, or Esc,
// leaves the mode. When the daemon cannot run user commands
// (Options.ShellUnavailable returns a reason) "!" is ordinary text and a
// toast names the missing capability.

// ShellMode reports shell mode.
func (m *Model) ShellMode() bool { return m.shell }

// SetShellMode switches shell mode (ignored while the daemon cannot run
// commands).
func (m *Model) SetShellMode(on bool) {
	if on && m.shellReason() != "" {
		return
	}
	m.shell = on
}

func (m *Model) shellReason() string {
	if m.opts.ShellUnavailable == nil {
		return "! shell mode needs daemon support (user_shell)"
	}
	return m.opts.ShellUnavailable()
}

// shellBang handles "!" typed at the start of an empty draft.
func (m *Model) shellBang() (Result, bool) {
	if m.shell || len(m.buf) != 0 {
		return Result{}, false
	}
	if why := m.shellReason(); why != "" {
		return Result{Toast: why, ToastFor: 3 * time.Second}, false
	}
	m.pushUndo(false)
	m.shell = true
	m.changed()
	return Result{Handled: true}, true
}

// shellHistory returns earlier shell commands (newest first) for Tab
// completion in shell mode.
func (m *Model) shellHistory() []string {
	var out []string
	for _, t := range m.browseList() {
		if strings.HasPrefix(t, "!") && len(t) > 1 {
			out = append(out, t[1:])
		}
	}
	return out
}

// shellComplete completes the command from shell history (Tab in shell
// mode): the newest earlier command that starts with the typed text.
func (m *Model) shellComplete() bool {
	prefix := string(m.buf)
	for _, c := range m.shellHistory() {
		if strings.HasPrefix(c, prefix) && c != prefix {
			m.pushUndo(false)
			m.buf = []rune(c)
			m.cur = len(m.buf)
			m.changed()
			return true
		}
	}
	return false
}

// shellGhost is the dim rest of the newest matching earlier command.
func (m *Model) shellGhost() string {
	if !m.shell || len(m.buf) == 0 || m.cur != len(m.buf) || m.histSuppressed() {
		return ""
	}
	prefix := string(m.buf)
	for _, c := range m.shellHistory() {
		if strings.HasPrefix(c, prefix) && c != prefix && !strings.Contains(c, "\n") {
			return c[len(prefix):]
		}
	}
	return ""
}
