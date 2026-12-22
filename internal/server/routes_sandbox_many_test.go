package server_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// Sandboxed commands of several sessions in one folder start and end at the
// same time: each runs, though the mount points of the protected paths the
// project lacks come and go (D354-86).
func TestSandboxManySessionsAtOnce(t *testing.T) {
	needSandbox(t)
	const sessions, turns = 6, 5
	e := startE1(t, func(c *config.Config) { c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true })
	if err := os.MkdirAll(filepath.Join(e.ws, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var rules []fake.Rule
	name := func(s, n int) string { return fmt.Sprintf("many-%d-%d-", s, n) }
	for s := range sessions {
		for n := range turns {
			cmd := fmt.Sprintf("sleep 0.0%d; echo ran-%d-%d", (s+n)%7, s, n)
			rules = append(rules, fake.Rule{Name: name(s, n), Match: "^" + name(s, n), Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{toolCall("call_"+name(s, n), "Bash", map[string]any{"command": cmd})}},
				{Text: []string{"ok"}},
			}})
		}
	}
	e.d.Fake().SetScript(&fake.Script{Rules: rules})
	ids := map[string]string{} // turn -> session
	for s := range sessions {
		sid := e.newSession(fmt.Sprintf("many%d", s))
		for n := range turns {
			tr, err := e.c.TurnSubmitWith(context.Background(), sid, name(s, n), client.SubmitOptions{Queue: true})
			if err != nil {
				t.Fatal(err)
			}
			ids[tr.ID] = sid
		}
	}
	for id, sid := range ids {
		waitUntil(t, 2*time.Minute, "turn "+id, func() bool {
			tr, err := e.d.App.TurnGet(context.Background(), sid, id)
			return err == nil && tr.Status.String() == "COMPLETED"
		})
	}
	for s := range sessions {
		for n := range turns {
			reqs := e.d.Fake().RequestsFor(name(s, n))
			if len(reqs) != 2 || !strings.Contains(requestText(reqs[1]), fmt.Sprintf("\nran-%d-%d", s, n)) {
				t.Errorf("session %d, command %d: %d requests, %q", s, n, len(reqs), requestText(reqs[len(reqs)-1]))
			}
		}
	}
}
