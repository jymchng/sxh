package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// baseFeatures are the features today's daemon advertises.
var baseFeatures = []string{"durable_events", "ephemeral_events", "replay", "multi_client", "approvals", "tools", "session_configure", "usage_events"}

// newFixtureWith builds a fixture whose daemon advertises base features
// plus features; prep may script the FakeLink before the model starts
// (attach hooks run during setup).
func newTUI4Fixture(t *testing.T, prep func(l *daemonlink.FakeLink), features ...string) *fixture {
	t.Helper()
	link := daemonlink.NewFake()
	link.Caps = daemonlink.CapabilitiesFrom("0.1.0", nil, append(append([]string(nil), baseFeatures...), features...))
	link.Snap = state.Snapshot{Session: state.SessionInfo{
		ID: "ses-1", Name: "calc-mod", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE",
		CreatedAt: fixedNow.Add(-time.Hour), UpdatedAt: fixedNow,
		Config: map[string]string{"model": "gpt-6-luna", "provider": "gateway"},
	}}
	if prep != nil {
		prep(link)
	}
	clock := anim.NewFakeClock(fixedNow)
	m := New(Options{
		Link: link, Caps: link.Caps, Role: daemonlink.RoleApprover, Snapshot: link.Snap,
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
	f.run(m.Init(), 0)
	return f
}

// command types a slash command and submits it.
func (f *fixture) command(text string) {
	f.t.Helper()
	f.typeText(text)
	f.key("enter")
}

// goldens renders the current screen at the four reference sizes, running
// setup on a fresh fixture for each size.
func goldens(t *testing.T, name string, mk func(t *testing.T) *fixture, setup func(f *fixture)) {
	t.Helper()
	for _, sz := range goldenSizes {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			f := mk(t)
			f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			setup(f)
			f.checkFrame()
			lines, _ := f.m.Render(sz[0], sz[1])
			base := fmt.Sprintf("%s_%dx%d", name, sz[0], sz[1])
			golden(t, base+".plain", f.screen()+"\n")
			golden(t, base+".ansi", strings.Join(lines, "\n")+"\n")
		})
	}
}

// lastParams decodes the params of the last call to method.
func lastParams(t *testing.T, l *daemonlink.FakeLink, method string, v any) {
	t.Helper()
	calls := l.CallsTo(method)
	if len(calls) == 0 {
		t.Fatalf("no call to %s; calls: %v", method, methodNames(l))
	}
	if err := daemonlink.Params(calls[len(calls)-1], v); err != nil {
		t.Fatal(err)
	}
}

func methodNames(l *daemonlink.FakeLink) []string {
	var out []string
	for _, c := range l.Calls() {
		out = append(out, c.Method)
	}
	return out
}

// toastText returns the visible toast.
func (f *fixture) toastText() string { return f.m.toasts.Current(f.m.now) }

// topID returns the id of the top dialog ("" when none).
func (f *fixture) topID() string {
	if d := f.m.dlg.Top(); d != nil {
		return d.ID()
	}
	return ""
}

// mustContain fails unless the screen contains every string.
func (f *fixture) mustContain(want ...string) {
	f.t.Helper()
	s := f.screen()
	for _, w := range want {
		if !strings.Contains(s, w) {
			f.t.Fatalf("screen lacks %q:\n%s", w, s)
		}
	}
}

// mustNotContain fails if the screen contains any of the strings.
func (f *fixture) mustNotContain(bad ...string) {
	f.t.Helper()
	s := f.screen()
	for _, b := range bad {
		if strings.Contains(s, b) {
			f.t.Fatalf("screen has %q:\n%s", b, s)
		}
	}
}

// footerText is the screen below the composer's bottom rule (the footer
// rows), so header text does not count as footer content.
func (f *fixture) footerText() string {
	lines := strings.Split(f.screen(), "\n")
	last := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "────") {
			last = i
		}
	}
	return strings.Join(lines[last+1:], "\n")
}
