package application_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-122 (a-max-turns-next-request): a turn submitted with max_turns
// (print mode's --max-turns) is ended by the daemon in place of the
// request after the last allowed one, recorded as cancelled with the
// error "max_turns", and the conversation has no record of an
// interruption: the next prompt follows the calls' results (Claude Code
// 2.1.358, parity runs oddcli/max-turns-1 and max-turns-continue).
func TestTurnMaxTurnsEndsInTheDaemon(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	ctx := context.Background()
	sess, err := app.SessionCreate(ctx, "limit", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	f.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: []byte(`{"file_path":"."}`)},
		fake.TextStep{Chunks: []string{"continued"}},
	)
	tr, err := app.TurnSubmitWith(ctx, application.SubmitOptions{
		SessionID: sess.ID, Input: "go", Source: application.SourceUser,
		Meta: map[string]string{application.MetaMaxTurns: application.FormatMaxTurns(1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := modsWaitTurn(t, app, sess.ID, tr.ID)
	if got.Status != turn.Cancelled || got.Error != application.ReasonMaxTurns || got.Metadata[application.MetaMaxTurns] != "1" {
		t.Fatalf("turn = %s %q %v, want cancelled with the error max_turns", got.Status, got.Error, got.Metadata)
	}
	if n := len(f.Requests()); n != 1 {
		t.Fatalf("model requests = %d, want 1: none follows the last allowed one", n)
	}
	next, err := app.TurnSubmitWith(ctx, application.SubmitOptions{SessionID: sess.ID, Input: "and then", Source: application.SourceUser})
	if err != nil {
		t.Fatal(err)
	}
	if got := modsWaitTurn(t, app, sess.ID, next.ID); got.Status != turn.Completed {
		t.Fatalf("next turn = %s %q", got.Status, got.Error)
	}
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("model requests = %d, want 2", len(reqs))
	}
	results := 0
	for _, m := range reqs[1].Messages {
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case providers.TextBlock:
				if strings.Contains(v.Text, "interrupted") {
					t.Fatalf("the next request says the turn was interrupted: %q", v.Text)
				}
			case providers.ToolResultBlock:
				results++
			}
		}
	}
	if results != 1 {
		t.Fatalf("tool results in the next request = %d, want the one of the call that ran", results)
	}
	if application.ValidMaxTurns(1.5) != true || application.FormatMaxTurns(1.5) != "1.5" || application.FormatMaxTurns(-1) != "-1" {
		t.Fatal("max_turns is kept as it was given")
	}
}
