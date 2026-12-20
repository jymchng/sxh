package extmodule_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestSessionStartHooksRunWhenAsked: hooks.session_start runs the
// SessionStart hooks at once, before any prompt (Claude Code 2.1.351
// runs them when the session opens and on /clear,
// docs/cc-parity/captures/cc-2.1.351/hooks-session-start; D347-29). A
// second call and the first turn do not run them again, and the first
// model request carries what they said.
func TestSessionStartHooksRunWhenAsked(t *testing.T) {
	t.Parallel()
	marks := t.TempDir()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.SessionStart = hookList(config.HookSpec{Command: "cat >> " + filepath.Join(marks, "start") + "; echo; echo EAGER-START-TEXT"})
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	var res struct {
		Ran int `json:"ran"`
	}
	if err := e.c.Do(ctx, "hooks.session_start", map[string]any{"session_id": sid}, &res); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(marks, "start"))
	if res.Ran != 1 || strings.Count(string(data), `"hook_event_name":"SessionStart"`) != 1 || !strings.Contains(string(data), `"source":"startup"`) {
		t.Fatalf("after hooks.session_start: ran %d, hook input %s", res.Ran, data)
	}
	if err := e.c.Do(ctx, "hooks.session_start", map[string]any{"session_id": sid}, &res); err != nil || res.Ran != 0 {
		t.Fatalf("second call: ran %d, %v", res.Ran, err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn %s", tr.Status)
	}
	if got := reqText(e.d.Fake().Requests()[0]); !strings.Contains(got, "SessionStart:startup hook success: EAGER-START-TEXT") {
		t.Fatalf("the hooks' text is missing in the first request: %s", got)
	}
	data, _ = os.ReadFile(filepath.Join(marks, "start"))
	if n := strings.Count(string(data), `"hook_event_name":"SessionStart"`); n != 1 {
		t.Fatalf("SessionStart ran %d times", n)
	}
}
