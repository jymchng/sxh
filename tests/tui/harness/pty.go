package harness

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
)

// ptyPoll is the screen polling interval of the pty backend.
const ptyPoll = 10 * time.Millisecond

// PTYTerminal runs a program on a real pseudo terminal whose output is
// fed to an in-process VT emulator.
type PTYTerminal struct {
	cmd  *exec.Cmd
	ptmx *os.File

	mu      sync.Mutex // guards emu, raw, tracker, titles, cols, rows
	emu     *vt.Emulator
	raw     []byte
	tracker *modeTracker
	titles  []string
	bells   int
	osc52   []string
	cols    int
	rows    int

	wmu     sync.Mutex // serialises writes to the pty
	replies chan []byte

	exited    chan struct{} // closed when the process has been reaped
	readDone  chan struct{} // closed when all its output has been consumed
	exitCode  int
	closeOnce sync.Once
}

// NewPTY returns an unstarted pty-backed terminal.
func NewPTY() *PTYTerminal { return &PTYTerminal{exitCode: -1} }

// Backend implements Terminal.
func (t *PTYTerminal) Backend() string { return BackendPTY }

// Start implements Terminal.
func (t *PTYTerminal) Start(c Command, cols, rows int) error {
	if t.cmd != nil {
		return errors.New("harness: terminal already started")
	}
	ptmx, tty, err := pty.Open()
	if err != nil {
		return fmt.Errorf("harness: open pty: %w", err)
	}
	if err := pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		_ = ptmx.Close()
		_ = tty.Close()
		return fmt.Errorf("harness: set pty size: %w", err)
	}
	cmd := exec.Command(c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	if cmd.Env == nil {
		cmd.Env = []string{}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}

	t.ptmx, t.cols, t.rows = ptmx, cols, rows
	t.emu = vt.NewEmulator(cols, rows)
	t.tracker = newModeTracker()
	t.replies = make(chan []byte, 64)
	t.exited, t.readDone = make(chan struct{}), make(chan struct{})
	t.emu.SetCallbacks(vt.Callbacks{ // called under t.mu, inside emu.Write
		Title: func(s string) { t.titles = append(t.titles, s) },
		Bell:  func() { t.bells++ },
	})
	// The emulator does not model the kitty keyboard protocol; answer the
	// flags query from the tracker so the program sees a kitty-capable
	// terminal, as it would in kitty, ghostty, foot or WezTerm.
	t.emu.RegisterCsiHandler(ansi.Command('?', 0, 'u'), func(ansi.Params) bool {
		t.reply(fmt.Sprintf("\x1b[?%du", t.tracker.kittyFlags()))
		return true
	})
	t.emu.RegisterOscHandler(52, func(data []byte) bool {
		t.osc52 = append(t.osc52, string(data))
		return true
	})

	if err := cmd.Start(); err != nil {
		_ = ptmx.Close()
		_ = tty.Close()
		_ = t.emu.Close()
		return fmt.Errorf("harness: start %s: %w", c.Path, err)
	}
	// The child holds the only slave descriptor now, so the master reads
	// EIO once the child (and anything it spawned) has gone.
	_ = tty.Close()
	t.cmd = cmd

	go t.readLoop()
	// Emulator replies (DA1, DECRQM, cursor position, colours) go back to
	// the program. This pipe MUST be drained for as long as the emulator
	// is written to: it is synchronous, and bubbletea's start-up queries
	// would otherwise block emu.Write forever.
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := t.emu.Read(buf)
			if n > 0 {
				t.write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for b := range t.replies {
			t.write(b)
		}
	}()
	go func() {
		err := cmd.Wait()
		t.exitCode = exitCodeOf(err)
		close(t.exited)
	}()
	return nil
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode() // -1 when killed by a signal
	}
	return -1
}

func (t *PTYTerminal) readLoop() {
	defer close(t.readDone)
	buf := make([]byte, 32*1024)
	for {
		n, err := t.ptmx.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.raw = append(t.raw, buf[:n]...)
			t.tracker.Feed(buf[:n])
			_, _ = t.emu.Write(buf[:n])
			t.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// reply queues bytes for the program without blocking the caller (which
// holds t.mu inside emu.Write).
func (t *PTYTerminal) reply(s string) {
	select {
	case t.replies <- []byte(s):
	default:
	}
}

func (t *PTYTerminal) write(b []byte) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	_, err := t.ptmx.Write(b)
	return err
}

// Send implements Terminal.
func (t *PTYTerminal) Send(keys ...Key) error {
	for _, k := range keys {
		t.mu.Lock()
		m := t.tracker.modes()
		t.mu.Unlock()
		if err := t.write([]byte(k.Bytes(m))); err != nil {
			return fmt.Errorf("harness: send %s: %w", k.Name, err)
		}
	}
	return nil
}

// Type implements Terminal. Each rune is its own write, so the program
// reads key presses rather than one burst.
func (t *PTYTerminal) Type(text string) error {
	for _, r := range text {
		if err := t.write([]byte(string(r))); err != nil {
			return fmt.Errorf("harness: type: %w", err)
		}
	}
	return nil
}

// Paste implements Terminal.
func (t *PTYTerminal) Paste(text string) error {
	t.mu.Lock()
	bracketed := t.tracker.modes().BracketedPaste
	t.mu.Unlock()
	if err := t.write([]byte(pasteBytes(text, bracketed))); err != nil {
		return fmt.Errorf("harness: paste: %w", err)
	}
	return nil
}

// Resize implements Terminal.
func (t *PTYTerminal) Resize(cols, rows int) error {
	t.mu.Lock()
	t.emu.Resize(cols, rows)
	t.cols, t.rows = cols, rows
	t.mu.Unlock()
	if err := pty.Setsize(t.ptmx, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		return fmt.Errorf("harness: resize: %w", err)
	}
	return nil
}

// Screen implements Terminal.
func (t *PTYTerminal) Screen() Screen {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Screen{Cols: t.cols, Rows: t.rows, Lines: padLines(strings.Split(t.emu.String(), "\n"), t.rows)}
}

// ScreenANSI implements Terminal.
func (t *PTYTerminal) ScreenANSI() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Render()
}

// Scrollback returns the lines that scrolled off the main screen.
func (t *PTYTerminal) Scrollback() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	sb := t.emu.Scrollback()
	if sb == nil {
		return nil
	}
	var out []string
	for _, l := range sb.Lines() {
		out = append(out, strings.TrimRight(l.String(), " "))
	}
	return out
}

// Cell implements CellReader.
func (t *PTYTerminal) Cell(x, y int) (string, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.emu.CellAt(x, y)
	if c == nil {
		return "", 0
	}
	return c.Content, c.Width
}

func (t *PTYTerminal) hasExited() bool {
	select {
	case <-t.exited:
	default:
		return false
	}
	// Exited: wait (bounded) for the output still in the pty.
	select {
	case <-t.readDone:
	case <-time.After(500 * time.Millisecond):
	}
	return true
}

// WaitFor implements Terminal.
func (t *PTYTerminal) WaitFor(cond any, timeout time.Duration) (Screen, error) {
	return waitFor(t.Screen, t.hasExited, cond, timeout, ptyPoll)
}

// WaitStable implements Terminal.
func (t *PTYTerminal) WaitStable(quiet, timeout time.Duration) Screen {
	return waitStable(t.Screen, quiet, timeout, ptyPoll)
}

// Cursor implements Terminal.
func (t *PTYTerminal) Cursor() Cursor {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.emu.CursorPosition()
	return Cursor{X: p.X, Y: p.Y, Visible: !t.emu.CursorHidden()}
}

// Modes implements Terminal. Alt screen and cursor visibility come from
// the emulator; the rest from the program's output; Cooked from the
// pty's termios.
func (t *PTYTerminal) Modes() Modes {
	t.mu.Lock()
	m := t.tracker.modes()
	m.AltScreen = t.emu.IsAltScreen()
	m.CursorVisible = !t.emu.CursorHidden()
	t.mu.Unlock()
	m.Cooked, _ = cookedFd(int(t.ptmx.Fd()))
	return m
}

// Title implements Terminal.
func (t *PTYTerminal) Title() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.titles) == 0 {
		return ""
	}
	return t.titles[len(t.titles)-1]
}

// Titles returns every window title the program set, in order.
func (t *PTYTerminal) Titles() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.titles...)
}

// Bells returns how many BEL characters the program rang.
func (t *PTYTerminal) Bells() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bells
}

// OSC52 returns the payloads of the clipboard writes (OSC 52) the
// program made.
func (t *PTYTerminal) OSC52() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.osc52...)
}

// Output implements Terminal.
func (t *PTYTerminal) Output() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.raw...)
}

// Signal implements Terminal.
func (t *PTYTerminal) Signal(sig syscall.Signal) error {
	if t.cmd == nil || t.cmd.Process == nil {
		return errors.New("harness: terminal not started")
	}
	return t.cmd.Process.Signal(sig)
}

// WaitExit implements Terminal.
func (t *PTYTerminal) WaitExit(timeout time.Duration) (int, error) {
	select {
	case <-t.exited:
	case <-time.After(timeout):
		return -1, fmt.Errorf("program did not exit within %v", timeout)
	}
	t.hasExited() // drain
	return t.exitCode, nil
}

// Close implements Terminal.
func (t *PTYTerminal) Close() int {
	if t.cmd == nil {
		return -1
	}
	t.closeOnce.Do(func() {
		select {
		case <-t.exited:
		default:
			_ = t.cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-t.exited:
			case <-time.After(2 * time.Second):
				_ = t.cmd.Process.Kill()
				<-t.exited
			}
		}
		t.hasExited()
		_ = t.ptmx.Close()
		<-t.readDone
		t.mu.Lock()
		_ = t.emu.Close()
		t.mu.Unlock()
		close(t.replies)
	})
	return t.exitCode
}
