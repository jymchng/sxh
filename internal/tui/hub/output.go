package hub

// The output view of a shell job, as Claude Code's agents view opens one
// with Enter (2.1.337; docs/cc-parity/agents-hub-parity.md §10.3): the
// job's terminal, full screen. The output so far is replayed and what
// the job prints follows; every key goes to the job (what is typed is
// its input, Ctrl+C interrupts it), except Ctrl+Z, which returns to the
// list. A job that ends while the view is open leaves its output with a
// dim `— done · ctrl+z to return —` line; one that is stopped closes the
// view (`That session was stopped`). Output that is no longer kept (a
// stopped job, one that ended more than five minutes ago) opens no view:
// `Output no longer available — this shell command has exited`.
//
// The view is a terminal emulator at the size of the screen, fed with
// the raw output sxh-daemon keeps (session.shell_output); as every part
// of the hub it calls nothing: the keys are queued in the order typed
// and JobInputIntent asks the app to send them (TakeOutputInput).

import (
	"io"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/vt"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

type (
	// OpenJobIntent opens the output of a shell job: the app reads it
	// (session.shell_output) and calls OpenOutput, or OutputGone.
	OpenJobIntent struct{ SessionID, ShellID string }
	// JobInputIntent reports input for a shell job's terminal: the app
	// takes it with TakeOutputInput and writes it (session.shell_input).
	// The intents of several keys may arrive in any order; the queue
	// keeps the order typed.
	JobInputIntent struct{ SessionID, ShellID string }
	// CloseJobIntent reports that the output view closed.
	CloseJobIntent struct{ SessionID string }
)

// The view's messages, in Claude Code's words.
const (
	outputGoneText   = "Output no longer available — this shell command has exited"
	jobStoppedText   = "That session was stopped"
	jobRemovedText   = "That session was removed"
	jobNotRunning    = "That session isn't running — restart it first"
	outputKeep       = 256 << 10 // the output the view replays after a resize (the daemon's ring)
	noteJob          = "job"
	tagError         = 1 // statusline.Notice.Tag: the notice is an error
	outputMinCols    = 2
	outputMinRows    = 1
	endedLineSuccess = "done"
	endedLineFailure = "failed"
)

// endedLine is what Claude Code appends to the output of a job that
// ended (dim).
func endedLine(state string) string {
	word := endedLineSuccess
	if state == ShellFailed {
		word = endedLineFailure
	}
	return "\r\n\x1b[2m— " + word + " · ctrl+z to return —\x1b[0m\r\n"
}

// outputView is the open output of one shell job.
type outputView struct {
	sessionID, shellID string
	data               []byte // the output shown, for a replay at another size
	ended              bool   // the job is over: only Ctrl+Z acts
	emu                *vt.Emulator
	w, h               int
	sent               [2]int // the size last reported to the app

	mu      sync.Mutex
	pending []byte // input for the job that no key carried: terminal answers, pastes
}

// feed writes output to the emulator at its current size.
func (v *outputView) feed(p []byte) {
	if v.emu != nil && len(p) > 0 {
		_, _ = v.emu.Write(p)
	}
}

// resize rebuilds the emulator at w x h and replays the output: a
// terminal that is cleared and written again, as Claude Code repaints.
func (v *outputView) resize(w, h int) {
	w, h = max(w, outputMinCols), max(h, outputMinRows)
	if v.emu != nil && v.w == w && v.h == h {
		return
	}
	v.close()
	v.w, v.h = w, h
	emu := vt.NewEmulator(w, h)
	v.mu.Lock()
	v.emu = emu
	v.mu.Unlock()
	// The emulator answers terminal queries on a pipe that must be read
	// for as long as it is written to; the answers are the job's input.
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := emu.Read(buf)
			if n > 0 {
				v.mu.Lock()
				if v.emu == emu && !v.ended {
					v.pending = append(v.pending, buf[:n]...)
				}
				v.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	v.feed(v.data)
}

func (v *outputView) close() {
	if v.emu != nil {
		_ = v.emu.Close()
		v.mu.Lock()
		v.emu = nil
		v.mu.Unlock()
	}
}

func (v *outputView) add(p []byte) {
	v.data = append(v.data, p...)
	if len(v.data) > outputKeep+outputKeep/4 {
		v.data = append([]byte(nil), v.data[len(v.data)-outputKeep:]...)
	}
	v.feed(p)
}

// lines are the emulator's screen rows.
func (v *outputView) lines(w, h int) []string {
	v.resize(w, h)
	out := strings.Split(v.emu.Render(), "\n")
	for i, l := range out {
		out[i] = strings.TrimRight(l, "\r")
	}
	return layout.Fit(out, w, h)
}

// Output reports the open output view: the job's session and shell id.
func (h *Hub) Output() (sessionID, shellID string, open bool) {
	if h.out == nil {
		return "", "", false
	}
	return h.out.sessionID, h.out.shellID, true
}

// OutputRunning reports an open view whose job has not ended.
func (h *Hub) OutputRunning() bool { return h.out != nil && !h.out.ended }

// OpenOutput opens the output view of a shell job on what it printed so
// far; state is the job's state (a job that already ended shows its
// output and the ended line). An open peek closes, and the job's row is
// the one the user comes back to.
func (h *Hub) OpenOutput(sessionID, shellID string, data []byte, state string, now time.Time) {
	if h.out != nil {
		h.out.close()
	}
	h.now = now
	h.stashReply()
	h.peekOpen, h.peek, h.result = false, nil, ""
	h.comment, h.qPick, h.armed = false, 0, -1
	h.shortcuts, h.helpOpen = false, false
	h.disarm()
	h.unsay()
	h.out = &outputView{sessionID: sessionID, shellID: shellID}
	h.back = sessionID
	h.selectKey(sessionID)
	h.OutputData(sessionID, shellID, data, false, state, now)
}

// OutputData adds output to the open view. restart is true when older
// output was dropped by the daemon: the view starts again from data. A
// state that is not running ends the view: done and failed append the
// ended line, stopped closes it (OutputStopped).
func (h *Hub) OutputData(sessionID, shellID string, data []byte, restart bool, state string, now time.Time) {
	v := h.out
	if v == nil || v.sessionID != sessionID || v.shellID != shellID || v.ended {
		return
	}
	if restart {
		v.data = nil
		if v.emu != nil {
			w, hgt := v.w, v.h
			v.close()
			v.resize(w, hgt)
		}
	}
	v.add(data)
	switch state {
	case ShellRunning, "":
	case ShellStopped:
		h.OutputStopped(sessionID, now)
	default:
		v.mu.Lock()
		v.ended, v.pending = true, nil
		v.mu.Unlock()
		v.add([]byte(endedLine(state)))
	}
}

// OutputGone reports that the job's output is not kept (Enter on a job
// that was stopped or ended long ago): no view opens. When the view is
// open the job was stopped under it.
func (h *Hub) OutputGone(sessionID string, now time.Time) {
	if h.out != nil && h.out.sessionID == sessionID {
		h.OutputStopped(sessionID, now)
		return
	}
	h.now = now
	h.errorNote(outputGoneText)
}

// OutputStopped closes the view of a job that was stopped (Ctrl+C in the
// view, Ctrl+X elsewhere) or whose session was removed.
func (h *Hub) OutputStopped(sessionID string, now time.Time) {
	if h.out == nil || h.out.sessionID != sessionID {
		return
	}
	h.now = now
	h.closeOutput()
	if h.entries[sessionID] == nil {
		h.errorNote(jobRemovedText)
		return
	}
	h.errorNote(jobStoppedText)
}

// errorNote shows a notice in the error colour (Claude Code's setError).
func (h *Hub) errorNote(text string) {
	h.notes.Add(statusline.Notice{Key: noteJob, Text: text, Tag: tagError, Fold: newest,
		Invalidates: []string{noteArm, noteExit, noteProgress}}, h.now)
}

// closeOutput leaves the view: the job's row is selected and marked as
// the one the user came from.
func (h *Hub) closeOutput() {
	v := h.out
	if v == nil {
		return
	}
	v.close()
	h.out = nil
	h.back = v.sessionID
	h.selectKey(v.sessionID)
}

// TakeOutputInput returns the input queued for the job (the keys typed,
// pasted text, the terminal's answers to the job's queries), in order,
// and, when the view's size changed since the last call, the new size
// (cols > 0).
func (h *Hub) TakeOutputInput() (data string, cols, rows int) {
	v := h.out
	if v == nil || v.ended {
		return "", 0, 0
	}
	v.mu.Lock()
	data, v.pending = string(v.pending), nil
	v.mu.Unlock()
	if v.emu != nil && v.sent != [2]int{v.w, v.h} {
		v.sent = [2]int{v.w, v.h}
		cols, rows = v.w, v.h
	}
	return data, cols, rows
}

// OutputSized records the size the app already gave the job's terminal.
func (h *Hub) OutputSized(cols, rows int) {
	if h.out != nil {
		h.out.sent = [2]int{max(cols, outputMinCols), max(rows, outputMinRows)}
	}
}

// RawKey takes every key while the output view is open, before the
// keymap: Ctrl+Z returns to the list, any other key is the job's input
// (nothing once the job ended).
func (h *Hub) RawKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	v := h.out
	if v == nil {
		return false, nil
	}
	h.now = env.Now
	if msg.Keystroke() == "ctrl+z" {
		id := v.sessionID
		h.closeOutput()
		return true, emit(CloseJobIntent{SessionID: id})
	}
	if v.ended {
		return true, nil
	}
	data := keyBytes(msg)
	if data == "" {
		return true, nil
	}
	v.mu.Lock()
	v.pending = append(v.pending, data...)
	v.mu.Unlock()
	return true, emit(JobInputIntent{SessionID: v.sessionID, ShellID: v.shellID})
}

// keyBytes is what a terminal sends for a key press.
func keyBytes(msg tea.KeyPressMsg) string {
	k := msg.Keystroke()
	if s, ok := keySequences[k]; ok {
		return s
	}
	if rest, ok := strings.CutPrefix(k, "ctrl+"); ok && len(rest) == 1 {
		switch c := rest[0]; {
		case c >= 'a' && c <= 'z':
			return string(rune(c - 'a' + 1))
		case c == '@' || c == ' ':
			return "\x00"
		case c >= '[' && c <= '_':
			return string(rune(c - '[' + 0x1b))
		case c == '?':
			return "\x7f"
		}
	}
	if rest, ok := strings.CutPrefix(k, "alt+"); ok {
		if s, ok := keySequences[rest]; ok {
			return "\x1b" + s
		}
		if len([]rune(rest)) == 1 {
			return "\x1b" + rest
		}
	}
	if msg.Text != "" {
		return msg.Text
	}
	if len([]rune(k)) == 1 {
		return k
	}
	return ""
}

var keySequences = map[string]string{
	"enter": "\r", "tab": "\t", "shift+tab": "\x1b[Z", "backspace": "\x7f", "esc": "\x1b", "space": " ",
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"home": "\x1b[H", "end": "\x1b[F", "pgup": "\x1b[5~", "pgdown": "\x1b[6~",
	"insert": "\x1b[2~", "delete": "\x1b[3~",
	"ctrl+up": "\x1b[1;5A", "ctrl+down": "\x1b[1;5B", "ctrl+right": "\x1b[1;5C", "ctrl+left": "\x1b[1;5D",
	"shift+up": "\x1b[1;2A", "shift+down": "\x1b[1;2B", "shift+right": "\x1b[1;2C", "shift+left": "\x1b[1;2D",
	"f1": "\x1bOP", "f2": "\x1bOQ", "f3": "\x1bOR", "f4": "\x1bOS", "f5": "\x1b[15~", "f6": "\x1b[17~",
	"f7": "\x1b[18~", "f8": "\x1b[19~", "f9": "\x1b[20~", "f10": "\x1b[21~", "f11": "\x1b[23~", "f12": "\x1b[24~",
	"ctrl+space": "\x00", "ctrl+backspace": "\x08", "shift+enter": "\r", "ctrl+enter": "\r", "alt+enter": "\x1b\r",
}

// outputPaste queues pasted text as the job's input.
func (h *Hub) outputPaste(text string) {
	v := h.out
	if v == nil || v.ended || text == "" {
		return
	}
	// A terminal sends a pasted line break as Enter.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\r"), "\n", "\r")
	v.mu.Lock()
	v.pending = append(v.pending, text...)
	v.mu.Unlock()
}

// outputCursor is the terminal cursor inside the view.
func (v *outputView) cursor() (int, int, bool) {
	if v.emu == nil || v.emu.CursorHidden() {
		return 0, 0, false
	}
	p := v.emu.CursorPosition()
	return p.X, p.Y, true
}

var _ io.Reader = (*vt.Emulator)(nil)
