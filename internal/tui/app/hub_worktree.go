package app

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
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

// sessionWorktrees lists the worktrees that still exist of the sessions.
func sessionWorktrees(ctx context.Context, link daemonlink.Link, ids []string) []sessWorktree {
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
