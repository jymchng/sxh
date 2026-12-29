package history_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// OWN-051, COMPACT-29 (Claude Code 2.1.358, live): a window configured
// in the user settings is not raised for load, with
// autoCompactRaisedForLoad true in the launch settings and in a print
// session too (up to 2.1.354 that was the one case that raised; the
// raise of a window nobody configured: TestRaiseForLoad).
func TestL3ConfiguredWindowNotRaisedForLoad(t *testing.T) {
	user := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(user, []byte(`{"autoCompactWindow": 400000}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvUserFile, user)
	for _, entrypoint := range []string{"cli", "sdk-cli"} {
		t.Run(entrypoint, func(t *testing.T) {
			e := setup(t, daemontest.Options{Configure: func(cfg *config.Config) {
				cfg.History.DefaultContextWindow = 1000000
			}})
			// Session settings take the approver role.
			if _, err := e.c.SessionAttach(ctx(t), e.sid, "admin"); err != nil {
				t.Fatal(err)
			}
			if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid,
				"entrypoint": entrypoint, "settings": `{"autoCompactRaisedForLoad": true}`}, nil); err != nil {
				t.Fatal(err)
			}
			// A prompt of 250000 tokens, nearly all of it load: over half
			// the 367000-token threshold of the 400000-token window.
			e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"answer"}, Usage: providers.Usage{InputTokens: 250000, OutputTokens: 10}})
			e.run(t, "question")
			var rep struct {
				AutoCompactWindow int64 `json:"auto_compact_window"`
				LoadRaise         *struct {
					ToWindow int64 `json:"to_window"`
				} `json:"load_raise"`
			}
			if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil {
				t.Fatal(err)
			}
			if rep.LoadRaise != nil || rep.AutoCompactWindow != 400000 {
				t.Fatalf("a configured window was raised: %+v (raise %+v)", rep, rep.LoadRaise)
			}
		})
	}
}
