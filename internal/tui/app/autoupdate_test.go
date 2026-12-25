package app

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// OWN-101: the auto-updater checks at start and every 30 minutes until
// an update is installed; the notifications row reads Claude Code's
// lines; a later check that succeeds clears a failure; a disabled
// updater stops.
func TestAutoUpdaterStates(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	m := f.m
	if v := m.statusValue(statusline.ValAutoUpdater); v != "" {
		t.Fatalf("no updater: %q", v)
	}
	calls := 0
	m.o.AutoUpdate = func(context.Context) UpdateResult { calls++; return UpdateResult{Status: "install_failed"} }
	cmd := m.autoUpdateCheck()
	if cmd == nil || m.autoUpdateCheck() != nil {
		t.Fatal("a check while one runs")
	}
	if v := m.statusValue(statusline.ValAutoUpdater); v != "" {
		t.Fatalf("first check shows %q (Claude Code shows nothing before a first result)", v)
	}
	done := cmd().(autoUpdateDone)
	if next := m.autoUpdateDone(done.r); next == nil {
		t.Fatal("no next check after a failure")
	}
	if v := m.statusValue(statusline.ValAutoUpdater); v != statusline.AutoUpdaterFailed {
		t.Fatalf("after failure: %q", v)
	}
	// The next check: `Checking for updates…`, then up to date clears
	// the failure.
	m.o.AutoUpdate = func(context.Context) UpdateResult { calls++; return UpdateResult{Status: "up_to_date"} }
	cmd = m.autoUpdateCheck()
	if v := m.statusValue(statusline.ValAutoUpdater); v != statusline.AutoUpdaterChecking {
		t.Fatalf("while checking: %q", v)
	}
	m.autoUpdateDone(cmd().(autoUpdateDone).r)
	if v := m.statusValue(statusline.ValAutoUpdater); v != "" {
		t.Fatalf("failure not cleared: %q", v)
	}
	// Installed: shown, no more checks.
	m.o.AutoUpdate = func(context.Context) UpdateResult { calls++; return UpdateResult{Status: "success", Version: "9.9.9"} }
	if next := m.autoUpdateDone(m.autoUpdateCheck()().(autoUpdateDone).r); next != nil {
		t.Fatal("checks go on after an install")
	}
	if v := m.statusValue(statusline.ValAutoUpdater); v != statusline.AutoUpdaterInstalled {
		t.Fatalf("installed: %q", v)
	}
	if m.autoUpdateCheck() != nil || calls != 3 {
		t.Fatalf("calls %d", calls)
	}

	// Disabled: stops quietly.
	g := newFixture(t, daemonlink.RoleController)
	g.m.o.AutoUpdate = func(context.Context) UpdateResult { return UpdateResult{Status: "disabled"} }
	if next := g.m.autoUpdateDone(g.m.autoUpdateCheck()().(autoUpdateDone).r); next != nil || g.m.autoUpdateCheck() != nil {
		t.Fatal("a disabled updater checks again")
	}
	if v := g.m.statusValue(statusline.ValAutoUpdater); v != "" {
		t.Fatalf("disabled shows %q", v)
	}
}

// OWN-101: runtime.restarting shows the daemon's line on the
// notifications row.
func TestRuntimeRestartingNotice(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.emit(f.eph("runtime.restarting", map[string]any{
		"session_id": "ses-1", "reason": "settings", "phase": "restarting", "keys": []string{"providers"},
		"message": "sxh-daemon settings changed (providers) · restarting to apply",
	}))
	if got := f.m.toasts.Current(f.m.now); got != "sxh-daemon settings changed (providers) · restarting to apply" {
		t.Fatalf("toast %q", got)
	}
	f.emit(f.eph("runtime.restarting", map[string]any{
		"session_id": "ses-1", "reason": "settings", "phase": "invalid",
		"message": "sxh-daemon settings have an error and didn't load · run sxh doctor",
	}))
	if got := f.m.toasts.Current(f.m.now); got != "sxh-daemon settings have an error and didn't load · run sxh doctor" {
		t.Fatalf("toast %q", got)
	}
}

// OWN-121: the first check does not start with the program. It reads
// the settings through a child process, which ran beside the first
// frame and the first keys; it starts autoUpdateStartDelay later, once.
func TestAutoUpdaterFirstCheckWaitsForTheStart(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	m := f.m
	calls := 0
	m.o.AutoUpdate = func(context.Context) UpdateResult { calls++; return UpdateResult{Status: "up_to_date"} }
	m.runSetupHooks()
	st := autoUpd(m)
	if !st.due || st.checking {
		t.Fatalf("after the start: due %v checking %v, want due and not started", st.due, st.checking)
	}
	asked := false
	for _, fn := range deadlineHooks {
		if d := fn(m); d.Equal(m.now.Add(autoUpdateStartDelay)) {
			asked = true
		}
	}
	if !asked {
		t.Fatal("no frame is asked for at the time of the first check")
	}
	if cmd := m.runFrameHooks(); st.checking || !st.due {
		t.Fatalf("a frame of the start began the check (cmd %v)", cmd != nil)
	}
	m.now = m.now.Add(autoUpdateStartDelay)
	if _ = m.runFrameHooks(); !st.checking || st.due {
		t.Fatalf("the frame after the delay: checking %v due %v, want the check started", st.checking, st.due)
	}
	if _ = m.runFrameHooks(); st.due {
		t.Fatal("the first check came back")
	}
	if calls != 0 {
		t.Fatalf("the check ran on the update loop (%d calls)", calls)
	}
}
