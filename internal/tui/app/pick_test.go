package app

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/resume"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// pickDriver runs the standalone picker without a terminal.
type pickDriver struct {
	t    *testing.T
	pm   *pickModel
	quit bool
}

func (d *pickDriver) send(msg tea.Msg) {
	if d.quit || msg == nil {
		return
	}
	switch m := msg.(type) {
	case tea.BatchMsg:
		for _, c := range m {
			d.run(c)
		}
		return
	case tea.QuitMsg:
		d.quit = true
		return
	}
	_, cmd := d.pm.Update(msg)
	d.run(cmd)
}

func (d *pickDriver) run(cmd tea.Cmd) {
	if cmd != nil {
		d.send(cmd())
	}
}

func newPickDriver(t *testing.T) (*pickDriver, *daemonlink.FakeLink) {
	l := daemonlink.NewFake()
	scriptSessions(l)
	var r struct {
		Sessions []resume.Session `json:"sessions"`
	}
	if err := l.Call(context.Background(), "session.list", nil, &r); err != nil {
		t.Fatal(err)
	}
	pm := newPickModel(context.Background(), PickOptions{
		Link: l, Workspace: "/home/dev/src/calc", Term: term.Caps{Home: "/home/dev", Glyphs: term.Unicode},
		Clock: anim.NewFakeClock(fixedNow),
	}, r.Sessions)
	d := &pickDriver{t: t, pm: pm}
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	return d, l
}

// LAUNCH-02: `sxh -r` without an id shows the picker before attach.
func TestStandalonePickerChooses(t *testing.T) {
	d, l := newPickDriver(t)
	// The hint wraps; read it as one line.
	screen := strings.Join(strings.Fields(term.StripANSI(strings.Join(d.pm.Render(), "\n"))), " ")
	for _, want := range []string{"Resume session", "calc-mod", "fix flaky test", "esc to close"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("screen lacks %q:\n%s", want, screen)
		}
	}
	// Claude Code 2.1.358's `claude --resume` (live, captures
	// cc-2.1.358/resume-picker): the screen starts with a `─` rule, not
	// the `▔` of the pane inside a session, and the hint ends `esc to
	// close` (sxh said `esc to exit` under a `▔` rule).
	if top := term.StripANSI(d.pm.Render()[0]); top != strings.Repeat("─", 80) {
		t.Fatalf("top rule: %q", top)
	}
	d.send(keyMsg("down"))
	d.send(keyMsg("space"))
	if s := strings.Join(d.pm.Render(), "\n"); !strings.Contains(s, "fix the flaky test") {
		t.Fatalf("no preview:\n%s", s)
	}
	if s := term.StripANSI(strings.Join(d.pm.Render(), "\n")); !strings.Contains(s, "enter to resume · esc to go back") || strings.Contains(s, "Resume session") {
		t.Fatalf("the preview is not a pane of its own:\n%s", s)
	}
	d.send(keyMsg("esc")) // back to the list
	d.send(keyMsg("ctrl+r"))
	d.send(keyMsg("x"))
	d.send(keyMsg("enter"))
	if len(l.CallsTo("session.update")) != 1 {
		t.Fatal("rename not sent")
	}
	d.send(keyMsg("enter"))
	if !d.quit || d.pm.chosen != "ses-2" {
		t.Fatalf("quit %v chosen %q", d.quit, d.pm.chosen)
	}
}

func TestStandalonePickerEscAndCtrlC(t *testing.T) {
	d, _ := newPickDriver(t)
	d.send(keyMsg("esc"))
	if !d.quit || d.pm.chosen != "" {
		t.Fatalf("esc: quit %v chosen %q", d.quit, d.pm.chosen)
	}
	e, _ := newPickDriver(t)
	e.send(keyMsg("ctrl+c"))
	if !e.quit || e.pm.chosen != "" {
		t.Fatalf("ctrl+c: quit %v chosen %q", e.quit, e.pm.chosen)
	}
}
