package market

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Claude Code 2.1.348 (D348-29): a marketplace update no longer deletes
// the user's own changes in the marketplace's folder (uncommitted
// edits, commits that are on no remote branch, a folder that is not a
// git clone); the folder goes to plugins/.trash, and is deleted from
// there after cleanupPeriodDays.

// TrashRetention is how long a folder stays in plugins/.trash (Claude
// Code's cleanupPeriodDays default).
const TrashRetention = 30 * 24 * time.Hour

func (m *Market) trashDir() string { return filepath.Join(m.Dir, ".trash") }

// hasLocalChanges reports a clone with uncommitted changes or with
// commits on no remote-tracking branch.
func hasLocalChanges(ctx context.Context, dir string) bool {
	if out, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=normal"); err == nil && strings.TrimSpace(out) != "" {
		return true
	}
	out, err := git(ctx, dir, "rev-list", "--count", "HEAD", "--not", "--remotes")
	if err != nil {
		return false
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n > 0
}

// toTrash moves dir into plugins/.trash under name and the time; it
// reports where.
func (m *Market) toTrash(dir, name string) (string, error) {
	if err := os.MkdirAll(m.trashDir(), 0o700); err != nil {
		return "", err
	}
	dest := filepath.Join(m.trashDir(), fmt.Sprintf("%s-%d", name, m.now().UnixMilli()))
	if err := os.Rename(dir, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// pruneTrash deletes the folders that have been in plugins/.trash
// longer than TrashRetention.
func (m *Market) pruneTrash() {
	entries, err := os.ReadDir(m.trashDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		if m.now().Sub(info.ModTime()) > TrashRetention {
			_ = os.RemoveAll(filepath.Join(m.trashDir(), e.Name()))
		}
	}
}

// keepLocalChanges moves a marketplace folder the user changed (or one
// that is no git clone but holds files) to plugins/.trash before an
// update replaces it; it reports whether the folder was moved.
func (m *Market) keepLocalChanges(ctx context.Context, dir, name string) bool {
	m.pruneTrash()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil && !hasLocalChanges(ctx, dir) {
		return false
	}
	_, err = m.toTrash(dir, name)
	return err == nil
}
