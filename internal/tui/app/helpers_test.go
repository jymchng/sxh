package app

import (
	"encoding/json"
	"flag"
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/prefs/prefstest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

var update = flag.Bool("update", false, "rewrite golden files")

// fixedNow is the golden clock (design §7.6).
var fixedNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// shortTempDir is t.TempDir() with a short path, for directories whose
// path a test reads off the screen. t.TempDir() is $TMPDIR/<test
// name><number>/001, and on macOS $TMPDIR alone is 49 columns
// (/var/folders/…/T/): an 80-column dialog cuts such a path with "…" and
// the text the test waits for never shows.
func shortTempDir(t *testing.T) string {
	t.Helper()
	base := os.TempDir()
	if st, err := os.Stat("/tmp"); len(base) > len("/tmp/") && err == nil && st.IsDir() {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "sxt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// fixture builds a model over a FakeLink with a loaded session.
type fixture struct {
	t     *testing.T
	link  *daemonlink.FakeLink
	m     *Model
	clock *anim.FakeClock
	// prefs is the settings side of the daemon when the fixture has a
	// preference store (cfgFixture).
	prefs *prefstest.Daemon
}

func newFixture(t *testing.T, role daemonlink.Role) *fixture {
	t.Helper()
	link := daemonlink.NewFake()
	link.Snap = state.Snapshot{Session: state.SessionInfo{
		ID: "ses-1", Name: "calc-mod", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE",
		CreatedAt: fixedNow.Add(-time.Hour), UpdatedAt: fixedNow,
	}}
	clock := anim.NewFakeClock(fixedNow)
	m := New(Options{
		Link: link, Caps: link.Caps, Role: role, Snapshot: link.Snap,
		Term:  term.Caps{Glyphs: term.Unicode, Home: "/home/dev"},
		Theme: theme.Default(), Motion: anim.MotionFull, Clock: clock,
		Header:      transcript.Header{Version: "0.1.0", DaemonVersion: "0.1.0", Cwd: "~/src/calc"},
		HistoryPath: filepath.Join(t.TempDir(), "history.jsonl"), Workspace: "/home/dev/src/calc",
		Version: "0.1.0", Socket: "/tmp/sxh.sock",
	})
	m.ticker.Schedule = noTick
	f := &fixture{t: t, link: link, m: m, clock: clock}
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	return f
}

// noTick schedules nothing: frames are driven by advance().
func noTick(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }

// send runs one message through Update and executes the returned command
// chain synchronously (one level of batches), feeding results back.
func (f *fixture) send(msg tea.Msg) {
	f.t.Helper()
	_, cmd := f.m.Update(msg)
	f.run(cmd, 0)
}

func (f *fixture) run(cmd tea.Cmd, depth int) {
	if cmd == nil || depth > 8 {
		return
	}
	msg := cmd()
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			f.run(c, depth+1)
		}
	case anim.FrameMsg, tea.QuitMsg:
		// frames are driven explicitly with tick(); quit is observed via m.quiting
	default:
		if isTeaInternal(msg) {
			return
		}
		_, next := f.m.Update(msg)
		f.run(next, depth+1)
	}
}

func isTeaInternal(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.SuspendMsg, tea.ResumeMsg:
		return true
	}
	name := strings.ToLower(strings.TrimPrefix(typeName(msg), "*"))
	return strings.HasPrefix(name, "tea.") && !strings.HasPrefix(name, "tea.batchmsg")
}

func typeName(v any) string { return fmt.Sprintf("%T", v) }

// key sends a key press by its keystroke string (e.g. "enter", "ctrl+c",
// "a").
func (f *fixture) key(k string) {
	f.t.Helper()
	f.send(keyMsg(k))
}

// typeText sends each rune as a key press.
func (f *fixture) typeText(s string) {
	for _, r := range s {
		f.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	var mod tea.KeyMod
	parts := strings.Split(k, "+")
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl":
			mod |= tea.ModCtrl
		case "alt":
			mod |= tea.ModAlt
		case "shift":
			mod |= tea.ModShift
		}
	}
	name := parts[len(parts)-1]
	codes := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "backspace": tea.KeyBackspace,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
		"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd, "space": tea.KeySpace,
	}
	if c, ok := codes[name]; ok {
		return tea.KeyPressMsg{Code: c, Mod: mod}
	}
	r := []rune(name)[0]
	msg := tea.KeyPressMsg{Code: r, Mod: mod}
	if mod == 0 {
		msg.Text = name
	}
	return msg
}

// advance moves the clock and delivers a frame.
func (f *fixture) advance(d time.Duration) {
	f.clock.Advance(d)
	f.m.ticker = anim.Ticker{Schedule: noTick}
	f.send(anim.FrameMsg{Gen: 0, At: f.clock.Now()})
}

// emit applies daemon events.
func (f *fixture) emit(evs ...state.Event) {
	f.send(daemonlink.EventsMsg{SessionID: "ses-1", Events: evs})
}

func (f *fixture) ev(typ string, payload any) state.Event {
	e := f.link.Event(typ, payload)
	e.OccurredAt = f.clock.Now()
	e.Received = f.clock.Now()
	return e
}

func (f *fixture) eph(typ string, payload any) state.Event {
	e := f.link.Ephemeral(typ, payload)
	e.Received = f.clock.Now()
	return e
}

// screen renders plain text at the current size.
func (f *fixture) screen() string {
	lines, _ := f.m.Render(f.m.w, f.m.h)
	for i, l := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(l), " ")
	}
	return strings.Join(lines, "\n")
}

// checkFrame asserts the frame invariants: exactly h lines, each <= w.
func (f *fixture) checkFrame() {
	f.t.Helper()
	lines, _ := f.m.Render(f.m.w, f.m.h)
	if len(lines) != f.m.h {
		f.t.Fatalf("frame has %d lines, want %d", len(lines), f.m.h)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > f.m.w {
			f.t.Fatalf("line %d is %d cells wide (> %d): %q", i, w, f.m.w, ansi.Strip(l))
		}
	}
}

// golden compares (or rewrites with -update) testdata/golden/<name>.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (run go test -update): %v", path, err)
	}
	if string(want) != got {
		t.Errorf("golden %s mismatch\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}

// item builds a conversation item.
func item(id, turn, typ string, seq int64, content any) *state.Item {
	raw, _ := json.Marshal(content)
	return &state.Item{ID: id, SessionID: "ses-1", TurnID: turn, Type: typ, Seq: seq, Content: raw, CreatedAt: fixedNow}
}
