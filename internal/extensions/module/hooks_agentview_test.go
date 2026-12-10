package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/hooks"
)

// hooks.notify runs the session's Notification hooks for a notification
// the agents view raised (HUB-17): Claude Code 2.1.337's payload is
// {message, notification_type} with the view's own session_id; only
// agent_needs_input and agent_completed may be raised by a client.
func TestHooksNotifyFromTheAgentsView(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "notify.jsonl")
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Notification = hookList(config.HookSpec{Matcher: "agent_completed|agent_needs_input", Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	read := func() []map[string]any {
		b, _ := os.ReadFile(logf)
		var out []map[string]any
		for _, l := range strings.Split(string(b), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil && m != nil {
				out = append(out, m)
			}
		}
		return out
	}
	var res struct {
		Hooks int `json:"hooks"`
	}
	if err := e.c.Do(ctx, "hooks.notify", map[string]any{"session_id": sid, "notification_type": "agent_completed", "message": "fix the tests finished"}, &res); err != nil || res.Hooks != 1 {
		t.Fatalf("hooks.notify: %+v %v", res, err)
	}
	waitFor(t, "agent_completed hook", func() bool { return len(read()) == 1 })
	if n := read()[0]; n["message"] != "fix the tests finished" || n["notification_type"] != "agent_completed" || n["session_id"] != sid || n["hook_event_name"] != "Notification" {
		t.Fatalf("payload = %v", n)
	}
	if err := e.c.Do(ctx, "hooks.notify", map[string]any{"session_id": sid, "notification_type": "agent_needs_input", "message": "fix the tests needs your input: approve Bash: ls"}, &res); err != nil || res.Hooks != 1 {
		t.Fatalf("hooks.notify: %+v %v", res, err)
	}
	waitFor(t, "agent_needs_input hook", func() bool { return len(read()) == 2 })
	if n := read()[1]; n["message"] != "fix the tests needs your input: approve Bash: ls" || n["notification_type"] != "agent_needs_input" {
		t.Fatalf("payload = %v", n)
	}
	// Other types are the daemon's own; an empty message is refused.
	if err := e.c.Do(ctx, "hooks.notify", map[string]any{"session_id": sid, "notification_type": "permission_prompt", "message": "x"}, nil); err == nil {
		t.Fatal("permission_prompt accepted from a client")
	}
	if err := e.c.Do(ctx, "hooks.notify", map[string]any{"session_id": sid, "notification_type": "agent_completed", "message": " "}, nil); err == nil {
		t.Fatal("empty message accepted")
	}
}

// A mod's $.ui.notify runs the session's Notification hooks, as Claude
// Code 2.1.339 does: notification_type "plugin_notification", the
// message, and the mod's title (hooks.RunNotification, area 2's seam).
func TestModNotifyRunsNotificationHooks(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "notify.jsonl")
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Notification = hookList(config.HookSpec{Matcher: "plugin_notification", Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
	}})
	sid := e.session(e.c, "admin")
	hooks.RunNotification(context.Background(), sid, "build finished", "ci-watch")
	var got map[string]any
	waitFor(t, "plugin_notification hook", func() bool {
		b, _ := os.ReadFile(logf)
		return json.Unmarshal([]byte(strings.TrimSpace(string(b))), &got) == nil
	})
	if got["message"] != "build finished" || got["title"] != "ci-watch" || got["notification_type"] != "plugin_notification" ||
		got["session_id"] != sid || got["hook_event_name"] != "Notification" {
		t.Fatalf("payload = %v", got)
	}
	// Another daemon's session, or an empty message, runs nothing.
	hooks.RunNotification(context.Background(), "ses_unknown", "x", "y")
	hooks.RunNotification(context.Background(), sid, " ", "y")
}
