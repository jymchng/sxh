package agents_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// T6 (Claude Code 2.1.341, capture trust/enterwt-ask): EnterWorktree
// enters a worktree of a repository nested in the launch directory; when
// that repository is not trusted the user is asked first (the
// WorktreeTrust approval, even with EnterWorktree allowed). No refuses
// the call and records nothing; Yes records the repository as trusted.
func TestEnterNestedWorktreeAsksForTrust(t *testing.T) {
	for _, approve := range []bool{false, true} {
		h := start(t, allowTools)
		gitRepo(t, h.ws)
		root := realPath(t, h.ws)
		inner := filepath.Join(root, "inner")
		mkdirAll(t, inner)
		gitRepo(t, inner)
		wt := filepath.Join(root, "inner-wt")
		cmd := exec.Command("git", "worktree", "add", "-q", "-b", "inner-wt", wt)
		cmd.Dir = inner
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("e1", "EnterWorktree", map[string]any{"path": wt})),
			text("done"),
		}}}})
		sid := h.session("p", "approver")
		tid := h.submit(sid, "go")
		// First about the place outside .sxh-worktrees/ (2.1.354), then
		// about the repository.
		pending := func(tool string) (aps []*permission.Request) {
			h.eventually("an approval of "+tool, func() bool {
				aps, _ = h.d.App.ApprovalsList(h.ctx, sid, "PENDING")
				return len(aps) == 1 && aps[0].Tool == tool
			})
			return aps
		}
		if _, err := h.c.Approve(h.ctx, pending("EnterWorktree")[0].ID, ""); err != nil {
			t.Fatal(err)
		}
		aps := pending("WorktreeTrust")
		if aps[0].Resource != inner {
			t.Fatalf("approval: %+v", aps)
		}
		var st struct {
			Trusted bool `json:"trusted"`
		}
		if approve {
			if _, err := h.c.Approve(h.ctx, aps[0].ID, ""); err != nil {
				t.Fatal(err)
			}
			h.waitTurn(sid, tid, "COMPLETED")
			if res := allToolResults(h.d.Fake()); !strings.Contains(res, "Entered worktree at \u201c"+wt+"\u201d on branch \u201cinner-wt\u201d.") {
				t.Fatalf("tool results:\n%s", res)
			}
		} else {
			if _, err := h.c.Deny(h.ctx, aps[0].ID, ""); err != nil {
				t.Fatal(err)
			}
			h.waitTurn(sid, tid, "COMPLETED", "CANCELLED", "FAILED")
			if sess, _ := h.d.App.SessionGet(h.ctx, sid); sess.WorkspacePath != root {
				t.Fatalf("moved to %q", sess.WorkspacePath)
			}
		}
		if err := h.c.Do(h.ctx, "workspace.trust.get", map[string]any{"path": inner}, &st); err != nil || st.Trusted != approve {
			t.Fatalf("approve %v: trusted %v %v", approve, st.Trusted, err)
		}
	}
}

// Claude Code 2.1.358 (live, 2026-12-30; OWN-132): in bypassPermissions
// nobody is asked, and the repository stays untrusted.
func TestEnterNestedWorktreeInBypass(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Permissions.AllowBypass = true })
	gitRepo(t, h.ws)
	inner := filepath.Join(realPath(t, h.ws), "inner")
	mkdirAll(t, inner)
	gitRepo(t, inner)
	wt := filepath.Join(inner, ".sxh-worktrees", "n")
	gitAt(t, inner, "worktree", "add", "-q", "-b", "n", wt)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{
		calls(toolCall("e1", "EnterWorktree", map[string]any{"path": wt})), text("done"),
	}}}})
	sid := h.session("p", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "bypassPermissions"}, nil); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	if sess, _ := h.d.App.SessionGet(h.ctx, sid); sess.WorkspacePath != wt {
		t.Errorf("the session is in %s:\n%s", sess.WorkspacePath, allToolResults(h.d.Fake()))
	}
	var st struct {
		Trusted bool `json:"trusted"`
	}
	if err := h.c.Do(h.ctx, "workspace.trust.get", map[string]any{"path": inner}, &st); err != nil || st.Trusted {
		t.Errorf("trusted %v %v", st.Trusted, err)
	}
}

func mkdirAll(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}
