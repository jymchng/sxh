package agents_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// OWN-050: a background session `sxh --bg` created with an option the
// session program refuses carries metadata start_error and start_prompt.
// session.overview reports it as failed, with Claude Code's detail as the
// activity and the error, the prompt as its intent, until it runs
// something: then it is an ordinary session again.
func TestOverviewStartError(t *testing.T) {
	h := start(t)
	h.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
	sid := h.session("bg", "controller")
	detail := "exit 1 before init — error: unknown option '--hard-fail'"
	if err := h.c.Do(h.ctx, "session.update", map[string]any{"session_id": sid,
		"metadata": map[string]string{"background": "1", "start_error": detail, "start_prompt": "fix the bug"}}, nil); err != nil {
		t.Fatal(err)
	}
	entry := func() client.OverviewEntry {
		ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ov.Sessions {
			if e.SessionID == sid {
				return e
			}
		}
		t.Fatalf("no overview entry for %s", sid)
		return client.OverviewEntry{}
	}
	e := entry()
	if e.Status != "failed" || e.Activity != detail || e.Error != detail || e.StartError != detail || e.StartPrompt != "fix the bug" || e.Intent != "fix the bug" {
		t.Fatalf("start-failed entry: %+v", e)
	}
	// A resume runs the prompt: the session is no longer failed.
	h.waitTurn(sid, h.submit(sid, "fix the bug"), "COMPLETED")
	e = entry()
	if e.Status == "failed" || e.StartError != "" || e.StartPrompt != "" {
		t.Fatalf("after a turn: %+v", e)
	}
}
