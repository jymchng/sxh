package application

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Which words a refusal has (SettingsView.Child) is all that differs
// between a subagent its caller waits for, a background subagent and one
// whose parent is not found: what is allowed, asked, refused and offered
// is the same for the three, in every mode, with and without
// permissions.denyInsteadOfPrompting.
func TestChildChangesNoDecision(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"", "acceptEdits", "plan", "dontAsk", "bypassPermissions"} {
		for _, deny := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%v", mode, deny), func(t *testing.T) {
				s := newPermissionSettingsServices(t)
				work := t.TempDir()
				cfg := map[string]string{ConfigEntrypoint: EntrypointHeadless,
					ConfigCLIPermissionRules: `{"allow": ["Bash(make *)", "WebSearch"], "deny": ["Bash(curl *)"], "ask": ["Bash(git *)"]}`}
				if mode != "" {
					cfg["permission_mode"] = mode
				}
				if deny {
					cfg[ConfigSettings] = `{"permissions": {"denyInsteadOfPrompting": true}}`
				}
				create := func(l session.Lineage, meta map[string]string) string {
					t.Helper()
					c, err := s.SessionCreateWith(ctx, CreateOptions{Name: "s", WorkspacePath: work, AllowUntrusted: true, Metadata: meta, Lineage: l, Config: cfg})
					if err != nil {
						t.Fatal(err)
					}
					return c.ID
				}
				below := func(parent string) session.Lineage {
					return session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent, ParentTurnID: "trn_p", ParentCallID: "call_1"}
				}
				root := create(session.Lineage{}, nil)
				lost := create(below(root), map[string]string{MetaForeground: "1"})
				if _, err := s.db.SQL().ExecContext(ctx, `UPDATE sessions SET parent_session_id = 'ses_gone' WHERE id = ?`, lost); err != nil {
					t.Fatal(err)
				}
				kinds := []struct{ name, id string }{
					{"foreground", create(below(root), map[string]string{MetaForeground: "1"})},
					{"background", create(below(root), nil)},
					{"no parent", lost},
				}

				var want string
				for i, k := range kinds {
					got := decisions(t, s, k.id, work, deny)
					if i == 0 {
						want = got
						continue
					}
					if got != want {
						t.Errorf("%s:\n%s\nforeground:\n%s", k.name, got, want)
					}
				}
				for _, word := range []string{"allow", "deny"} {
					if !strings.Contains(want, word) {
						t.Errorf("no call to %s among\n%s", word, want)
					}
				}
			})
		}
	}
}

// decisions lists, for a set of calls, what the policy starts from,
// whether the call runs, or, where it asks somebody, what the prompt
// offers; then the tools the session is offered.
func decisions(t *testing.T, s *Services, id, work string, deny bool) string {
	t.Helper()
	ctx := context.Background()
	in, out := filepath.Join(work, "a.txt"), filepath.Join(filepath.Dir(work), "elsewhere.txt")
	guarded := filepath.Join(work, ".git", "config")
	file := func(tool, p string, write, outside bool) tools.CheckRequest {
		eff := tools.EffectRead
		if write {
			eff = tools.EffectWrite
		}
		return tools.CheckRequest{Tool: tool, Resource: p, Effects: []tools.Effect{eff},
			Path: &tools.PathInfo{Given: p, Abs: p, Real: p, Write: write, Outside: outside}}
	}
	sh := func(cmd string) tools.CheckRequest {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		return tools.CheckRequest{Tool: "Bash", Resource: cmd, Summary: cmd, Input: in, Effects: []tools.Effect{tools.EffectShell}}
	}
	var b strings.Builder
	for i, req := range []tools.CheckRequest{
		file("Read", in, false, false), file("Read", out, false, true),
		file("Write", in, true, false), file("Write", out, true, true), file("Edit", guarded, true, false),
		sh("ls"), sh("make all"), sh("curl x"), sh("git push"), sh("rm -rf build"), sh("touch " + out), sh("cat " + out),
		{Tool: "WebFetch", Resource: "https://example.com/", Effects: []tools.Effect{tools.EffectNetwork}},
		{Tool: "WebSearch", Resource: "words", Effects: []tools.Effect{tools.EffectNetwork}},
		{Tool: "mcp__p__ping", Resource: "{}", Effects: []tools.Effect{tools.EffectNetwork}},
	} {
		req.SessionID, req.CallID, req.WorkingDirs = id, fmt.Sprintf("call_%d", i), []string{work}
		eff, err := s.perms.Peek(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %s: %s", req.Tool, req.Resource, eff)
		if eff == "ask" && !deny {
			fmt.Fprintf(&b, ", offers %s\n", offered(t, s, req))
			continue
		}
		ok, _, err := s.perms.Check(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, ", runs %v\n", ok)
	}
	var names []string
	for _, d := range s.filterPermissionTools(ctx, agent.TurnInfo{SessionID: id, WorkspacePath: work}, []tools.Definition{{Name: "Read"},
		{Name: builtin.ToolAskUserQuestion}, {Name: builtin.ToolEnterPlanMode}, {Name: builtin.ToolExitPlanMode}, {Name: builtin.ToolEnterWorktree}}) {
		names = append(names, d.Name)
	}
	return b.String() + "tools " + strings.Join(names, " ")
}

// offered asks and returns what the prompt offers, then takes the
// question back.
func offered(t *testing.T, s *Services, req tools.CheckRequest) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = s.perms.Check(ctx, req)
	}()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		var raw string
		err := s.db.SQL().QueryRowContext(context.Background(), `SELECT payload FROM events WHERE session_id = ? AND type = 'permission.requested' AND json_extract(payload, '$.call_id') = ?`,
			req.SessionID, req.CallID).Scan(&raw)
		if err != nil {
			continue
		}
		var p map[string]any
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"approval_id", "id", "session_id", "requested_at", "created_at", "expires_at"} {
			delete(p, k)
		}
		out, _ := json.Marshal(p)
		return string(out)
	}
	t.Fatalf("no prompt for %s %s", req.Tool, req.Resource)
	return ""
}
