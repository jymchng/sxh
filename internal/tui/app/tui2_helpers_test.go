package app

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

// scriptLink is a FakeLink whose Call answers from per-method handlers
// (the plain FakeLink answers every Call with method-not-found).
type scriptLink struct {
	*daemonlink.FakeLink
	mu       sync.Mutex
	handlers map[string]func(p map[string]any) (any, error)
	calls    []scriptCall
}

type scriptCall struct {
	method string
	params map[string]any
}

func newScriptLink(features ...string) *scriptLink {
	fl := daemonlink.NewFake()
	base := []string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools"}
	fl.Caps = daemonlink.CapabilitiesFrom("0.0.0-fake", nil, append(base, features...))
	return &scriptLink{FakeLink: fl, handlers: map[string]func(map[string]any) (any, error){}}
}

func (l *scriptLink) on(method string, h func(p map[string]any) (any, error)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.handlers[method] = h
}

func (l *scriptLink) Call(ctx context.Context, method string, params, result any) error {
	raw, _ := json.Marshal(params)
	var p map[string]any
	_ = json.Unmarshal(raw, &p)
	l.mu.Lock()
	l.calls = append(l.calls, scriptCall{method, p})
	h := l.handlers[method]
	l.mu.Unlock()
	if h == nil {
		return l.FakeLink.Call(ctx, method, params, result)
	}
	v, err := h(p)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	out, _ := json.Marshal(v)
	return json.Unmarshal(out, result)
}

func (l *scriptLink) callsTo(method string) []scriptCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []scriptCall
	for _, c := range l.calls {
		if c.method == method {
			out = append(out, c)
		}
	}
	return out
}

// fixtureOpts configures newFixtureWith.
type fixtureOpts struct {
	role      daemonlink.Role
	link      *scriptLink
	noConnect bool
	opts      func(o *Options)
}

// newFixtureWith is newFixture with a scripted link, extra options, and
// optionally no initial connection.
func newFixtureWith(t *testing.T, fo fixtureOpts) *fixture {
	t.Helper()
	if fo.role == "" {
		fo.role = daemonlink.RoleApprover
	}
	if fo.link == nil {
		fo.link = newScriptLink()
	}
	mentionDebounce = 0
	link := fo.link
	link.Snap = state.Snapshot{Session: state.SessionInfo{
		ID: "ses-1", Name: "calc-mod", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE",
		CreatedAt: fixedNow.Add(-time.Hour), UpdatedAt: fixedNow,
	}}
	clock := anim.NewFakeClock(fixedNow)
	o := Options{
		Link: link, Caps: link.Caps, Role: fo.role, Snapshot: link.Snap,
		Term:  term.Caps{Glyphs: term.Unicode, Home: "/home/dev"},
		Theme: theme.Default(), Motion: anim.MotionFull, Clock: clock,
		Header:      transcript.Header{Version: "0.1.0", DaemonVersion: "0.1.0", Cwd: "~/src/calc"},
		HistoryPath: filepath.Join(t.TempDir(), "history.jsonl"), Workspace: "/home/dev/src/calc",
		Version: "0.1.0", Socket: "/tmp/sxh.sock",
	}
	if fo.opts != nil {
		fo.opts(&o)
	}
	m := New(o)
	m.ticker.Schedule = noTick
	f := &fixture{t: t, link: link.FakeLink, m: m, clock: clock}
	f.run(m.Init(), 0)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !fo.noConnect {
		f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	}
	return f
}

// lastLine is the last line of a screen (the footer).
func lastLine(scr string) string {
	lines := strings.Split(strings.TrimRight(scr, "\n"), "\n")
	return lines[len(lines)-1]
}

// composerLine is the first composer row (after the top rule).
func composerLine(f *fixture) string {
	lines := strings.Split(f.screen(), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "❯") || strings.HasPrefix(l, "!") {
			if i > 0 && strings.Contains(lines[i-1], "─") {
				return l
			}
		}
	}
	return ""
}

// paste sends bracketed-paste content.
func (f *fixture) paste(s string) { f.send(tea.PasteMsg{Content: s}) }

// syncExec runs ExecProcess commands synchronously for the test.
func syncExec(t *testing.T) {
	t.Helper()
	prev := execProcess
	execProcess = func(c *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
		return func() tea.Msg { return fn(c.Run()) }
	}
	t.Cleanup(func() { execProcess = prev })
}

// turnStarted emits a running turn.
func (f *fixture) turnStarted(id, input string) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": id})
	st.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: input, Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	f.emit(st)
}

// turnQueued emits a daemon-queued turn.
func (f *fixture) turnQueued(id, input string) {
	q := f.ev("turn.queued", map[string]any{"turn_id": id})
	q.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: input, Status: state.TurnQueued, CreatedAt: f.clock.Now()}
	f.emit(q)
}
