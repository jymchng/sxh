package application

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Stale agent worktrees (Claude Code 2.1.337 cleanupStaleAgentWorktrees,
// run by its retention sweep): the worktrees of isolated subagents that
// were kept and then left alone longer than cleanupPeriodDays are
// removed with their branch, but only when they hold no work: no
// uncommitted file and no commit that no other branch, remote branch or
// tag holds. A worktree a working session uses is kept. The sweep runs
// once per repository and daemon run, when a session first opens there.

// agentWorktreeNames are the directory names of agent worktrees: sxh's
// agent-<8 hex> and Claude Code's agent-a<7 or 16 hex>.
var agentWorktreeNames = regexp.MustCompile(`^agent-(?:[0-9a-f]{8}|a[0-9a-f]{7}|a[0-9a-f]{16})$`)

// sweptRepos records the repositories swept in this daemon run, and
// sweptDirs the session folders whose repository was looked up: a
// session that opens again in a folder starts no git process
// (PERF-DMN-21; a launch ran two). A folder that is in no repository
// (no .git above it, through the workspace fact cache) starts none
// either; it is looked up again once a .git appears.
var sweptRepos, sweptDirs sync.Map

// sweepTopLevel finds a folder's repository (a seam for tests).
var sweepTopLevel = workspace.TopLevel

// sweepStaleWorktrees starts the sweep of the repository dir belongs to,
// once per daemon run.
func (m *AgentsModule) sweepStaleWorktrees(dir string) {
	if m == nil || m.ctx == nil || dir == "" {
		return
	}
	if _, done := sweptDirs.Load(dir); done || !isGitRepo(dir) {
		return
	}
	if !m.track() {
		return // the daemon is closing
	}
	go func() {
		defer m.wg.Done()
		ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
		defer cancel()
		top, err := sweepTopLevel(ctx, dir)
		if err != nil {
			return
		}
		sweptDirs.Store(dir, true)
		if _, done := sweptRepos.LoadOrStore(top, true); done {
			return
		}
		days := cleanupDays(m.s.sessionSettings(ctx, "", dir))
		if days <= 0 {
			return
		}
		repos := []string{top} // a linked worktree: earlier versions kept its agents' worktrees in it
		if main := worktreesHome(top); main != top {
			if _, done := sweptRepos.LoadOrStore(main, true); !done {
				repos = append(repos, main)
			}
		}
		for _, repo := range repos {
			if n := m.removeStaleWorktrees(ctx, repo, time.Now().Add(-time.Duration(days)*24*time.Hour)); n > 0 {
				m.s.log.Info("agents: removed stale agent worktrees", "repo", repo, "count", n)
			}
		}
	}()
}

// cleanupDays is the cleanupPeriodDays that applies (30 when unset, 0 =
// do not sweep).
func cleanupDays(snap *settings.Snapshot) int {
	if snap == nil || snap.HasErrors() {
		return 0
	}
	e := snap.Entry(settings.KeyCleanupDays)
	if e == nil || !e.Set {
		return 30
	}
	switch v := e.Value.(type) {
	case int64:
		return int(v)
	case int:
		return v
	case float64:
		return int(v)
	}
	return 0
}

// removeStaleWorktrees removes the agent worktrees of repo last changed
// before cutoff that hold no work, and returns how many it removed.
func (m *AgentsModule) removeStaleWorktrees(ctx context.Context, repo string, cutoff time.Time) int {
	removed := 0
	for _, root := range []string{filepath.Join(repo, builtin.WorktreeDir), filepath.Join(repo, ".claude", "worktrees")} {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !agentWorktreeNames.MatchString(e.Name()) {
				continue
			}
			path := filepath.Join(root, e.Name())
			fi, err := os.Stat(path)
			if err != nil || !fi.ModTime().Before(cutoff) || m.worktreeInUse(ctx, path) {
				continue
			}
			info, ok, err := workspace.FindWorktree(ctx, repo, path)
			if err != nil || !ok || !workspace.WorktreeIdle(ctx, path, info.Branch) {
				continue
			}
			branch := info.Branch
			if branch != builtin.WorktreeBranchPrefix+e.Name() && branch != e.Name() {
				branch = "" // not the agent's own branch: keep it
			}
			if _, err := workspace.RemoveWorktree(ctx, repo, path, branch); err == nil {
				removed++
			}
		}
	}
	return removed
}

// worktreeInUse reports whether a session that is working runs in path.
func (m *AgentsModule) worktreeInUse(ctx context.Context, path string) bool {
	list, err := m.s.SessionListFiltered(ctx, SessionFilter{WorkspacePath: path})
	if err != nil {
		return true
	}
	for _, s := range list {
		if s.Status == session.Active || s.Status == session.Created {
			return true
		}
	}
	return false
}
