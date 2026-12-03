package settings

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
)

// maxFileSize bounds a settings file.
const maxFileSize = 4 << 20

// workspaceIdle is how long an unused workspace stays watched.
const workspaceIdle = 30 * time.Minute

// Store caches the scope files, detects their changes and writes them.
// It is safe for concurrent use.
type Store struct {
	paths  Paths
	home   string
	system []SystemValue

	mu sync.Mutex
	// files caches every file read so far by path; owner maps a
	// workspace file to its workspace.
	files map[string]*File
	owner map[string]string
	// used records when a workspace was last asked for.
	used  map[string]time.Time
	snaps map[snapKey]*Snapshot
}

type snapKey struct {
	workspace string
	trusted   bool
}

// NewStore builds a store over the user and managed files. system is the
// lowest layer (values of the daemon configuration file); home anchors
// "~/" in file rules.
func NewStore(paths Paths, system []SystemValue, home string) *Store {
	return &Store{
		paths: paths, home: home, system: system,
		files: map[string]*File{}, owner: map[string]string{}, used: map[string]time.Time{},
		snaps: map[snapKey]*Snapshot{},
	}
}

// Paths returns the user and managed files.
func (st *Store) Paths() Paths { return st.paths }

// PathFor returns the file of a scope ("" when the scope has none: a
// disabled user or managed scope, or a workspace scope without a
// workspace).
func (st *Store) PathFor(scope Scope, workspace string) string {
	switch scope {
	case ScopeManaged:
		return st.paths.Managed
	case ScopeUser:
		return st.paths.User
	case ScopeProject:
		if workspace != "" {
			return ProjectPath(workspace)
		}
	case ScopeLocal:
		if workspace != "" {
			return LocalPath(workspace)
		}
	}
	return ""
}

// probe reads the state of a path: missing, unreadable (why) or its
// bytes.
func probe(path string) (exists bool, data []byte, problem error) {
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, nil, nil
	case err != nil:
		return true, nil, err
	case fi.IsDir():
		return true, nil, errors.New("it is a directory")
	case fi.Size() > maxFileSize:
		return true, nil, errors.New("the file is larger than 4 MiB")
	}
	data, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return true, nil, err
	}
	if data == nil {
		data = []byte{}
	}
	return true, data, nil
}

// build turns a probed state into a File, carrying over the last valid
// values of prev (the previous load of the same path) where the new
// content is invalid.
func build(scope Scope, path string, exists bool, data []byte, problem error, prev *File) *File {
	var f *File
	switch {
	case !exists:
		return missingFile(scope, path)
	case problem != nil:
		f = unreadableFile(scope, path, problem)
	default:
		f = Parse(scope, path, data)
	}
	if prev == nil {
		return f
	}
	if f.SyntaxError {
		for k, v := range prev.Values {
			f.Values[k] = v
			f.Stale[k] = true
		}
		if len(prev.Values) > 0 {
			for i := range f.Diagnostics {
				f.Diagnostics[i].Message += "; the last valid version of the file stays in effect"
			}
		}
		return f
	}
	for k := range f.Invalid {
		if v, ok := prev.Values[k]; ok {
			f.Values[k] = v
			f.Stale[k] = true
			for i := range f.Diagnostics {
				if f.Diagnostics[i].Key == k && f.Diagnostics[i].Severity == SeverityError {
					f.Diagnostics[i].Message += "; the last valid value stays in effect"
				}
			}
		}
	}
	return f
}

func read(scope Scope, path string, prev *File) *File {
	exists, data, problem := probe(path)
	return build(scope, path, exists, data, problem, prev)
}

// fileLocked returns the cached file of a path, reading it on first use.
func (st *Store) fileLocked(scope Scope, path, workspace string) *File {
	if f, ok := st.files[path]; ok {
		return f
	}
	f := read(scope, path, nil)
	st.files[path] = f
	if workspace != "" {
		st.owner[path] = workspace
	}
	return f
}

// Snapshot returns the merged settings of a workspace. workspace may be
// empty (user and managed scopes only). Project and local files are
// consulted only when trusted. The result is shared: do not modify it.
func (st *Store) Snapshot(workspace string, trusted bool) *Snapshot {
	st.mu.Lock()
	defer st.mu.Unlock()
	if workspace != "" {
		st.used[workspace] = time.Now()
	}
	key := snapKey{workspace, trusted}
	if s, ok := st.snaps[key]; ok {
		return s
	}
	var files []FileInfo
	for _, scope := range Precedence {
		path := st.PathFor(scope, workspace)
		if path == "" {
			continue
		}
		ws := ""
		if scope == ScopeProject || scope == ScopeLocal {
			ws = workspace
		}
		fi := FileInfo{File: st.fileLocked(scope, path, ws), Loaded: true}
		if ws != "" && !trusted {
			fi.Loaded = false
			if fi.Exists {
				fi.Skipped = "untrusted workspace"
			}
		}
		files = append(files, fi)
	}
	s := Merge(workspace, trusted, files, st.system, st.home)
	st.snaps[key] = s
	return s
}

// Change reports one file whose content changed on disk.
type Change struct {
	Scope Scope
	Path  string
	// Workspace is the workspace of a project or local file; empty for
	// the user and managed files (which concern every workspace).
	Workspace string
	// Keys are the known keys whose effective value in this file
	// changed, sorted.
	Keys []string
	// Errors is the number of error diagnostics of the new content.
	Errors int
}

func changedKeys(old, cur *File) []string {
	seen := map[string]bool{}
	var out []string
	for k, v := range cur.Values {
		seen[k] = true
		if ov, ok := old.Values[k]; !ok || !reflect.DeepEqual(ov, v) {
			out = append(out, k)
		}
	}
	for k := range old.Values {
		if !seen[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func errorCount(f *File) int {
	n := 0
	for _, d := range f.Diagnostics {
		if d.Severity == SeverityError {
			n++
		}
	}
	return n
}

// reloadLocked re-reads one cached path and reports whether its state on
// disk changed.
func (st *Store) reloadLocked(path string) (Change, bool) {
	old := st.files[path]
	if old == nil {
		return Change{}, false
	}
	exists, data, problem := probe(path)
	switch {
	case !exists && !old.Exists:
		return Change{}, false
	case exists && old.Exists && problem == nil && old.data != nil && bytes.Equal(data, old.data):
		return Change{}, false
	case exists && old.Exists && problem != nil && old.data == nil &&
		len(old.Diagnostics) == 1 && strings.HasPrefix(old.Diagnostics[0].Message, unreadableMessage(problem)):
		return Change{}, false // still unreadable, same reason
	}
	cur := build(old.Scope, path, exists, data, problem, old)
	st.files[path] = cur
	return Change{Scope: old.Scope, Path: path, Workspace: st.owner[path], Keys: changedKeys(old, cur), Errors: errorCount(cur)}, true
}

// Refresh re-reads every watched file and returns those that changed.
// Workspaces nobody asked about for a while stop being watched.
func (st *Store) Refresh() []Change {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	for ws, t := range st.used {
		if now.Sub(t) > workspaceIdle {
			delete(st.used, ws)
			for path, owner := range st.owner {
				if owner == ws {
					delete(st.owner, path)
					delete(st.files, path)
				}
			}
			delete(st.snaps, snapKey{ws, true})
			delete(st.snaps, snapKey{ws, false})
		}
	}
	paths := make([]string, 0, len(st.files))
	for p := range st.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var out []Change
	for _, p := range paths {
		if c, ok := st.reloadLocked(p); ok {
			out = append(out, c)
		}
	}
	if len(out) > 0 {
		st.snaps = map[snapKey]*Snapshot{}
	}
	return out
}

// Workspaces lists the watched workspaces.
func (st *Store) Workspaces() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]string, 0, len(st.used))
	for ws := range st.used {
		out = append(out, ws)
	}
	sort.Strings(out)
	return out
}
