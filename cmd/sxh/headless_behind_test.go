package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// raceLink submits the prompt "second" once background work has ended
// and its notification's turn runs.
type raceLink struct {
	daemonlink.Link
	before func()
	after  func()
}

func (l *raceLink) Submit(ctx context.Context, sid, text string, o daemonlink.SubmitOptions) (state.Turn, error) {
	if text != "second" {
		return l.Link.Submit(ctx, sid, text, o)
	}
	l.before()
	tr, err := l.Link.Submit(ctx, sid, text, o)
	l.after()
	return tr, err
}

// A message that comes just as background work ends: the daemon has
// started the notification's turn when the run submits the message. The
// run follows that turn, then the message's; it ended with "submit:
// conflict" and lost the message (found with the parity run
// oddend/mcp-earlier-sdk).
func TestSDKMessageBehindANotificationsTurn(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	user := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(user, []byte(`{"permissions":{"allow":["Bash"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvUserFile, user)
	var fk *fake.Fake
	h, done, f, _, closeIn := foldSDKLink(t, func(_ *sdkHost, l daemonlink.Link) daemonlink.Link {
		return &raceLink{Link: l, before: func() {
			if err := os.WriteFile(gate, nil, 0o644); err != nil {
				t.Error(err)
			}
			for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				for _, r := range fk.Requests() {
					if b, _ := json.Marshal(r); strings.Contains(string(b), "SYSTEM NOTIFICATION") {
						return
					}
				}
			}
			t.Error("the notification's turn did not start")
		}, after: func() { fk.Release("notice") }}
	})
	fk = f
	args, _ := json.Marshal(map[string]any{"command": "until [ -e " + gate + " ]; do sleep 0.05; done", "run_in_background": true})
	fk.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "first", Match: "^first$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "call_1", Name: "Bash", Args: args}}},
			{Text: []string{"first done"}},
		}},
		{Name: "second", Match: "^second$", Steps: []fake.ScriptStep{{Text: []string{"second done"}}}},
		{Name: "notice", Match: "task-notification", Steps: []fake.ScriptStep{{Hold: "notice", Text: []string{"noticed"}}}},
	}})
	h.send(foldUser("first", foldU1, nil))
	h.wait(lifecycleOf(foldU1, "completed"))
	h.send(foldUser("second", foldU2, nil))
	h.wait(lifecycleOf(foldU2, "completed"))
	closeIn()
	if code := <-done; code != exitOK {
		t.Fatalf("exit %d", code)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var results, begun []string
	for _, m := range h.lines {
		if m["type"] == "result" {
			s, _ := m["result"].(string)
			results = append(results, s)
		}
		if lifecycleOf(foldU2, "started")(m) {
			begun = append(begun, "started")
		}
	}
	if got := strings.Join(results, ", "); got != "first done, noticed, second done" {
		t.Errorf("results %q", got)
	}
	if len(begun) != 1 {
		t.Errorf("%d started lines for the second message", len(begun))
	}
}
