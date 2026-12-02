package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Additional workspace roots ("/add-dir"). A session has one primary root
// (Workspace.Root, where relative paths resolve and where processes run)
// and any number of additional roots. A path inside an additional root
// must be given as an absolute path; it then passes Resolve exactly like
// a path under the primary root, including the symlink-escape check.

// CanonicalRoot validates a directory that is to become a workspace root
// and returns its absolute, symlink-free form. The directory must exist.
func CanonicalRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("workspace: root path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("workspace: abs %s: %w", path, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("workspace: %s: %w", path, err)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", fmt.Errorf("workspace: stat %s: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace: %s is not a directory", path)
	}
	return filepath.Clean(real), nil
}

// SetExtraRoots replaces the additional roots. Every path is
// canonicalised; a path that is missing or not a directory is skipped and
// reported in the returned error list (the remaining roots still apply),
// so a root deleted on disk never breaks a session. Roots equal to or
// inside the primary root or another accepted root are dropped as
// redundant.
//
// It must be called before the workspace is shared between goroutines
// (the application sets the roots while it builds a turn's tool
// registry).
func (w *Workspace) SetExtraRoots(paths []string) []error {
	var errs []error
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		real, err := CanonicalRoot(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if within(w.root, real) {
			continue
		}
		dup := false
		for _, o := range out {
			if within(o, real) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, real)
		}
	}
	w.extra = out
	return errs
}

// ExtraRoots returns the additional roots (canonical, in the order set).
func (w *Workspace) ExtraRoots() []string {
	return append([]string(nil), w.extra...)
}

// Roots returns the primary root followed by the additional roots.
func (w *Workspace) Roots() []string {
	return append([]string{w.root}, w.extra...)
}

// containsAny reports whether p lies inside the primary or an additional
// root.
func (w *Workspace) containsAny(p string) bool {
	if w.contains(p) {
		return true
	}
	for _, r := range w.extra {
		if within(r, p) {
			return true
		}
	}
	return false
}

// within reports whether p equals root or lies below it (lexically; both
// must be absolute).
func within(root, p string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(p))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Within reports whether path equals root or lies below it. Both are
// compared lexically after cleaning; callers canonicalise first when
// symlinks matter.
func Within(root, path string) bool { return within(root, path) }
