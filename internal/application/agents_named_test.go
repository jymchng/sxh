package application

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// A tool that a notice named is named once the request with that notice
// went out, also while its response is awaited; what came after the
// request is not (Claude Code 2.1.354, live: an agent that ends while
// its caller answers its message; TestTold/idle-agents).
func TestToolsNamedByTheRequestInFlight(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "p", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	add := func(tool string, at time.Time) {
		t.Helper()
		raw, _ := json.Marshal(inboundContent{Text: "x", Tools: []string{tool}})
		item, err := conversation.New(sess.ID, "", conversation.InboundMessage, raw)
		if err != nil {
			t.Fatal(err)
		}
		item.CreatedAt = at
		if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error { return s.repos.Items.AppendTx(ctx, tx, item) }); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	add("ToolSearch", now.Add(-time.Minute))
	m := &AgentsModule{s: s}
	if got := m.namedTools(ctx, sess.ID); len(got) != 0 {
		t.Fatalf("before the request: %v", got)
	}
	s.setPhase(agent.TurnInfo{SessionID: sess.ID, TurnID: "t"}, func(p *livePhase) { p.sampling, p.asked = true, now })
	if got := m.namedTools(ctx, sess.ID); !got["ToolSearch"] {
		t.Fatalf("with the request out: %v", got)
	}
	add("Read", now.Add(time.Minute))
	if got := m.namedTools(ctx, sess.ID); !got["ToolSearch"] || got["Read"] {
		t.Fatalf("after the request: %v", got)
	}
}
