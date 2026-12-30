package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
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
// worktree-agent-<id> (Claude Code: .claude/worktrees/agent-<id>), in the
// repository's main folder also when the parent works in a worktree. When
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

// noAgentWorktree is Claude Code 2.1.358's answer to isolation
// "worktree" outside a repository (live, told/auto-agent-inputs).
const noAgentWorktree = "Cannot create agent worktree: not in a git repository and no WorktreeCreate hooks are configured. Configure WorktreeCreate/WorktreeRemove hooks in settings.json to use worktree isolation with other VCS systems. A mod that hooks vcs.isolate can also work, if mods can run here and it loads."

// worktreesHome is the folder whose .sxh-worktrees holds the worktrees
// made for a session that works in the working tree at top: the
// repository's main folder, also when top is a linked worktree (Claude
// Code 2.1.358, live, 2026-12-30). The commit they start from is top's.
func worktreesHome(top string) string {
	if main := workspace.MainFolder(top); main != "" {
		return main
	}
	return top
}

// isolationWorktree makes the worktree of an isolated subagent of a
// session whose workspace is dir, and returns the metadata to record.
// prepare fills the settings-driven fields of the spec (nil = none).
func isolationWorktree(ctx context.Context, dir string, prepare func(workspace.WorktreeSpec) workspace.WorktreeSpec) (path string, meta map[string]string, err error) {
	top, err := workspace.TopLevel(ctx, dir)
	if err != nil && workspace.HookMakesWorktrees(ctx) {
		top, err = dir, nil // another version control system's hook
	}
	if err != nil {
		return "", nil, errors.New(noAgentWorktree)
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	name := "agent-" + hex.EncodeToString(b[:])
	spec := workspace.WorktreeSpec{
		Repo: top, Name: name, Branch: builtin.WorktreeBranchPrefix + name,
		Path: filepath.Join(worktreesHome(top), builtin.WorktreeDir, name),
	}
	if prepare != nil {
		spec = prepare(spec)
	}
	wt, err := workspace.CreateSessionWorktree(ctx, spec)
	if err != nil {
		return "", nil, fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "workspace: "))
	}
	excludeWorktreeDir(ctx, top)
	if !wt.Hook {
		lockIsolation(ctx, top, wt.Path, name)
	}
	return wt.Path, map[string]string{
		MetaWorktreeIsolation: "agent", MetaWorktreePath: wt.Path, MetaWorktreeBranch: wt.Branch,
		MetaWorktreeRepo: top, MetaWorktreeName: name, MetaWorktreeBase: workspace.HeadCommit(ctx, wt.Path),
	}, nil
}

// lockIsolation locks an isolated agent's worktree while the agent runs
// (Claude Code 2.1.358, live, 2026-12-30: locked from the start, no
// longer once the agent ended and left work in it). Best effort.
func lockIsolation(ctx context.Context, repo, path, name string) {
	_ = workspace.NewGit(repo).WorktreeLock(ctx, path, workspace.AgentLockReason(name, os.Getpid(), processStart))
}

// isolated reports whether sess is a subagent isolated in a worktree.
func isolated(sess *session.Session) bool {
	return sess != nil && sess.Metadata[MetaWorktreeIsolation] == "agent" && sess.Metadata[MetaWorktreePath] != ""
}

// isolationRepo is the folder git runs in for the worktree of an isolated
// subagent: the one it was started from, or, once that is gone (a
// worktree removed before its agent ended), the repository's main folder.
func isolationRepo(sess *session.Session) string {
	repo, path := sess.Metadata[MetaWorktreeRepo], sess.Metadata[MetaWorktreePath]
	if dirExists(repo) {
		return repo
	}
	if i := strings.LastIndex(path, string(filepath.Separator)+builtin.WorktreeDir+string(filepath.Separator)); i > 0 && dirExists(path[:i]) {
		return path[:i]
	}
	return repo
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
		_ = workspace.NewGit(isolationRepo(sess)).WorktreeUnlock(gctx, path)
		return
	}
	branch := sess.Metadata[MetaWorktreeBranch]
	if strings.HasPrefix(branch, "-") {
		branch = ""
	}
	if _, err := workspace.RemoveWorktree(m.s.worktreeCtx(gctx, sess.ParentSessionID, isolationRepo(sess)), isolationRepo(sess), path, branch); err != nil {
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

// isolationOf is the worktree and branch of an isolated subagent whose
// worktree is still there ("" otherwise).
func (m *AgentsModule) isolationOf(ctx context.Context, childID string) (path, branch string) {
	sess, err := m.s.repos.Sessions.GetTx(context.WithoutCancel(ctx), m.s.db.SQL(), childID)
	if err != nil || !isolated(sess) || !dirExists(sess.Metadata[MetaWorktreePath]) {
		return "", ""
	}
	return sess.Metadata[MetaWorktreePath], sess.Metadata[MetaWorktreeBranch]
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
	if _, err := workspace.CreateSessionWorktree(m.s.worktreeCtx(gctx, sess.ParentSessionID, isolationRepo(sess)), workspace.WorktreeSpec{
		Repo: isolationRepo(sess), Name: sess.Metadata[MetaWorktreeName],
		Branch: sess.Metadata[MetaWorktreeBranch], Path: path, SparsePaths: sparse, SymlinkDirs: links,
	}); err != nil {
		m.s.log.Warn("agents: recreate an agent worktree", "child", sessionID, "path", path, "err", err)
		return
	}
	lockIsolation(gctx, isolationRepo(sess), path, sess.Metadata[MetaWorktreeName])
}
