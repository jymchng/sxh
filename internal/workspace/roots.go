package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	return w.shared != "" && within(w.shared, p)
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
	out = append(out, w.extra...)
	if w.shared == "" {
		return out
	}
	return append([]string{w.shared}, out...)
}

// SetShared adds a folder that is no root but that the permission gate
// takes for a working directory: the one the session of an agent that
// works elsewhere is in. Like SetExtraRoots it is called before the
// workspace is shared.
func (w *Workspace) SetShared(dir string) {
	if dir != "" && !within(w.Root(), dir) {
		w.shared = dir
	}
}

func (w *Workspace) realRoot() string {
	if real, err := filepath.EvalSymlinks(w.Root()); err == nil {
		return filepath.Clean(real)
	}
	return w.Root()
}

// maxLinks bounds the symbolic links FollowPath follows (the kernel's
// limit).
const maxLinks = 40

// FollowPath resolves an absolute path the way the kernel does when a
// program opens it: every symbolic link on the way is followed, the last
// one included, a dangling link leads to its missing target, and ".."
// leaves the folder a link led to, not the one that holds the link (so p
// must not be cleaned first where that matters). What does not exist
// yet is kept as written. ok is false when the path cannot be settled: a
// loop of links (real is then p), or a folder that may not be examined
// (real is as far as the links could be followed).
func FollowPath(p string) (real string, ok bool) {
	if !filepath.IsAbs(p) {
		return filepath.Clean(p), false
	}
	sep := string(filepath.Separator)
	vol := filepath.VolumeName(p)
	root := vol + sep
	cur, missing, links := root, false, 0
	todo := strings.Split(p[len(vol):], sep)
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			if cur = filepath.Dir(cur); missing {
				_, err := os.Lstat(cur)
				missing = err != nil
			}
			continue
		}
		next := filepath.Join(cur, name)
		if missing {
			cur = next
			continue
		}
		st, err := os.Lstat(next)
		switch {
		case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return filepath.Join(append([]string{next}, todo...)...), false
		case err != nil:
			missing = true
		case st.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(next)
			if links++; err != nil || links > maxLinks {
				return filepath.Clean(p), false
			}
			todo = append(strings.Split(target, sep), todo...)
			if filepath.IsAbs(target) {
				cur = root
			}
			continue
		}
		cur = next
	}
	return cur, true
}

// RealPath is where an absolute path leads once its symbolic links are
// followed (FollowPath): a file that does not exist yet lands where its
// nearest existing ancestor really is, or where a dangling link points.
func RealPath(p string) string {
	real, _ := FollowPath(filepath.Clean(p))
	return real
}

// DisplayPath names an absolute path for tool output: relative to the
// primary root when inside it, else absolute (slash-separated).
func (w *Workspace) DisplayPath(abs string) string {
	if rel, err := filepath.Rel(w.Root(), abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(abs)
}
