package application

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
)

// A settings file changes on disk while a read of a session's settings
// is in flight, and the session's ConfigChange hooks are still deciding
// on the change: every reader of the session (the permission view, the
// session.configure validators) must see the same settings, the old ones
// until the hooks accept the change, the new ones after. Before, the
// read that straddled the reload returned the new files while the
// validator returned the held ones: the permission view reported
// disableBypassPermissionsMode and session.configure still accepted
// bypassPermissions (the ci flake of TestL3DefaultsReachTheSession).
func TestSettingsReloadHoldIsConsistent(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	t.Setenv(settings.EnvManagedFile, managed)
	t.Setenv(settings.EnvUserFile, filepath.Join(dir, "user-settings.json"))
	old := SettingsPollInterval
	SettingsPollInterval = time.Hour // the test drives the poll (tick)
	t.Cleanup(func() { SettingsPollInterval = old })
	s := newPermissionSettingsServices(t)
	m := s.settingsMod()
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "hold", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	agree := func(stage string, want bool) {
		t.Helper()
		view := m.policy(ctx, sess.ID, sess.WorkspacePath)
		err := m.validatePermissionMode(ctx, ConfigCheck{Session: sess, Key: ConfigPermissionMode, Value: string(permissions.ModeBypass)})
		if view.DisableBypass != (err != nil) {
			t.Fatalf("%s: the permission view says DisableBypass=%v, the validator says %v", stage, view.DisableBypass, err)
		}
		if view.DisableBypass != want {
			t.Fatalf("%s: DisableBypass=%v, want %v", stage, view.DisableBypass, want)
		}
	}
	agree("before the policy", false) // the session's last read

	release := make(chan struct{})
	gated := make(chan struct{}, 1)
	s.RegisterConfigChangeGate(func(_ context.Context, c ConfigChange) (bool, string) {
		if c.SessionID == sess.ID {
			select {
			case gated <- struct{}{}:
			default:
			}
			<-release
		}
		return false, ""
	})
	if err := os.WriteFile(managed, []byte(`{"permissions": {"disableBypassPermissionsMode": "disable"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// The next read of the session passes the frozen check, then the poll
	// reloads the files and the hooks start deciding, then the read goes
	// on.
	ticked := make(chan struct{})
	var armed atomic.Bool
	sessionReadHook = func(id string) {
		if id != sess.ID || !armed.CompareAndSwap(false, true) {
			return
		}
		go func() {
			m.tick()
			close(ticked)
		}()
		select {
		case <-gated:
		case <-time.After(10 * time.Second):
			t.Error("the ConfigChange gate never ran")
		}
	}
	t.Cleanup(func() { sessionReadHook = nil })
	agree("while the hooks decide", false)
	agree("while the hooks decide (again)", false)

	close(release)
	select {
	case <-ticked:
	case <-time.After(10 * time.Second):
		t.Fatal("the poll did not finish")
	}
	agree("after the hooks accepted", true)
}

// A session whose settings selection changed (session.configure of its
// profile, setting sources, ...) is not held at the settings it read
// under the old selection: those are no longer its settings.
func TestSettingsReloadHoldSkipsAnOldSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(settings.EnvManagedFile, filepath.Join(dir, "managed-settings.json"))
	t.Setenv(settings.EnvUserFile, filepath.Join(dir, "user-settings.json"))
	old := SettingsPollInterval
	SettingsPollInterval = time.Hour
	t.Cleanup(func() { SettingsPollInterval = old })
	s := newPermissionSettingsServices(t)
	m := s.settingsMod()
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "sel", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	change := []settings.Change{{Scope: settings.ScopeUser, Path: filepath.Join(dir, "user-settings.json")}}
	m.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
	m.mu.Lock()
	held := m.holdLocked(change)
	for id := range held {
		delete(m.frozen, id)
	}
	m.mu.Unlock()
	if held[sess.ID] == nil {
		t.Fatal("a session that read its settings is not held")
	}
	m.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
	m.forget() // the selection changed
	m.mu.Lock()
	held = m.holdLocked(change)
	m.mu.Unlock()
	if len(held) != 0 {
		t.Fatalf("held at settings of the old selection: %v", held)
	}
}
