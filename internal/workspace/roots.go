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
		if within(w.Root(), real) {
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
	return append([]string{w.Root()}, w.extra...)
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

// Location is where a tool path lands (see Locate).
type Location struct {
	// Abs is the absolute, cleaned path; Real is Abs with the symbolic
	// links of its longest existing prefix resolved.
	Abs, Real string
	// Inside is true when both Abs and Real lie inside the primary root
	// or an additional root.
	Inside bool
}

// Locate resolves a tool path without the boundary check of Resolve: a
// relative path is taken from the primary root, "~" and "~/..." from
// the home directory, and an absolute path is kept. Nothing is read or
// created. The caller decides what a path outside the roots may do
// (the file tools leave that to the permission gate, as Claude Code's
// file tools do).
func (w *Workspace) Locate(p string) Location {
	p = strings.TrimSpace(p)
	if p == "" {
		p = "."
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(w.Root(), abs)
	}
	abs = filepath.Clean(abs)
	real := RealPath(abs)
	return Location{Abs: abs, Real: real, Inside: w.InRoots(abs) && w.InRoots(real)}
}

// InRoots reports whether an absolute path lies inside the primary root
// (as given or with its symbolic links resolved) or an additional root.
// The comparison is lexical: pass a path from Locate.
func (w *Workspace) InRoots(p string) bool {
	if w.containsAny(p) {
		return true
	}
	if rr := w.realRoot(); rr != w.Root() && within(rr, p) {
		return true
	}
	return false
}

// WorkingDirs returns the roots for the permission gate: the primary
// root (and its symlink-free form when it differs), then the additional
// roots.
func (w *Workspace) WorkingDirs() []string {
	out := []string{w.Root()}
	if rr := w.realRoot(); rr != w.Root() {
		out = append(out, rr)
	}
	return append(out, w.extra...)
}

func (w *Workspace) realRoot() string {
	if real, err := filepath.EvalSymlinks(w.Root()); err == nil {
		return filepath.Clean(real)
	}
	return w.Root()
}

// RealPath resolves the symbolic links of the longest existing prefix of
// an absolute path and keeps the rest as written (a file that does not
// exist yet lands where its nearest existing ancestor really is).
func RealPath(p string) string {
	rest := ""
	for cur := filepath.Clean(p); ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p)
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// DisplayPath names an absolute path for tool output: relative to the
// primary root when inside it, else absolute (slash-separated).
func (w *Workspace) DisplayPath(abs string) string {
	if rel, err := filepath.Rel(w.Root(), abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(abs)
}
