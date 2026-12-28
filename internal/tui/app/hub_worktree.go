package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/workspace/wtlock"
)

// SESS-16: removing a session from the hub asks about its git worktree
// (keep or remove), and work that is on no remote is only discarded
// after an explicit answer, as `sxh rm` protects it.

// sessWorktree is the worktree of a session about to be removed.
type sessWorktree struct {
	id, repo, path string
	dirty          bool
	unpushed       int
}

func gitIn(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// worktreeUser is what a session says about where it works.
type worktreeUser struct {
	ID            string            `json:"id"`
	Status        string            `json:"status"`
	WorkspacePath string            `json:"workspace_path"`
	Metadata      map[string]string `json:"metadata"`
}

// usesWorktree reports whether a session works in the worktree at path:
// it was started in it, or its working directory lies in it.
func usesWorktree(u worktreeUser, path string) bool {
	path = filepath.Clean(path)
	if wp := u.Metadata["worktree_path"]; wp != "" && filepath.Clean(wp) == path {
		return true
	}
	if u.WorkspacePath == "" {
		return false
	}
	ws := filepath.Clean(u.WorkspacePath)
	return ws == path || strings.HasPrefix(ws, path+string(filepath.Separator))
}

// worktreesInUse returns the worktree paths, among those given, that a
// session outside removing still uses. Claude Code 2.1.346: "Fixed
// deleting a background session in claude agents also deleting a
// worktree that another session uses, with its uncommitted changes".
func worktreesInUse(ctx context.Context, link daemonlink.Link, paths []string, removing map[string]bool) map[string]bool {
	used := map[string]bool{}
	if len(paths) == 0 {
		return used
	}
	var r struct {
		Sessions []worktreeUser `json:"sessions"`
	}
	if link.Call(ctx, "session.list", map[string]any{"limit": 500}, &r) != nil {
		// Who else uses them is unknown: keep every worktree.
		for _, p := range paths {
			used[p] = true
		}
		return used
	}
	for _, u := range r.Sessions {
		if removing[u.ID] || u.Status == "ARCHIVED" {
			continue // a removed session uses nothing
		}
		for _, p := range paths {
			if usesWorktree(u, p) {
				used[p] = true
			}
		}
	}
	return used
}

// sessionWorktrees lists the worktrees that still exist of the sessions
// and that no other session uses: a worktree shared with a session that
// stays is neither asked about nor removed. A worktree that several of
// the sessions share is listed once, with the last of them.
func sessionWorktrees(ctx context.Context, link daemonlink.Link, ids []string) []sessWorktree {
	all := ownWorktrees(ctx, link, ids)
	removing := map[string]bool{}
	for _, id := range ids {
		removing[id] = true
	}
	paths := make([]string, 0, len(all))
	last := map[string]int{}
	for i, w := range all {
		paths = append(paths, w.path)
		last[w.path] = i
	}
	used := worktreesInUse(ctx, link, paths, removing)
	var out []sessWorktree
	for i, w := range all {
		if !used[w.path] && last[w.path] == i {
			out = append(out, w)
		}
	}
	return out
}

// ownWorktrees lists the worktrees that still exist of the sessions.
func ownWorktrees(ctx context.Context, link daemonlink.Link, ids []string) []sessWorktree {
	var out []sessWorktree
	for _, id := range ids {
		var sess struct {
			Metadata map[string]string `json:"metadata"`
		}
		if link.Call(ctx, "session.get", map[string]any{"session_id": id}, &sess) != nil {
			continue
		}
		path := sess.Metadata["worktree_path"]
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if _, err := gitIn(path, "rev-parse", "--short", "HEAD"); err != nil {
			continue // not a git worktree any more
		}
		w := sessWorktree{id: id, repo: sess.Metadata["worktree_repo"], path: path}
		if s, _ := gitIn(path, "status", "--porcelain"); s != "" {
			w.dirty = true
		}
		if n, _ := gitIn(path, "rev-list", "--count", "HEAD", "--not", "--remotes"); n != "" {
			w.unpushed, _ = strconv.Atoi(n)
		}
		out = append(out, w)
	}
	return out
}

// worktreeQuestion is the hub's question and whether an answer of yes
// discards work.
func worktreeQuestion(wts []sessWorktree) (text string, loses bool) {
	unpushed, dirty := 0, 0
	for _, w := range wts {
		unpushed += w.unpushed
		if w.dirty {
			dirty++
		}
	}
	// The line fits 80 columns with its key hints.
	if unpushed == 0 && dirty == 0 {
		if len(wts) > 1 {
			return "Remove their " + strconv.Itoa(len(wts)) + " git worktrees too? y remove · n keep · esc cancel", false
		}
		return "Remove its git worktree too? y remove · n keep · esc cancel", false
	}
	lost := "uncommitted changes"
	if unpushed > 0 {
		lost = strconv.Itoa(unpushed) + " unpushed commit"
		if unpushed > 1 {
			lost += "s"
		}
		if dirty > 0 {
			lost += " + changes"
		}
	}
	head := "Worktree has "
	if len(wts) > 1 {
		head = strconv.Itoa(len(wts)) + " worktrees have "
	}
	return head + lost + ". y discard · n keep · esc cancel", true
}

// removeWorktrees removes the worktrees; a worktree with work on no
// remote goes only with discard. It returns the paths it left.
func removeWorktrees(wts []sessWorktree, discard bool) (left []string) {
	for _, w := range wts {
		if (w.dirty || w.unpushed > 0) && !discard {
			left = append(left, w.path)
			continue
		}
		repo := w.repo
		if repo == "" {
			repo = w.path
		}
		// The session's own lock goes with it; a lock sxh did not make
		// stays and so does the worktree.
		if err := wtlock.Release(context.Background(), repo, w.path); err != nil {
			left = append(left, w.path+" (locked by something other than sxh)")
			continue
		}
		args := []string{"worktree", "remove"}
		if discard {
			args = append(args, "--force")
		}
		if _, err := gitIn(repo, append(args, w.path)...); err != nil {
			left = append(left, w.path)
		}
	}
	return left
}

// askWorktrees puts the question to the hub: yes and no repeat the
// removal with the answer.
func askWorktrees(m *Model, wts []sessWorktree, answer func(choice string) tea.Msg) tea.Cmd {
	h := m.hub()
	if h == nil {
		return nil
	}
	text, loses := worktreeQuestion(wts)
	yes := hub.WorktreeRemove
	if loses {
		yes = hub.WorktreeDiscard
	}
	h.Confirm(text, answer(yes), answer(hub.WorktreeKeep))
	return nil
}
