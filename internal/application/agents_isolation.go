package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Worktree isolation of subagents (TOOL-53): a task call with isolation:
// "worktree" runs its child session in a new git worktree of the parent's
// repository, under <repo>/.sxh-worktrees/agent-<id> on branch
// worktree-agent-<id> (Claude Code: .claude/worktrees/agent-<id>). When
// the child's run ends, the worktree is removed if the child left it
// unchanged (no uncommitted file, no commit after its base); otherwise it
// stays and the result names it, as Claude Code's Agent result does
// ("worktreePath: …", "worktreeBranch: …"). A removed worktree is made
// again (same path and branch name, from the repository's HEAD) when the
// child is sent more work.

// Session metadata of an isolated subagent (besides MetaWorktreePath,
// MetaWorktreeBranch, MetaWorktreeRepo and MetaWorktreeName).
const (
	// MetaWorktreeIsolation is "agent" for a subagent isolated in its own
	// worktree.
	MetaWorktreeIsolation = "worktree_isolation"
	// MetaWorktreeBase is the commit the worktree started from.
	MetaWorktreeBase = "worktree_base"
)

// isolationWorktree makes the worktree of an isolated subagent of a
// session whose workspace is dir, and returns the metadata to record.
// prepare fills the settings-driven fields of the spec (nil = none).
func isolationWorktree(ctx context.Context, dir string, prepare func(workspace.WorktreeSpec) workspace.WorktreeSpec) (path string, meta map[string]string, err error) {
	top, err := workspace.TopLevel(ctx, dir)
	if err != nil {
		return "", nil, fmt.Errorf(`Cannot create a worktree for the agent: %s is not in a git repository. Leave isolation out to run the agent in the current directory.`, dir)
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	name := "agent-" + hex.EncodeToString(b[:])
	spec := workspace.WorktreeSpec{
		Repo: top, Name: name, Branch: builtin.WorktreeBranchPrefix + name,
		Path: filepath.Join(top, builtin.WorktreeDir, name),
	}
	if prepare != nil {
		spec = prepare(spec)
	}
	wt, err := workspace.CreateSessionWorktree(ctx, spec)
	if err != nil {
		return "", nil, fmt.Errorf("Cannot create a worktree for the agent: %s", strings.TrimPrefix(err.Error(), "workspace: "))
	}
	excludeWorktreeDir(ctx, top)
	return wt.Path, map[string]string{
		MetaWorktreeIsolation: "agent", MetaWorktreePath: wt.Path, MetaWorktreeBranch: wt.Branch,
		MetaWorktreeRepo: top, MetaWorktreeName: name, MetaWorktreeBase: workspace.HeadCommit(ctx, wt.Path),
	}, nil
}

// isolated reports whether sess is a subagent isolated in a worktree.
func isolated(sess *session.Session) bool {
	return sess != nil && sess.Metadata[MetaWorktreeIsolation] == "agent" && sess.Metadata[MetaWorktreePath] != ""
}

// settleMu serializes settleIsolation.
var settleMu sync.Mutex

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// settleIsolation removes the worktree of an isolated subagent whose run
// ended if it holds no work. Best effort: a worktree whose state cannot
// be read is kept.
func (m *AgentsModule) settleIsolation(ctx context.Context, childID string) {
	settleMu.Lock() // two paths may end the same run at once
	defer settleMu.Unlock()
	sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), childID)
	if err != nil || !isolated(sess) {
		return
	}
	path := sess.Metadata[MetaWorktreePath]
	if !dirExists(path) || sess.WorkspacePath != path || worktreeSessionOf(sess) != nil {
		return // gone, or the child moved elsewhere (EnterWorktree): leave it alone
	}
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	files, commits, err := workspace.WorktreeChanges(gctx, path, sess.Metadata[MetaWorktreeBase])
	if err != nil || files > 0 || commits > 0 {
		return
	}
	branch := sess.Metadata[MetaWorktreeBranch]
	if strings.HasPrefix(branch, "-") {
		branch = ""
	}
	if _, err := workspace.RemoveWorktree(m.s.worktreeCtx(gctx, sess.ParentSessionID, sess.Metadata[MetaWorktreeRepo]), sess.Metadata[MetaWorktreeRepo], path, branch); err != nil {
		m.s.log.Warn("agents: remove an unchanged agent worktree", "child", childID, "path", path, "err", err)
	}
}

// AgentWorktree is the result of agent.worktree: the worktree of an
// isolated subagent and the work it holds.
type AgentWorktree struct {
	SessionID string `json:"session_id"`
	// Isolated is false for a child that shares its parent's checkout
	// (every other field is then empty).
	Isolated bool   `json:"isolated"`
	Path     string `json:"worktree_path,omitempty"`
	Branch   string `json:"worktree_branch,omitempty"`
	// Exists is false once an unchanged worktree was removed.
	Exists bool `json:"exists"`
	// Files counts uncommitted files, Commits the commits after the
	// worktree's base.
	Files   int `json:"files"`
	Commits int `json:"commits"`
}

// Worktree reports the worktree of an isolated subagent (agent.worktree):
// clients ask before stopping an agent whose worktree holds work
// (AGENT-07).
func (m *AgentsModule) Worktree(ctx context.Context, childID string) (*AgentWorktree, error) {
	sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), childID)
	if err != nil {
		return nil, err
	}
	out := &AgentWorktree{SessionID: childID}
	if !isolated(sess) {
		return out, nil
	}
	out.Isolated, out.Path, out.Branch = true, sess.Metadata[MetaWorktreePath], sess.Metadata[MetaWorktreeBranch]
	if !dirExists(out.Path) {
		return out, nil
	}
	out.Exists = true
	gctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if files, commits, err := workspace.WorktreeChanges(gctx, out.Path, sess.Metadata[MetaWorktreeBase]); err == nil {
		out.Files, out.Commits = files, commits
	}
	return out, nil
}

// isolationNote is what a finished isolated subagent's result adds:
// Claude Code's "worktreePath: …" and "worktreeBranch: …" lines when its
// worktree was kept, "" otherwise.
// isolationOf is the worktree and branch of an isolated subagent whose
// worktree is still there ("" otherwise).
func (m *AgentsModule) isolationOf(ctx context.Context, childID string) (path, branch string) {
	sess, err := m.s.repos.Sessions.GetTx(context.WithoutCancel(ctx), m.s.db.SQL(), childID)
	if err != nil || !isolated(sess) || !dirExists(sess.Metadata[MetaWorktreePath]) {
		return "", ""
	}
	return sess.Metadata[MetaWorktreePath], sess.Metadata[MetaWorktreeBranch]
}

func (m *AgentsModule) isolationNote(ctx context.Context, childID string) string {
	sess, err := m.s.repos.Sessions.GetTx(context.WithoutCancel(ctx), m.s.db.SQL(), childID)
	if err != nil || !isolated(sess) || !dirExists(sess.Metadata[MetaWorktreePath]) {
		return ""
	}
	out := "\nworktreePath: " + sess.Metadata[MetaWorktreePath]
	if b := sess.Metadata[MetaWorktreeBranch]; b != "" {
		out += "\nworktreeBranch: " + b
	}
	return out
}

// restoreIsolation makes the worktree of an isolated subagent again when
// a new turn starts after it was removed (the child was sent more work),
// so that the child never runs in the shared checkout. It runs on the
// session actor at turn start.
func (m *AgentsModule) restoreIsolation(ctx context.Context, sessionID string) {
	sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), sessionID)
	if err != nil || !isolated(sess) {
		return
	}
	path := sess.Metadata[MetaWorktreePath]
	if sess.WorkspacePath != path || dirExists(path) {
		return
	}
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	_, sparse, links := m.s.worktreeSettings(m.s.sessionSettings(gctx, sess.ID, sess.WorkspacePath))
	if _, err := workspace.CreateSessionWorktree(m.s.worktreeCtx(gctx, sess.ParentSessionID, sess.Metadata[MetaWorktreeRepo]), workspace.WorktreeSpec{
		Repo: sess.Metadata[MetaWorktreeRepo], Name: sess.Metadata[MetaWorktreeName],
		Branch: sess.Metadata[MetaWorktreeBranch], Path: path, SparsePaths: sparse, SymlinkDirs: links,
	}); err != nil {
		m.s.log.Warn("agents: recreate an agent worktree", "child", sessionID, "path", path, "err", err)
	}
}
