package workspace

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Entry describes one directory entry.
type Entry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Dir     bool      `json:"dir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

// TextHit is one search-text match.
type TextHit struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Workspace is the file view of one session.
type Workspace struct {
	// root is the primary root (a string). A session moved by
	// EnterWorktree or ExitWorktree rebases it (Rebase), so it is read
	// atomically: the tools of a running turn follow the move.
	root atomic.Value
	// extra are additional canonical roots (see roots.go); absolute paths
	// inside them pass Resolve.
	extra []string
	// shared is the folder of SetShared ("" for none).
	shared string
}

// New validates and wraps root (created if missing).
func New(root string) (*Workspace, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("workspace: root path is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("workspace: abs %s: %w", root, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("workspace: stat %s: %w", abs, err)
		}
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return nil, fmt.Errorf("workspace: mkdir %s: %w", abs, err)
		}
		info, err = os.Stat(abs)
		if err != nil {
			return nil, err
		}
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace: %s is not a directory", abs)
	}
	w := &Workspace{}
	w.root.Store(filepath.Clean(abs))
	return w, nil
}

// Wrap is New for the root of a running session: a root that no longer
// exists is not created again. The directory of a session can be deleted
// while it runs; the session goes on, file tools with absolute paths
// still work, and shell commands are refused until it is back (Claude
// Code). Creating it again here would hide that from the shell.
func Wrap(root string) (*Workspace, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("workspace: root path is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("workspace: abs %s: %w", root, err)
	}
	if info, err := os.Stat(abs); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("workspace: %s is not a directory", abs)
	} else if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("workspace: stat %s: %w", abs, err)
	}
	w := &Workspace{}
	w.root.Store(filepath.Clean(abs))
	return w, nil
}

// Root returns the absolute, cleaned workspace root.
func (w *Workspace) Root() string {
	r, _ := w.root.Load().(string)
	return r
}

// Rebase moves the primary root to dir, an existing directory (the
// session moved into or out of a worktree). Tools holding the workspace
// resolve paths against the new root from their next call on.
func (w *Workspace) Rebase(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("workspace: abs %s: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("workspace: stat %s: %w", abs, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("workspace: %s is not a directory", abs)
	}
	w.root.Store(filepath.Clean(abs))
	return nil
}

// Resolve maps a user-supplied (relative or absolute-inside-root) path to
// a safe path under the root. It rejects traversal outside the root and,
// for existing paths, symlink escapes. Creation-safe: non-existent paths
// are checked against their nearest existing ancestor.
func (w *Workspace) Resolve(p string) (string, error) {
	if p == "" {
		p = "."
	}
	var joined string
	if filepath.IsAbs(p) {
		joined = filepath.Clean(p)
	} else {
		joined = filepath.Clean(filepath.Join(w.Root(), p))
	}
	if !w.containsAny(joined) {
		return "", fmt.Errorf("workspace: path %q escapes workspace root %q", p, w.Root())
	}
	// Symlink containment: evaluate the nearest existing ancestor.
	cur := joined
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if !w.containsAny(real) {
				return "", fmt.Errorf("workspace: path %q resolves outside the workspace", p)
			}
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return joined, nil
}

func (w *Workspace) contains(p string) bool {
	rel, err := filepath.Rel(w.Root(), filepath.Clean(p))
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && rel != "..")
}

// ReadFile reads a workspace file with a byte cap.
func (w *Workspace) ReadFile(p string, maxBytes int64) ([]byte, error) {
	full, err := w.Resolve(p)
	if err != nil {
		return nil, err
	}
	return readCapped(full, p, maxBytes)
}

// ReadFileAt reads the file at an absolute path (see Locate) with a byte
// cap, inside the working directories or not. The caller has decided
// that the path may be read (the permission gate).
func (w *Workspace) ReadFileAt(abs, shown string, maxBytes int64) ([]byte, error) {
	if !filepath.IsAbs(abs) {
		return nil, fmt.Errorf("workspace: %q is not an absolute path", abs)
	}
	return readCapped(abs, shown, maxBytes)
}

func readCapped(full, shown string, maxBytes int64) ([]byte, error) {
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("workspace: read %s: %w", shown, err)
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		data = data[:maxBytes]
	}
	return data, nil
}

// WriteFile writes atomically: data lands in a sibling temp file which is
// then renamed over the target. Parent directories are created.
func (w *Workspace) WriteFile(p string, data []byte) error {
	full, err := w.Resolve(p)
	if err != nil {
		return err
	}
	return writeAtomic(full, p, data)
}

// WriteFileAt writes the file at an absolute path (see Locate)
// atomically, inside the working directories or not. The caller has
// decided that the path may be written (the permission gate).
func (w *Workspace) WriteFileAt(abs, shown string, data []byte) error {
	if !filepath.IsAbs(abs) {
		return fmt.Errorf("workspace: %q is not an absolute path", abs)
	}
	return writeAtomic(abs, shown, data)
}

func writeAtomic(full, p string, data []byte) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(full); err == nil && st.Mode().IsRegular() {
		mode = st.Mode().Perm() // an overwrite keeps the file's permissions
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("workspace: mkdir for %s: %w", p, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".sxh-write-*")
	if err != nil {
		return fmt.Errorf("workspace: temp for %s: %w", p, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("workspace: write %s: %w", p, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return fmt.Errorf("workspace: publish %s: %w", p, err)
	}
	return nil
}

// Stat returns entry metadata.
func (w *Workspace) Stat(p string) (Entry, error) {
	full, err := w.Resolve(p)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return Entry{}, fmt.Errorf("workspace: stat %s: %w", p, err)
	}
	return entryOf(w.Root(), full, info), nil
}

// ListDir lists one directory (non-recursive), sorted by name.
func (w *Workspace) ListDir(p string) ([]Entry, error) {
	full, err := w.Resolve(p)
	if err != nil {
		return nil, err
	}
	return w.listDir(full, p)
}

// ListDirAt lists the directory at an absolute path (see Locate), inside
// the roots or not: the caller decided.
func (w *Workspace) ListDirAt(abs, shown string) ([]Entry, error) {
	if !filepath.IsAbs(abs) {
		return nil, fmt.Errorf("workspace: %q is not an absolute path", abs)
	}
	return w.listDir(abs, shown)
}

func (w *Workspace) listDir(full, p string) ([]Entry, error) {
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, fmt.Errorf("workspace: list %s: %w", p, err)
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, entryOf(w.Root(), filepath.Join(full, e.Name()), info))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SearchFiles returns workspace-relative paths matching a glob pattern.
func (w *Workspace) SearchFiles(pattern string) ([]string, error) {
	return w.SearchFilesIn(w.Root(), pattern)
}

// SearchFilesIn returns the files below the absolute directory base
// whose path relative to base matches a glob pattern. Files under the
// primary root are named relative to it, others by absolute path (see
// DisplayPath). base may lie outside the roots: the caller decided.
func (w *Workspace) SearchFilesIn(base, pattern string) ([]string, error) {
	if pattern == "" {
		pattern = "**/*"
	}
	if err := isDir(base); err != nil {
		return nil, err
	}
	var out []string
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable subtrees are skipped, not fatal
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return nil
		}
		ok, err := matchPattern(pattern, filepath.ToSlash(rel))
		if err != nil || !ok {
			return nil
		}
		out = append(out, w.DisplayPath(path))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// matchPattern supports ** recursion on top of filepath.Match. Patterns
// without a path separator match the file's base name anywhere in the tree.
func matchPattern(pattern, name string) (bool, error) {
	if !strings.Contains(pattern, "/") && !strings.Contains(pattern, "**") {
		return filepath.Match(pattern, filepath.Base(name))
	}
	if strings.Contains(pattern, "**") {
		idx := strings.Index(pattern, "**")
		prefix := strings.Trim(pattern[:idx], "/")
		suffix := strings.Trim(pattern[idx+2:], "/")
		if prefix != "" && !strings.HasPrefix(name, prefix+"/") && name != prefix {
			return false, nil
		}
		if suffix != "" &&
			!strings.HasSuffix(name, "/"+suffix) && filepath.Base(name) != suffix {
			return false, nil
		}
		return true, nil
	}
	return filepath.Match(pattern, name)
}

// SearchText walks text files (skipping .git and binaries by NUL probe)
// and returns matches of query (regular expression when regex is true).
// maxHits bounds the result set; maxFileBytes caps per-file scanning.
func (w *Workspace) SearchText(query, glob string, regex bool, maxHits, maxFileBytes int64) ([]TextHit, error) {
	return w.SearchTextIn(w.Root(), query, glob, regex, maxHits, maxFileBytes)
}

// SearchTextIn is SearchText below the absolute path base (a directory,
// or one file). The glob is matched against paths relative to base; hits
// are named as SearchFilesIn names files. base may lie outside the
// roots: the caller decided.
func (w *Workspace) SearchTextIn(base, query, glob string, regex bool, maxHits, maxFileBytes int64) ([]TextHit, error) {
	if _, err := os.Stat(base); err != nil {
		return nil, fmt.Errorf("workspace: search %s: %w", base, err)
	}
	if maxHits <= 0 {
		maxHits = 200
	}
	if maxFileBytes <= 0 {
		maxFileBytes = 1 << 20
	}
	var re *regexp.Regexp
	if regex {
		var err error
		re, err = regexp.Compile(query)
		if err != nil {
			return nil, fmt.Errorf("workspace: bad regex: %w", err)
		}
	}
	var out []TextHit
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if len(out) >= int(maxHits) {
			return filepath.SkipAll
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxFileBytes || info.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return nil
		}
		if rel == "." {
			rel = filepath.Base(path) // base is the file itself
		}
		if glob != "" {
			if ok, err := matchPattern(glob, filepath.ToSlash(rel)); err != nil || !ok {
				return nil
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if strings.ContainsRune(string(data[:min(len(data), 8192)]), 0) {
			return nil // binary
		}
		for i, line := range strings.Split(string(data), "\n") {
			matched := false
			if re != nil {
				matched = re.MatchString(line)
			} else {
				matched = strings.Contains(line, query)
			}
			if matched {
				out = append(out, TextHit{Path: w.DisplayPath(path), Line: i + 1, Text: truncate(line, 400)})
				if len(out) >= int(maxHits) {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil && err != filepath.SkipAll {
		return nil, err
	}
	return out, nil
}

func isDir(p string) error {
	st, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("workspace: search %s: %w", p, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("workspace: %s is not a directory", p)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func entryOf(root, full string, info os.FileInfo) Entry {
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		rel = full // an entry of an additional root is named by its absolute path
	}
	return Entry{
		Name:    info.Name(),
		Path:    filepath.ToSlash(rel),
		Dir:     info.IsDir(),
		Size:    info.Size(),
		ModTime: info.ModTime().UTC(),
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
