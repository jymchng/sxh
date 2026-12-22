package server_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	const sessions, turns = 6, 4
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
	// A message sent during a turn would join that turn, so each session
	// sends its next one when the last has ended.
	var wg sync.WaitGroup
	for s := range sessions {
		sid := e.newSession(fmt.Sprintf("many%d", s))
		wg.Go(func() {
			for n := range turns {
				tr, err := e.c.TurnSubmitWith(context.Background(), sid, name(s, n), client.SubmitOptions{})
				if err != nil {
					t.Error(err)
					return
				}
				status := ""
				for end := time.Now().Add(2 * time.Minute); status != "COMPLETED"; time.Sleep(10 * time.Millisecond) {
					if got, err := e.d.App.TurnGet(context.Background(), sid, tr.ID); err == nil {
						status = got.Status.String()
					}
					if time.Now().After(end) {
						t.Errorf("session %d, command %d: the turn is %s", s, n, status)
						return
					}
				}
			}
		})
	}
	wg.Wait()
	for s := range sessions {
		for n := range turns {
			reqs := e.d.Fake().RequestsFor(name(s, n))
			if len(reqs) == 0 {
				t.Errorf("session %d, command %d: no request", s, n)
			} else if len(reqs) != 2 || !strings.Contains(requestText(reqs[1]), fmt.Sprintf("\nran-%d-%d", s, n)) {
				t.Errorf("session %d, command %d: %d requests, %q", s, n, len(reqs), requestText(reqs[len(reqs)-1]))
			}
		}
	}
}
