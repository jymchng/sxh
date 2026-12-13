package application_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
)

// Claude Code 2.1.341 (mods README, area 3): when managed
// lockedEffortLevel fixes the effort, the turn.step frame has no effort
// and a hook cannot change it.
func TestModsTurnStepWithoutEffortWhenLocked(t *testing.T) {
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"lockedEffortLevel":"low"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvManagedFile, managed)
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	dir := modPlugin(t, "eff", `
export const register = on => {
  on('turn.step', async function* ($, e, next) {
    yield { kind: 'text', text: 'effort=' + (e.effort === undefined ? 'none' : e.effort) + ' ' }
    yield* next({ ...e, effort: 'high' })
  })
}`)
	sess := modSession(t, app, dir)
	tr, err := app.TurnSubmit(context.Background(), sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	if got := itemTexts(t, app, sess.ID, conversation.AssistantMessage); len(got) != 1 || got[0] != "effort=none ok" {
		t.Fatalf("assistant = %q", got)
	}
	reqs := f.Requests()
	if len(reqs) == 0 || reqs[len(reqs)-1].Effort == "high" {
		t.Fatalf("the hook changed a locked effort: %+v", reqs)
	}
}
