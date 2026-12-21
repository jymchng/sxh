package extmodule

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
)

// TestSelectionCacheFollowsOwnConfig: a session's cached selection
// (inheritedSelection) is not used once the session's own config
// differs from the one it was worked out from. session.configure drops
// it only through an event listener that runs after the call returned,
// so a view right after `session.configure {reduced_mode}` saw the old
// variant: TestManagedPluginsWhereOnlyManagedHooksRun failed under load
// with the normal session's skills and hooks in safe and bare mode.
func TestSelectionCacheFollowsOwnConfig(t *testing.T) {
	m := New()
	now := time.Now()
	parent := mcpSel{dynamic: `{"mcpServers":{}}`}
	m.sels = map[string]selAnswer{"s": {own: mcpSel{}, sel: parent, at: now}}
	// The same own config: the cached answer (no session read).
	if got := m.inheritedSelection(context.Background(), "s", map[string]string{}); got != parent {
		t.Fatalf("same config: %+v, want the cached %+v", got, parent)
	}
	for _, mode := range []string{application.ReducedSafe, application.ReducedBare} {
		own, _ := selOf(map[string]string{application.ConfigReducedMode: mode})
		if m.sels["s"].fresh(own, now) {
			t.Errorf("reduced_mode %q: the answer cached for the old config is still used", mode)
		}
	}
	if m.sels["s"].fresh(mcpSel{}, now.Add(time.Second)) {
		t.Error("an answer a second old is still used")
	}
}
