package application

import (
	"context"
	"testing"
)

// A session's options are read between the validation of a change and
// its storage: the read must not keep the old options afterwards. Before,
// a print session could miss its local settings for 200 ms, and with
// them the "always allow this command" suggestion of a permission
// request (ci 51089423268, parity scenario sdk/control).
func TestSelectionReadDuringConfigure(t *testing.T) {
	s := newPermissionSettingsServices(t)
	m := s.settingsMod()
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "sel", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	// Validators run in key order: this one reads after every other.
	s.RegisterConfigValidator("zz_read", func(ctx context.Context, _ ConfigCheck) error {
		if m.selection(ctx, sess.ID).nonInteractive {
			t.Error("the change was visible before it was stored")
		}
		return nil
	})
	if _, err := s.SessionConfigure(ctx, sess.ID, map[string]string{ConfigNonInteractive: "true", "zz_read": "1"}, "test"); err != nil {
		t.Fatal(err)
	}
	if !m.selection(ctx, sess.ID).nonInteractive {
		t.Fatal("the options read before the change was stored were kept")
	}
	if v := m.policy(ctx, sess.ID, sess.WorkspacePath); v.NoLocalRules {
		t.Fatal("a print session offers no rule for its local settings")
	}
}

// A read that fails is not kept as "no options".
func TestSelectionFailedReadNotKept(t *testing.T) {
	s := newPermissionSettingsServices(t)
	m := s.settingsMod()
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "sel", WorkspacePath: t.TempDir(), AllowUntrusted: true,
		Config: map[string]string{ConfigNonInteractive: "true"}})
	if err != nil {
		t.Fatal(err)
	}
	m.forget()
	gone, cancel := context.WithCancel(ctx)
	cancel()
	m.selection(gone, sess.ID)
	if !m.selection(ctx, sess.ID).nonInteractive {
		t.Fatal("a failed read was kept as an empty selection")
	}
}
