package extmodule_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS (best guess): while an event's
// hooks run, hook.progress comes again every interval with heartbeat and
// a growing elapsed_ms, until "done".
func TestHookHeartbeat(t *testing.T) {
	t.Setenv("CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS", "150")
	e := newEnv(t, envOpts{
		files: map[string]string{"a.txt": "x"},
		configure: func(c *config.Config) {
			c.Hooks.PreToolUse = hookList(config.HookSpec{Matcher: "Read", Command: "sleep 1", StatusMessage: "Checking policy"})
		},
	})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	stream, err := e.c.Subscribe(ctx, sid, 0, 256)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Unsubscribe()
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"a.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var beats []int64
	deadline := time.After(20 * time.Second)
	for {
		select {
		case env, ok := <-stream.C:
			if !ok {
				t.Fatalf("stream closed; beats %v", beats)
			}
			if env.Type != "hook.progress" {
				continue
			}
			var p struct {
				State     string `json:"state"`
				Status    string `json:"status"`
				Heartbeat bool   `json:"heartbeat"`
				Elapsed   int64  `json:"elapsed_ms"`
			}
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p.Heartbeat {
				if p.State != "running" || p.Status != "Checking policy" {
					t.Fatalf("heartbeat %+v", p)
				}
				beats = append(beats, p.Elapsed)
			}
			if p.State == "done" {
				if len(beats) < 2 {
					t.Fatalf("heartbeats %v, want at least 2 in a 1 s hook", beats)
				}
				for i := 1; i < len(beats); i++ {
					if beats[i] <= beats[i-1] {
						t.Fatalf("elapsed_ms does not grow: %v", beats)
					}
				}
				return
			}
		case <-deadline:
			t.Fatalf("no done; beats %v", beats)
		}
	}
}
