package server_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Claude Code 2.1.353 (strings-2.1.351-2.1.353.md S353-09 and S353-03,
// live in -p): CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO drops the
// "# Environment" block and the model line, CLAUDE_CODE_DISABLE_CURRENT_DATE
// the date; a session with no tools at all (`--tools ""`) gets a last
// environment line saying so.
func TestEnvironmentInfoSwitches(t *testing.T) {
	notices := func(t *testing.T, env map[string]string, configure map[string]any) string {
		t.Helper()
		for k, v := range env {
			t.Setenv(k, v)
		}
		e := startE1(t, nil)
		ctx := context.Background()
		if configure != nil {
			configure["session_id"] = e.sid
			if err := e.c.Do(ctx, "session.configure", configure, nil); err != nil {
				t.Fatal(err)
			}
		}
		e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
		var tr struct {
			ID string `json:"id"`
		}
		if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": "say hi"}, &tr); err != nil {
			t.Fatal(err)
		}
		e.waitTurn(tr.ID, "COMPLETED")
		reqs := e.d.Fake().Requests()
		var out string
		for _, m := range reqs[len(reqs)-1].Messages {
			if m.Role == providers.RoleSystem {
				out += m.Text() + "\n"
			}
		}
		return out
	}
	const (
		envHead   = "# Environment"
		modelHead = "You are powered by the model"
		dateHead  = "Today's date is "
	)
	t.Run("default", func(t *testing.T) {
		n := notices(t, nil, nil)
		for _, want := range []string{envHead, modelHead, dateHead} {
			if !strings.Contains(n, want) {
				t.Fatalf("no %q:\n%s", want, n)
			}
		}
		if strings.Contains(n, application.EnvNoTools) {
			t.Fatalf("the no-tools line in a session with tools:\n%s", n)
		}
	})
	t.Run("no environment info", func(t *testing.T) {
		n := notices(t, map[string]string{"CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO": "1"}, nil)
		if strings.Contains(n, envHead) || strings.Contains(n, modelHead) || strings.Contains(n, "Primary working directory") {
			t.Fatalf("environment or model line sent:\n%s", n)
		}
		if !strings.Contains(n, dateHead) {
			t.Fatalf("the date went too:\n%s", n)
		}
	})
	t.Run("no date", func(t *testing.T) {
		n := notices(t, map[string]string{"CLAUDE_CODE_DISABLE_CURRENT_DATE": "1"}, nil)
		if strings.Contains(n, dateHead) {
			t.Fatalf("date sent:\n%s", n)
		}
		if !strings.Contains(n, envHead) || !strings.Contains(n, modelHead) {
			t.Fatalf("the environment went too:\n%s", n)
		}
	})
	t.Run("zero is off", func(t *testing.T) {
		n := notices(t, map[string]string{"CLAUDE_CODE_DISABLE_CURRENT_DATE": "0"}, nil)
		if !strings.Contains(n, dateHead) {
			t.Fatalf("0 turned the date off:\n%s", n)
		}
	})
	t.Run("no tools", func(t *testing.T) {
		n := notices(t, nil, map[string]any{application.ConfigTools: application.ToolsNone})
		if !strings.Contains(n, "\n - "+application.EnvNoTools+"\n") {
			t.Fatalf("no no-tools line:\n%s", n)
		}
	})
}
