package statusline

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

var now = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func ctx(s *state.Session) Ctx {
	return Ctx{S: s, Theme: theme.Default(), Glyphs: term.Unicode, Now: now, ComposerEmpty: true,
		Keys: func(a string) string {
			return map[string]string{"app:escape": "esc", "app:shortcuts": "?", "app:cycleMode": "shift+tab"}[a]
		}}
}

func sessionWith(cfg map[string]string) *state.Session {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s", Config: cfg}})
	return s
}

func plain(s string) string { return strings.TrimRight(ansi.Strip(s), " ") }

func TestFooterIdleAndBusy(t *testing.T) {
	c := ctx(sessionWith(nil))
	if got := plain(Footer(c, "", 80)); got != "  ? for shortcuts" {
		t.Fatalf("idle footer %q", got)
	}
	c.ComposerEmpty = false
	if got := plain(Footer(c, "", 80)); got != "" {
		t.Fatalf("typing hides the shortcuts hint, got %q", got)
	}
	c.Busy = true
	if got := plain(Footer(c, "", 80)); got != "  esc to interrupt" {
		t.Fatalf("busy footer %q", got)
	}
	c.Chord = "ctrl+x"
	if got := plain(Footer(c, "", 80)); got != "  ctrl+x …" {
		t.Fatalf("chord footer %q", got)
	}
}

// The mode indicator appears only when the daemon reports a mode; the
// cycle hint only when it can be cycled.
func TestFooterModeOnlyFromDaemon(t *testing.T) {
	c := ctx(sessionWith(nil))
	if strings.Contains(plain(Footer(c, "", 120)), "mode on") {
		t.Fatal("mode shown without daemon data")
	}
	c = ctx(sessionWith(map[string]string{"permission_mode": "acceptEdits"}))
	if got := plain(Footer(c, "", 120)); got != "  ⏵⏵ accept edits on · ? for shortcuts" {
		t.Fatalf("got %q", got)
	}
	c.Gate = func(g string) bool { return g == "session_configure" }
	// With the cycle hint, no `? for shortcuts` (Claude Code 2.1.336: the
	// hint shows only when no other does).
	if got := plain(Footer(c, "", 120)); got != "  ⏵⏵ accept edits on (shift+tab to cycle)" {
		t.Fatalf("got %q", got)
	}
	// At 40 columns the detail goes first.
	if got := plain(Footer(c, "", 40)); got != "  ⏵⏵ accept edits on (shift+tab to cycle)" && got != "  ⏵⏵ accept edits on" {
		t.Fatalf("40 cols: %q", got)
	}
	if got := plain(Footer(c, "", 30)); got != "  ⏵⏵ accept edits on" {
		t.Fatalf("30 cols: %q", got)
	}
}

func TestRightStatusRealDataOnly(t *testing.T) {
	s := sessionWith(nil)
	c := ctx(s)
	if got := plain(Footer(c, "", 80)); strings.Contains(got, "ctx") {
		t.Fatalf("context shown without usage: %q", got)
	}
	raw, _ := json.Marshal(map[string]any{"turn_id": "t1", "provider": "openai", "model": "gpt-6-luna"})
	ev := state.Event{}
	ev.Type, ev.Sequence, ev.Payload = "agent.started", 1, raw
	s.Apply(ev)
	// No model name on the footer (Claude Code shows none; owner decision
	// 2026-12-04, plan A2).
	got := plain(Footer(c, "", 80))
	if strings.Contains(got, "gpt-6-luna") || strings.Contains(got, "ctx") {
		t.Fatalf("right status %q", got)
	}
	// A toast replaces the right status.
	if got := plain(Footer(c, "copied 12 characters", 80)); !strings.HasSuffix(got, "copied 12 characters") || strings.Contains(got, "gpt-6-luna") {
		t.Fatalf("toast %q", got)
	}
	// Too narrow for both: the right side is dropped.
	if got := plain(Footer(c, "", 24)); got != "  ? for shortcuts" {
		t.Fatalf("narrow %q", got)
	}
}

func TestWarningRow(t *testing.T) {
	s := sessionWith(nil)
	c := ctx(s)
	if WarningRow(c, 80) != "" {
		t.Fatal("no warning expected")
	}
	s.SetConn(state.Conn{State: state.ConnReconnecting, RetryAt: now.Add(4 * time.Second)})
	if got := plain(WarningRow(c, 80)); got != "  ⚠ sxh-daemon connection lost · reconnecting in 4s" {
		t.Fatalf("got %q", got)
	}
	s.SetConn(state.Conn{State: state.ConnConnected})
	c.Role = "observer"
	if got := plain(WarningRow(c, 200)); !strings.Contains(got, "attached as observer") {
		t.Fatalf("got %q", got)
	}
	if w := ansi.StringWidth(WarningRow(c, 40)); w > 40 {
		t.Fatalf("warning row %d wide", w)
	}
}

func TestToasts(t *testing.T) {
	var ts Toasts
	ts.Show("esc again to clear", now, 800*time.Millisecond)
	if ts.Current(now.Add(799*time.Millisecond)) == "" || ts.Current(now.Add(800*time.Millisecond)) != "" {
		t.Fatal("timed toast window")
	}
	if !ts.Deadline().Equal(now.Add(800 * time.Millisecond)) {
		t.Fatal("deadline")
	}
	ts.Show("paste again to expand", now, 0)
	ts.KeyPressed()
	if ts.Current(now) != "" {
		t.Fatal("until-next-key toast survives a key")
	}
	ts.Show("a", now, time.Second)
	ts.Show("b", now, time.Second)
	if ts.Current(now) != "b" {
		t.Fatal("a newer toast replaces the current one")
	}
}

func TestRegisterSegmentSeam(t *testing.T) {
	RegisterSegment(Segment{Name: "test-agents", Priority: 30, Render: func(c Ctx) (string, string) {
		if c.S == nil || c.S.ID() != "seam" {
			return "", ""
		}
		return "← 2 agents", ""
	}})
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "seam"}})
	if got := plain(Footer(ctx(s), "", 80)); got != "  ← 2 agents · ? for shortcuts" {
		t.Fatalf("got %q", got)
	}
}

// PERM-08: bypassPermissions reads "⏵⏵ auto on" (owner decision
// 2026-12-05; Claude Code says "bypass permissions on"), in the error
// colour and without a cycle hint.
func TestFooterBypassReadsAutoOn(t *testing.T) {
	c := ctx(sessionWith(map[string]string{"permission_mode": "bypassPermissions"}))
	c.Gate = func(g string) bool { return g == "session_configure" }
	got := plain(Footer(c, "", 120))
	if got != "  ⏵⏵ auto on · ? for shortcuts" || strings.Contains(got, "bypass") {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(Footer(c, "", 120), c.Theme.Render(theme.Error, "⏵⏵ auto on")) {
		t.Fatalf("bypass indicator not in the error colour: %q", Footer(c, "", 120))
	}
}
