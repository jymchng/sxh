package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CONF-179: the first switch to auto mode shows the auto-mode notice
// once and records hasSeenAutoModeEntryWarning; skipAutoPermissionPrompt
// leaves it out.
func TestAutoModeEntryNotice(t *testing.T) {
	autoNoticeOn = true
	defer func() { autoNoticeOn = false }()
	f := newFixture(t, daemonlink.RoleApprover)
	f.configChanged("auto")
	if s := f.screen(); !strings.Contains(s, "Auto mode lets sxh handle permission prompts") {
		t.Fatalf("no notice:\n%s", s)
	}
	if !f.m.prefs.Bool(prefs.SeenAutoEntryWarning, false) {
		t.Fatal("not recorded")
	}

	g := newFixture(t, daemonlink.RoleApprover)
	g.m.prefs = g.m.prefs.With(prefs.SkipAutoPrompt, true)
	g.configChanged("auto")
	if strings.Contains(g.screen(), "Auto mode lets sxh") {
		t.Fatal("notice despite skipAutoPermissionPrompt")
	}
}
