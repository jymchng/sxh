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

// CONF-149: --init, --init-only and --maintenance run the Setup hooks
// (hooks.run_setup, matcher: the trigger); their additionalContext
// joins the next turn, and with session_start the SessionStart hooks
// run at once and not again at the first turn.
func TestSetupHooks(t *testing.T) {
	t.Parallel()
	marks := t.TempDir()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Setup = hookList(
			config.HookSpec{Matcher: "init", Command: `echo '{"hookSpecificOutput":{"hookEventName":"Setup","additionalContext":"SETUP-INIT-CONTEXT"}}'`},
			config.HookSpec{Matcher: "maintenance", Command: "touch " + filepath.Join(marks, "maint")},
		)
		c.Hooks.SessionStart = hookList(config.HookSpec{Command: "echo x >> " + filepath.Join(marks, "start")})
	}})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	var res struct {
		Ran     int  `json:"ran"`
		Blocked bool `json:"blocked"`
	}
	if err := e.c.Do(ctx, "hooks.run_setup", map[string]any{"session_id": sid, "trigger": "init", "session_start": true}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Ran != 2 || res.Blocked {
		t.Fatalf("result %+v", res)
	}
	if err := e.c.Do(ctx, "hooks.run_setup", map[string]any{"session_id": sid, "trigger": "maintenance"}, &res); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(marks, "maint")); err != nil {
		t.Fatal("the maintenance hook did not run")
	}
	if err := e.c.Do(ctx, "hooks.run_setup", map[string]any{"session_id": sid, "trigger": "other"}, &res); err == nil {
		t.Fatal("a bad trigger was accepted")
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn %s", tr.Status)
	}
	if !strings.Contains(reqText(e.d.Fake().Requests()[0]), "SETUP-INIT-CONTEXT") {
		t.Fatalf("the Setup context is missing: %s", reqText(e.d.Fake().Requests()[0]))
	}
	data, _ := os.ReadFile(filepath.Join(marks, "start"))
	if strings.Count(string(data), "x") != 1 {
		t.Fatalf("SessionStart ran %d times", strings.Count(string(data), "x"))
	}
}
