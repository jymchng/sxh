package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// nudgeFixture is a fixture whose session the user's settings started
// in mode (metadata auto_default_nudge).
func nudgeFixture(t *testing.T, mode string) *fixture {
	t.Helper()
	link := daemonlink.NewFake()
	link.Snap = state.Snapshot{Session: state.SessionInfo{
		ID: "ses-1", Name: "calc-mod", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE",
		Config: map[string]string{"permission_mode": mode}, Metadata: map[string]string{metaAutoDefaultNudge: mode},
		CreatedAt: fixedNow.Add(-time.Hour), UpdatedAt: fixedNow,
	}}
	clock := anim.NewFakeClock(fixedNow)
	m := New(Options{
		Link: link, Caps: link.Caps, Role: daemonlink.RoleController, Snapshot: link.Snap,
		Term:  term.Caps{Glyphs: term.Unicode, Home: "/home/dev"},
		Theme: theme.Default(), Motion: anim.MotionFull, Clock: clock,
		Header:      transcript.Header{Version: "0.1.0", DaemonVersion: "0.1.0", Cwd: "~/src/calc"},
		HistoryPath: filepath.Join(t.TempDir(), "history.jsonl"), Workspace: "/home/dev/src/calc",
		Version: "0.1.0", Socket: "/tmp/sxh.sock",
	})
	m.ticker.Schedule = noTick
	f := &fixture{t: t, link: link, m: m, clock: clock}
	withCaps(f, tui3Features...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	f.run(m.runAttachHooks(), 0) // Init's attach hooks
	return f
}

// CONF-186: the user's settings started the session in manual, accept
// edits or plan mode: Claude Code 2.1.341's question, once. Yes writes
// permissions.defaultMode "auto" to the user settings and switches the
// session; No keeps the mode; both record hasSeenAutoDefaultNudge.
func TestAutoDefaultNudge(t *testing.T) {
	for mode, keep := range map[string]string{"default": "manual mode", "acceptEdits": "accept edits", "plan": "plan mode"} {
		f := nudgeFixture(t, mode)
		s := f.screen()
		for _, want := range []string{"Make auto mode your default permission mode?",
			"Auto mode lets sxh handle permission prompts automatically. sxh checks each tool call for risky actions",
			"❯ Yes, set auto mode as my default permission mode", "No, keep " + keep, "enter to confirm · esc to decline"} {
			if !strings.Contains(s, want) {
				t.Fatalf("%s: no %q:\n%s", mode, want, s)
			}
		}
		if strings.Contains(s, "1. Yes") {
			t.Fatalf("%s: numbered options:\n%s", mode, s)
		}
	}

	f := nudgeFixture(t, "default")
	f.key("enter")
	if strings.Contains(f.screen(), "Make auto mode") {
		t.Fatal("still open after Yes")
	}
	up := f.link.CallsTo("settings.update")
	if len(up) != 1 {
		t.Fatalf("settings.update calls: %v", f.link.Calls())
	}
	p := up[0].Args[0].(map[string]any)
	if p["scope"] != "user" || p["key"] != "permissions.defaultMode" || p["value"] != "auto" || p["op"] != "set" {
		t.Fatalf("settings.update %v", p)
	}
	if got := configured(f); strings.Join(got, ",") != "auto" {
		t.Fatalf("configure = %v", got)
	}
	if !f.m.prefs.Bool(prefs.SeenAutoDefaultNudge, false) || !f.m.prefs.Bool(prefs.SeenAutoDefaultNotice, false) {
		t.Fatal("not recorded")
	}

	g := nudgeFixture(t, "acceptEdits")
	g.key("esc")
	if len(g.link.CallsTo("settings.update")) != 0 || len(configured(g)) != 0 || !g.m.prefs.Bool(prefs.SeenAutoDefaultNudge, false) {
		t.Fatalf("esc: %v", g.link.Calls())
	}

	// Claude Code 2.1.358 (live): Space keeps the question and says it
	// waits; a typed character closes it with no answer recorded and is
	// typed into the prompt.
	ty := nudgeFixture(t, "default")
	ty.key("space")
	if s := ty.screen(); !strings.Contains(s, "Not answered yet · ↑/↓ to choose · esc to decline") {
		t.Fatalf("space:\n%s", s)
	}
	ty.key("j")
	ty.key("x")
	if s := ty.screen(); strings.Contains(s, "Make auto mode") || !strings.Contains(s, "❯\u00a0 jx") {
		t.Fatalf("typed through:\n%s", s)
	}
	if len(ty.link.CallsTo("settings.update")) != 0 || ty.m.prefs.Bool(prefs.SeenAutoDefaultNudge, false) {
		t.Fatalf("an answer was recorded: %v", ty.link.Calls())
	}

	h := nudgeFixture(t, "default")
	h.m.prefs = h.m.prefs.With(prefs.SeenAutoDefaultNudge, true)
	h.m.dlg.Remove(dialogs.AutoDefaultNudgeID)
	feature[autoDefaultUI](h.m, "auto_default_nudge").done = false
	if h.m.autoDefaultNudge(); strings.Contains(h.screen(), "Make auto mode") {
		t.Fatal("asked again")
	}
}

// Text typed in one burst over the question reaches the prompt in its
// order: the question closes and the key is handled in one step (the
// rewind menu shuffled such text when each key was a message of its own).
func TestAutoDefaultNudgeKeepsTheOrderOfABurst(t *testing.T) {
	f := nudgeFixture(t, "default")
	for _, r := range "  config" {
		// No message a key returns is delivered before the next key.
		f.m.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if s := f.screen(); !strings.Contains(s, "❯\u00a0  config") {
		t.Fatalf("typed over the question:\n%s", s)
	}
}
