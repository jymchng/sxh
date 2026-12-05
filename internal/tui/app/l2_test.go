package app

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// crlf translates LF to CRLF: the program writes as to a raw-mode TTY
// (ONLCR off), the emulator needs explicit carriage returns.
type crlf struct{ w io.Writer }

func (c crlf) Write(p []byte) (int, error) {
	if _, err := c.w.Write(bytes.ReplaceAll(p, []byte("\n"), []byte("\r\n"))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// l2 runs the real program (app.Run) against a FakeLink inside an x/vt
// terminal emulator.
type l2 struct {
	t    *testing.T
	emu  *vt.SafeEmulator
	link *daemonlink.FakeLink
	done chan struct{}
	info ExitInfo
	err  error
	mu   sync.Mutex
}

func startL2(t *testing.T, w, h int, setup ...func(*daemonlink.FakeLink)) *l2 {
	t.Helper()
	return startL2Out(t, w, h, nil, setup...)
}

// startL2Out is startL2 with the program's output passed through wrap
// (nil: unchanged), e.g. to count paints.
func startL2Out(t *testing.T, w, h int, wrap func(io.Writer) io.Writer, setup ...func(*daemonlink.FakeLink)) *l2 {
	t.Helper()
	emu := vt.NewSafeEmulator(w, h)
	link := daemonlink.NewFake()
	link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "l2", WorkspacePath: "/w", Status: "ACTIVE"}}
	for _, f := range setup { // capabilities and hooks before the program starts
		f(link)
	}
	snap, _ := link.Attach(context.Background(), "ses-1", daemonlink.RoleApprover)
	pr, pw := io.Pipe()
	go func() { _, _ = io.Copy(pw, emu) }() // always drain terminal replies
	x := &l2{t: t, emu: emu, link: link, done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		select {
		case <-x.done:
		case <-time.After(5 * time.Second):
			t.Error("program did not stop")
		}
		_ = pr.Close()
	})
	var out io.Writer = crlf{emu}
	if wrap != nil {
		out = wrap(out)
	}
	go func() {
		defer close(x.done)
		info, err := Run(ctx, Options{
			Link: link, Caps: link.Caps, Role: daemonlink.RoleApprover, Snapshot: snap,
			Term: term.Caps{Glyphs: term.Unicode}, Theme: theme.Default(), Motion: anim.MotionReduced,
			Header:      transcript.Header{Version: "0.1.0", DaemonVersion: "0.1.0", Cwd: "/w"},
			HistoryPath: filepath.Join(t.TempDir(), "h.jsonl"), Workspace: "/w", Version: "0.1.0",
		}, tea.WithInput(pr), tea.WithOutput(out), tea.WithWindowSize(w, h),
			tea.WithColorProfile(colorprofile.ANSI256), tea.WithoutSignals())
		x.mu.Lock()
		x.info, x.err = info, err
		x.mu.Unlock()
	}()
	// Ready: the idle footer's last hint (`? for shortcuts`, or the
	// background-tasks pill's `↓ to manage`, which replaces it).
	x.waitForAny("? for shortcuts", "↓ to manage")
	for !link.Streaming() {
		time.Sleep(5 * time.Millisecond)
	}
	return x
}

func (x *l2) screen() string {
	var b strings.Builder
	for y := 0; y < x.emu.Height(); y++ {
		var line strings.Builder
		for cx := 0; cx < x.emu.Width(); cx++ {
			c := x.emu.CellAt(cx, y)
			if c == nil || c.Content == "" {
				if c != nil && c.Width == 0 {
					continue
				}
				line.WriteByte(' ')
				continue
			}
			line.WriteString(c.Content)
			cx += max(c.Width, 1) - 1
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// stable returns the screen once two reads 30ms apart agree (the
// renderer writes frames incrementally).
func (x *l2) stable() string {
	prev := x.screen()
	for i := 0; i < 50; i++ {
		time.Sleep(30 * time.Millisecond)
		cur := x.screen()
		if cur == prev {
			return cur
		}
		prev = cur
	}
	return prev
}

// waitForAny waits until the screen shows one of wants.
func (x *l2) waitForAny(wants ...string) string {
	x.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := x.screen()
		for _, want := range wants {
			if strings.Contains(s, want) {
				return x.stable()
			}
		}
		if time.Now().After(deadline) {
			x.t.Fatalf("timed out waiting for one of %q; screen:\n%s", wants, s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (x *l2) waitFor(want string) string {
	x.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := x.screen()
		if strings.Contains(s, want) {
			if s = x.stable(); strings.Contains(s, want) {
				return s
			}
		}
		if time.Now().After(deadline) {
			x.t.Fatalf("timed out waiting for %q; screen:\n%s", want, s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (x *l2) waitGone(text string) string {
	x.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := x.screen()
		if !strings.Contains(s, text) {
			if s = x.stable(); !strings.Contains(s, text) {
				return s
			}
		}
		if time.Now().After(deadline) {
			x.t.Fatalf("timed out waiting for %q to disappear; screen:\n%s", text, s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (x *l2) waitCall(method string, n int) []daemonlink.FakeCall {
	x.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c := x.link.CallsTo(method); len(c) >= n {
			return c
		}
		if time.Now().After(deadline) {
			x.t.Fatalf("timed out waiting for %d %s calls; got %+v", n, method, x.link.Calls())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (x *l2) key(code rune, mod tea.KeyMod) {
	x.emu.SendKey(vt.KeyPressEvent{Code: code, Mod: mod})
}

func (x *l2) startTurn(input string) {
	now := time.Now()
	ev := x.link.Event("turn.started", map[string]any{"turn_id": "turn-1"})
	ev.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: input, Status: state.TurnRunning, StartedAt: &now, CreatedAt: now}
	user := x.link.Event("message.created", map[string]any{"item_id": "it-1", "turn_id": "turn-1", "type": state.ItemUser})
	user.Item = item("it-1", "turn-1", state.ItemUser, user.Sequence, map[string]any{"text": input})
	x.link.Emit(ev, user)
}

func TestL2SubmitStreamToolApprove(t *testing.T) {
	x := startL2(t, 100, 30)
	x.emu.SendText("list the files here")
	x.waitFor("❯ list the files here")
	x.key(tea.KeyEnter, 0)
	calls := x.waitCall("turn.submit", 1)
	if calls[0].Args[1] != "list the files here" {
		t.Fatalf("submitted %v", calls[0].Args)
	}
	x.startTurn("list the files here")
	x.link.Emit(x.link.Ephemeral("message.delta", map[string]any{"turn_id": "turn-1", "delta": "Listing the "}))
	x.link.Emit(x.link.Ephemeral("message.delta", map[string]any{"turn_id": "turn-1", "delta": "workspace now."}))
	x.waitFor("Listing the workspace now.")
	x.waitFor("esc to interrupt")

	call := x.link.Event("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-2", "turn-1", state.ItemToolCall, call.Sequence, map[string]any{"call_id": "c1", "name": "execute_shell", "arguments": map[string]any{"command": "ls"}})
	perm := x.link.Event("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "execute_shell", "state": "PENDING", "expires_at": time.Now().Add(10 * time.Minute).UnixNano()})
	x.link.Emit(call, perm)
	x.waitFor("● Bash(ls)")
	scr := x.waitFor("Do you want to proceed?")
	for _, want := range []string{"Bash command", "❯ 1. Yes", "Esc to cancel · Tab to amend", "● Bash(ls)"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	x.key('1', 0)
	dec := x.waitCall("permission.decide", 1)
	if d := dec[0].Args[1].(daemonlink.Decision); !d.Approve || dec[0].Args[0] != "ap-1" {
		t.Fatalf("decision %+v", dec[0].Args)
	}
	x.link.Emit(x.link.Event("permission.approved", map[string]any{"approval_id": "ap-1", "state": "APPROVED", "resolved_by": x.link.ClientID()}))
	x.waitGone("Do you want to proceed?")
	res := x.link.Event("message.created", map[string]any{"item_id": "it-3", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("it-3", "turn-1", state.ItemToolResult, res.Sequence, map[string]any{"call_id": "c1", "output": map[string]any{"output": "go.mod\nmain.go", "is_error": false}})
	x.link.Emit(res)
	// The finished listing folds into a group (REND-24); ctrl+o shows the
	// call with its result.
	x.waitFor("Listed 1 directory (ctrl+o to expand)")
	x.key('o', tea.ModCtrl)
	scr = x.waitFor("main.go")
	if !strings.Contains(scr, "⎿  go.mod") {
		t.Fatalf("tool result not rendered under the call:\n%s", scr)
	}
}

func TestL2ResizeMidStream(t *testing.T) {
	x := startL2(t, 100, 30)
	x.startTurn("explain")
	long := strings.Repeat("word ", 60)
	x.link.Emit(x.link.Ephemeral("message.delta", map[string]any{"turn_id": "turn-1", "delta": long}))
	x.waitFor("word word")
	x.emu.Resize(60, 20)
	x.link.Send(tea.WindowSizeMsg{Width: 60, Height: 20})
	x.link.Emit(x.link.Ephemeral("message.delta", map[string]any{"turn_id": "turn-1", "delta": "END"}))
	scr := x.waitFor("END")
	for i, l := range strings.Split(strings.TrimRight(scr, "\n"), "\n") {
		if ansi.StringWidth(l) > 60 {
			t.Fatalf("line %d wider than 60 after resize: %q", i, l)
		}
	}
	if !strings.Contains(scr, "esc to interrupt") {
		t.Fatalf("spinner lost after resize:\n%s", scr)
	}
}

func TestL2EscInterrupts(t *testing.T) {
	x := startL2(t, 80, 24)
	x.startTurn("long task")
	x.waitFor("esc to interrupt")
	x.key(tea.KeyEscape, 0)
	c := x.waitCall("turn.cancel", 1)
	if c[0].Args[1] != "turn-1" {
		t.Fatalf("cancelled %v", c[0].Args)
	}
}

func TestL2DoubleCtrlCRestoresTerminal(t *testing.T) {
	x := startL2(t, 80, 24)
	if !x.emu.IsAltScreen() {
		t.Fatal("program should run in the alternate screen")
	}
	x.key('c', tea.ModCtrl)
	x.waitFor("Press Ctrl-C again to exit")
	x.key('c', tea.ModCtrl)
	select {
	case <-x.done:
	case <-time.After(5 * time.Second):
		t.Fatal("double ctrl+c did not exit")
	}
	if x.emu.IsAltScreen() {
		t.Fatal("alternate screen not restored on exit")
	}
	if x.emu.CursorHidden() {
		t.Fatal("cursor left hidden on exit")
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.err != nil || x.info.SessionID != "ses-1" {
		t.Fatalf("exit info %+v err %v", x.info, x.err)
	}
	if len(x.link.CallsTo("session.detach")) != 1 {
		t.Fatalf("expected a detach on exit, calls %+v", x.link.Calls())
	}
}
