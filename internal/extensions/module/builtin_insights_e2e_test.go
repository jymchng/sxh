package extmodule_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestInsightsNothingToReport runs /insights over a store whose only
// session is too short to analyze: the reply is Claude Code's
// nothing-to-report text, and the report lands under the daemon's own
// usage-data directory.
func TestInsightsNothingToReport(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.session(e.c, "controller") // without a prompt: Claude Code has no transcript of it, and it does not count
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "hello")
	e.d.Fake().SetOnExhausted("echo")
	var got struct {
		Name   string `json:"name"`
		Prompt string `json:"prompt"`
	}
	if err := e.c.Do(context.Background(), "commands.builtin_prompt",
		map[string]any{"session_id": sid, "name": "insights"}, &got); err != nil {
		t.Fatal(err)
	}
	reqs := e.d.Fake().Requests()
	if sys := reqs[len(reqs)-1].SystemBlocks; len(sys) != 1 || sys[0].Text != ccprompt.IdentityInteractive {
		t.Fatalf("system of an analysis request: %+v", sys)
	}
	want := "The user just ran /insights, but no session qualified for analysis, so there is no report to share.\n\n" +
		"Respond with exactly the following, and nothing else. Do not add, omit, or reword any line:\n\n" +
		"There's nothing to report yet (1 session found).\n" +
		"/insights needs a session with at least two of your messages, lasting about a minute or more."
	if got.Prompt != want {
		t.Fatalf("prompt:\n%s", got.Prompt)
	}
	dir := filepath.Join(e.d.Dir, "usage-data")
	if _, err := os.Stat(filepath.Join(dir, "report.html")); err != nil {
		t.Fatalf("report: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "session-meta", sid+".json")); err != nil {
		t.Fatalf("session meta: %v", err)
	}
}
