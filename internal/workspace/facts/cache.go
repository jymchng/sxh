package facts

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// watcher reports changes of watched folders. drain hands every change
// queued so far to f: a folder entry (dir, name), the folder itself gone
// or moved (dir, ""), or everything (overflow: all).
type watcher interface {
	// add watches a folder; false when it cannot be watched (then the
	// answers depending on it are not cached).
	add(path string, dir bool) bool
	drain(f func(dir, name string, all bool))
	close()
}

// Limits of the cache.
const (
	maxEntries  = 16384
	maxFileSize = 8 << 20 // larger files are read every time
	maxWalk     = 255     // links followed in one path (filepath.EvalSymlinks)
)

type op uint8

const (
	opStat op = iota
	opLstat
	opRead
	opDir
	opEval
)

type key struct {
	op   op
	path string
}

// dep is what an answer depends on: the entry name in folder dir.
type dep struct{ dir, name string }

type entry struct {
	key  key
	deps []dep
	fi   fs.FileInfo
	data []byte
	list []fs.DirEntry
	s    string
	err  error
	// live: kept in entries; tainted: a change was seen while it was
	// computed (it is not kept).
	live, tainted bool
}

// Cache is a file-system cache whose answers are dropped when the
// folders they depend on change (see the package documentation). It is
// safe for concurrent use.
type Cache struct {
	mu      sync.Mutex
	w       watcher
	entries map[key]*entry
	byDep   map[dep]map[*entry]struct{}
	gen     uint64
	closed  bool
}

// New returns a cache with its own watch (one per process is enough:
// use Default).
func New() *Cache {
	return &Cache{w: newWatcher(), entries: map[key]*entry{}, byDep: map[dep]map[*entry]struct{}{}}
}

// Close stops watching; the cache then answers from the file system.
func (c *Cache) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.w != nil {
		c.w.close()
		c.w = nil
	}
	c.closed = true
	c.dropAllLocked()
}

// Generation drains the change queue and returns the generation: it
// changes every time a cached answer is dropped.
func (c *Cache) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drainLocked()
	return c.gen
}

func (c *Cache) drainLocked() {
	if c.w == nil {
		return
	}
	c.w.drain(func(dir, name string, all bool) {
		switch {
		case all:
			c.dropAllLocked()
		case name == "":
			// The folder itself went away or moved: every answer that
			// looked into it, and those that named it.
			for d, set := range c.byDep {
				if d.dir == dir || d.dir == "" && d.name == dir {
					c.dropSetLocked(set)
				}
			}
			c.dropDepLocked(dep{filepath.Dir(dir), filepath.Base(dir)})
		default:
			c.dropDepLocked(dep{dir, name})
			// A folder listing depends on every entry of the folder.
			c.dropDepLocked(dep{"", dir})
		}
	})
}

func (c *Cache) dropAllLocked() {
	if len(c.entries) > 0 {
		c.gen++
	}
	for _, set := range c.byDep {
		for e := range set {
			if !e.live {
				e.tainted = true
			}
			e.live = false
		}
	}
	c.entries = map[key]*entry{}
	c.byDep = map[dep]map[*entry]struct{}{}
}

func (c *Cache) dropDepLocked(d dep) {
	if set := c.byDep[d]; set != nil {
		c.dropSetLocked(set)
	}
}

func (c *Cache) dropSetLocked(set map[*entry]struct{}) {
	for e := range set {
		c.removeLocked(e)
	}
}

func (c *Cache) removeLocked(e *entry) {
	if !e.live {
		// Being computed: it will not be kept.
		e.tainted = true
		c.unregisterLocked(e)
		return
	}
	if c.entries[e.key] == e {
		delete(c.entries, e.key)
	}
	e.live = false
	c.unregisterLocked(e)
	c.gen++
}

// lookup returns the cached answer of k after draining the queue.
func (c *Cache) lookup(k key) (*entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.w == nil {
		return nil, false
	}
	c.drainLocked()
	e, ok := c.entries[k]
	return e, ok
}

// cacheable reports whether answers about path may be cached.
func (c *Cache) cacheable(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path
}

// fill computes the answer of k with do and keeps it when every folder
// it depends on is watched and nothing changed while it was computed.
func (c *Cache) fill(k key, do func(e *entry)) *entry {
	e := &entry{key: k}
	if !c.cacheable(k.path) {
		do(e)
		return e
	}
	// The folders the path goes through, links followed. They are
	// watched, then walked again: a change between the first walk and
	// the watch would otherwise go unseen.
	var deps []dep
	var resolved string
	ok := false
	for try := 0; try < 3 && !ok; try++ {
		first, firstEnd := walk(k.path)
		if !c.watchAll(first, firstEnd) {
			do(e)
			return e
		}
		var second []dep
		second, resolved = walk(k.path)
		deps, ok = second, sameDeps(first, second) && firstEnd == resolved
	}
	if !ok {
		do(e)
		return e
	}
	// The thing named itself: a file's content (also when changed
	// through another hard link), a folder's entries (a listing, or a
	// folder's own modification time).
	deps = append(deps, dep{"", resolved})
	e.deps = deps
	// The answer is registered under its dependencies before it is
	// computed: a change seen by any drain from now on taints it.
	c.mu.Lock()
	if c.w == nil {
		c.mu.Unlock()
		do(e)
		return e
	}
	c.drainLocked()
	c.registerLocked(e)
	c.mu.Unlock()

	do(e)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.drainLocked()
	if e.tainted || c.w == nil || k.op == opRead && e.err == nil && len(e.data) > maxFileSize {
		c.unregisterLocked(e)
		return e
	}
	if len(c.entries) >= maxEntries {
		c.unregisterLocked(e)
		c.dropAllLocked()
		c.registerLocked(e)
	}
	e.live = true
	c.entries[k] = e
	return e
}

func (c *Cache) registerLocked(e *entry) {
	for _, d := range e.deps {
		set := c.byDep[d]
		if set == nil {
			set = map[*entry]struct{}{}
			c.byDep[d] = set
		}
		set[e] = struct{}{}
	}
}

func (c *Cache) unregisterLocked(e *entry) {
	for _, d := range e.deps {
		if set := c.byDep[d]; set != nil {
			delete(set, e)
			if len(set) == 0 {
				delete(c.byDep, d)
			}
		}
	}
}

func sameDeps(a, b []dep) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// watchAll watches every folder of deps and the thing the path names
// (resolved: a folder, or a file); false when one cannot be watched.
func (c *Cache) watchAll(deps []dep, resolved string) bool {
	c.mu.Lock()
	w := c.w
	c.mu.Unlock()
	if w == nil {
		return false
	}
	seen := map[string]bool{}
	for _, d := range deps {
		if seen[d.dir] {
			continue
		}
		seen[d.dir] = true
		if !w.add(d.dir, true) {
			return false
		}
	}
	fi, err := lstat(resolved)
	switch {
	case err != nil:
		// Nothing there: its creation is an entry of a watched folder.
	case fi.IsDir():
		if !seen[resolved] && !w.add(resolved, true) {
			return false
		}
	case fi.Mode().IsRegular():
		if !w.add(resolved, false) {
			return false
		}
	default:
		// A device, a socket, a pipe: asked every time.
		return false
	}
	return true
}

// walk returns the folder entries a path goes through, from the root,
// following links as filepath.EvalSymlinks does: every (folder, name)
// whose change could change what the path names. It stops at the first
// entry that does not exist. resolved is the path with its links
// resolved, as far as the walk got.
func walk(path string) (deps []dep, resolved string) {
	links := 0
	var rec func(path string) (string, bool)
	rec = func(path string) (string, bool) {
		cur := string(filepath.Separator)
		rest := strings.TrimPrefix(path, cur)
		for rest != "" {
			name := rest
			if i := strings.IndexByte(rest, filepath.Separator); i >= 0 {
				name, rest = rest[:i], rest[i+1:]
			} else {
				rest = ""
			}
			switch name {
			case "", ".":
				continue
			case "..":
				cur = filepath.Dir(cur)
				continue
			}
			deps = append(deps, dep{cur, name})
			next := filepath.Join(cur, name)
			fi, err := lstat(next)
			if err != nil {
				return next, false
			}
			if fi.Mode()&fs.ModeSymlink == 0 {
				cur = next
				continue
			}
			links++
			if links > maxWalk {
				return next, false
			}
			target, err := readlink(next)
			if err != nil {
				return next, false
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(cur, target)
			}
			resolved, ok := rec(filepath.Clean(target))
			if !ok {
				return resolved, false
			}
			cur = resolved
		}
		return cur, true
	}
	resolved, _ = rec(path)
	return deps, resolved
}

// Stat is os.Stat, cached.
func (c *Cache) Stat(name string) (fs.FileInfo, error) {
	k := key{opStat, name}
	if e, ok := c.lookup(k); ok {
		return e.fi, e.err
	}
	e := c.fill(k, func(e *entry) { e.fi, e.err = OS.Stat(name) })
	return e.fi, e.err
}

// Lstat is os.Lstat, cached.
func (c *Cache) Lstat(name string) (fs.FileInfo, error) {
	k := key{opLstat, name}
	if e, ok := c.lookup(k); ok {
		return e.fi, e.err
	}
	e := c.fill(k, func(e *entry) { e.fi, e.err = OS.Lstat(name) })
	return e.fi, e.err
}

// ReadFile is os.ReadFile, cached (files up to 8 MiB). The bytes are
// shared: do not change them.
func (c *Cache) ReadFile(name string) ([]byte, error) {
	k := key{opRead, name}
	if e, ok := c.lookup(k); ok {
		return e.data, e.err
	}
	e := c.fill(k, func(e *entry) { e.data, e.err = OS.ReadFile(name) })
	return e.data, e.err
}

// ReadDir lists a folder in its own order, cached. The entries are
// shared: do not change the slice.
func (c *Cache) ReadDir(name string) ([]fs.DirEntry, error) {
	k := key{opDir, name}
	if e, ok := c.lookup(k); ok {
		return e.list, e.err
	}
	e := c.fill(k, func(e *entry) { e.list, e.err = OS.ReadDir(name) })
	return e.list, e.err
}

// EvalSymlinks is filepath.EvalSymlinks, cached.
func (c *Cache) EvalSymlinks(name string) (string, error) {
	k := key{opEval, name}
	if e, ok := c.lookup(k); ok {
		return e.s, e.err
	}
	e := c.fill(k, func(e *entry) { e.s, e.err = OS.EvalSymlinks(name) })
	return e.s, e.err
}

// IsNotExist reports whether err says a file does not exist (the cached
// errors are the file system's own).
func IsNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
