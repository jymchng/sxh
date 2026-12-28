package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// autoFixture is a fixture whose session is in mode when the interface
// first sees it, with the auto mode notice on.
func autoFixture(t *testing.T, mode string, prep func(f *fixture)) *fixture {
	t.Helper()
	f := newFixture(t, daemonlink.RoleApprover)
	if prep != nil {
		prep(f)
	}
	f.configChanged(mode)
	autoNoticeState(f.m).done = false
	autoNoticeOn = true
	t.Cleanup(func() { autoNoticeOn = false })
	f.run(f.m.autoModeEntryNotice(), 0)
	return f
}

// CONF-179: a session that starts in auto mode shows the auto mode
// notice in the header once and records hasSeenAutoDefaultNotice;
// skipAutoPermissionPrompt leaves it out.
func TestAutoModeEntryNotice(t *testing.T) {
	f := autoFixture(t, "auto", nil)
	if s := f.screen(); !strings.Contains(s, "Auto mode lets sxh handle permission prompts") {
		t.Fatalf("no notice:\n%s", s)
	}
	if !f.m.prefs.Bool(prefs.SeenAutoDefaultNotice, false) {
		t.Fatal("not recorded")
	}

	g := autoFixture(t, "auto", func(g *fixture) { g.m.prefs = g.m.prefs.With(prefs.SkipAutoPrompt, true) })
	if strings.Contains(g.screen(), "Auto mode lets sxh") {
		t.Fatal("notice despite skipAutoPermissionPrompt")
	}
}

// D353-113, Claude Code 2.1.353 (live, captures cc-2.1.353/auto-notice):
// switching to auto mode during a session prints nothing, the first
// time too, and records nothing; 2.1.352 printed a long notice.
func TestAutoModeSwitchShowsNoNotice(t *testing.T) {
	f := autoFixture(t, "default", nil)
	before := f.screen()
	f.configChanged("auto")
	after := f.screen()
	if strings.Contains(after, "Auto mode lets sxh") || strings.Contains(after, "Auto mode is now") {
		t.Fatalf("a notice on the switch:\n%s", after)
	}
	if f.m.prefs.Bool(prefs.SeenAutoDefaultNotice, false) {
		t.Fatal("the switch recorded hasSeenAutoDefaultNotice")
	}
	if strings.Count(after, "\n") != strings.Count(before, "\n") {
		t.Fatalf("rows changed:\n%s\n--\n%s", before, after)
	}
	if n := len(f.m.s.Items()); n != 0 {
		t.Fatalf("%d transcript items after the switch", n)
	}
}

// Claude Code 2.1.358 (live, OWN-122): started with --permission-mode
// auto the header has no notice; with no flag it has. sxh showed it in
// both.
func TestAutoModeNoticeNotWithTheFlag(t *testing.T) {
	f := autoFixture(t, "auto", func(f *fixture) { f.m.o.ModeFromFlag = true })
	if s := f.screen(); strings.Contains(s, "Auto mode is now") || strings.Contains(s, "Auto mode lets sxh") {
		t.Fatalf("a notice with --permission-mode auto:\n%s", s)
	}
	if f.m.prefs.Bool(prefs.SeenAutoDefaultNotice, false) {
		t.Fatal("recorded as seen")
	}
}
