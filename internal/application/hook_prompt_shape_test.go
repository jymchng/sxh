package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Claude Code 2.1.353 (parity probe r3hook, 2026-12-21): a prompt hook's
// request is a side query: its identity line in a block of its own
// before the evaluator's prompt, request metadata, no claude-code beta
// (providers.Request.Helper).
func TestHookPromptRequestIsASideQuery(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	p, err := s.Providers().Get("fake")
	if err != nil {
		t.Fatal(err)
	}
	f := p.(*fake.Fake)
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "hook", WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	f.SetSteps(fake.TextStep{Chunks: []string{`{"ok":true}`}})
	before := len(f.Requests())
	if _, err := s.HookPrompt(ctx, sess.ID, "PreToolUse", "", "Is it safe?"); err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	if len(reqs) != before+1 {
		t.Fatalf("%d requests", len(reqs)-before)
	}
	r := reqs[len(reqs)-1]
	if !r.Helper || r.Metadata == nil {
		t.Errorf("helper %v, metadata %v", r.Helper, r.Metadata)
	}
	if len(r.SystemBlocks) != 3 || r.SystemBlocks[0].Kind != providers.SystemIdentity || r.SystemBlocks[2].Text != hookPromptSystem {
		t.Fatalf("system blocks %+v", r.SystemBlocks)
	}
	if id := r.SystemBlocks[0].Text; id != ccprompt.IdentityInteractive && id != ccprompt.IdentityAgent {
		t.Errorf("identity %q", id)
	}
}
