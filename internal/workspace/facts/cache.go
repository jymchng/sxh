package facts

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// change is one change a watch reported.
type change struct {
	kind changeKind
	// path is the watched folder or file; name the entry of the folder
	// the change is about ("" for the watched thing itself).
	path, name string
}

type changeKind uint8

const (
	// changedAll: changes were lost (queue overflow): forget everything.
	changedAll changeKind = iota
	// changedEntry: an entry of the folder was created, removed or
	// renamed (the folder's listing and modification time change).
	changedEntry
	// changedContent: the content or attributes of an entry changed.
	changedContent
	// changedItself: the content or attributes of the watched thing.
	changedItself
	// changedGone: the watched thing was removed or moved away.
	changedGone
)

// watcher reports changes of watched folders and files.
type watcher interface {
	// add watches a folder (dir) or a file; false when it cannot be
	// watched (then the answers depending on it are not cached).
	add(path string, dir bool) bool
	// has reports whether path is watched (under that name).
	has(path string) bool
	// drain hands every change queued so far to f, without waiting.
	drain(f func(change))
	close()
}

// Limits of the cache.
const (
	maxEntries  = 16384
	maxFileSize = 8 << 20 // larger files are read every time
	maxWalk     = 255     // links followed in one path (filepath.EvalSymlinks)
	maxLog      = 1024    // changes remembered for fills in flight
)

type op uint8

const (
	opStat op = iota
	opLstat
	opRead
	opDir
	opEval
	// opWalk: the folder entries a folder's path goes through (deps)
	// and where it leads (s); kept so a path below it walks one step.
	opWalk
)

type key struct {
	op   op
	path string
}

// dep is what an answer depends on: the entry name in folder dir, or
// (dir "") the thing at name itself: a file's content, a folder's set
// of entries.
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
	// complete (opWalk): every entry of the path exists.
	complete bool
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
	// log holds the changes drained since sequence number logBase, so
	// a fill can tell whether one touched what it walked.
	log     []change
	logBase uint64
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
	c.w.drain(func(ch change) {
		if len(c.log) >= maxLog {
			half := len(c.log) / 2
			c.log = append(c.log[:0], c.log[half:]...)
			c.logBase += uint64(half)
		}
		c.log = append(c.log, ch)
		switch ch.kind {
		case changedAll:
			c.dropAllLocked()
		case changedEntry:
			c.dropDepLocked(dep{ch.path, ch.name})
			c.dropDepLocked(dep{"", ch.path})
		case changedContent:
			c.dropDepLocked(dep{ch.path, ch.name})
		case changedItself:
			c.dropDepLocked(dep{"", ch.path})
		case changedGone:
			// Every answer that looked into it, and those that named it.
			for d, set := range c.byDep {
				if d.dir == ch.path || d.dir == "" && d.name == ch.path {
					c.dropSetLocked(set)
				}
			}
			c.dropDepLocked(dep{filepath.Dir(ch.path), filepath.Base(ch.path)})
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

// seqLocked is the sequence number of the next change drained.
func (c *Cache) seqLocked() uint64 { return c.logBase + uint64(len(c.log)) }

// touchedLocked reports whether a change drained since sequence number
// since may concern a walk through deps to resolved.
func (c *Cache) touchedLocked(since uint64, deps []dep, resolved string) bool {
	if since < c.logBase {
		return true
	}
	for _, ch := range c.log[since-c.logBase:] {
		switch ch.kind {
		case changedAll, changedGone:
			return true
		}
		if ch.path == resolved {
			return true
		}
		for _, d := range deps {
			if d.dir == ch.path {
				return true
			}
		}
	}
	return false
}

// fill computes the answer of k with do and keeps it when every folder
// it depends on is watched and nothing changed while it was computed.
//
// The path is walked (its folders, links followed) and every folder on
// the way watched. A change of the walked entries after the walk is
// seen: either it was drained before the answer was registered (it is
// in the log: walk again), or it is drained after (it drops the
// answer). A walk through a folder not yet watched is done again once
// the watch is in place.
func (c *Cache) fill(k key, do func(e *entry)) *entry {
	e := &entry{key: k}
	if !c.cacheable(k.path) {
		do(e)
		return e
	}
	ok := false
	var parent *entry
	var last fs.FileInfo
	for try := 0; try < 3 && !ok; try++ {
		c.mu.Lock()
		if c.w == nil {
			c.mu.Unlock()
			break
		}
		c.drainLocked()
		since := c.seqLocked()
		dir := filepath.Dir(k.path)
		known := c.entries[key{opWalk, dir}]
		c.mu.Unlock()

		var w walker
		resolved, complete := string(filepath.Separator), true
		parent = nil
		switch {
		case dir == k.path:
			// The root.
		case known != nil:
			w.deps = append(w.deps, known.deps...)
			resolved, complete = known.s, known.complete
		default:
			resolved, complete = w.walk(dir)
			parent = &entry{key: key{opWalk, dir}, deps: append([]dep(nil), w.deps...), s: resolved, complete: complete}
		}
		w.last = nil
		if complete && dir != k.path {
			resolved, _ = w.step(resolved, filepath.Base(k.path))
		}
		added, can := c.watchAll(w.deps, resolved)
		if !can {
			break
		}
		deps := w.deps
		if k.op != opEval {
			// The thing named itself: a file's content (also when
			// changed through another hard link), a folder's entries
			// (a listing, or a folder's own modification time). Where a
			// path leads does not depend on them.
			deps = append(deps, dep{"", resolved})
		}
		c.mu.Lock()
		c.drainLocked()
		if c.w != nil && !added && !c.touchedLocked(since, w.deps, resolved) {
			// The answer is registered under its dependencies before
			// it is computed: a change drained from now on taints it.
			e.deps = deps
			c.registerLocked(e)
			if parent != nil && c.entries[parent.key] == nil {
				parent.live = true
				c.entries[parent.key] = parent
				c.registerLocked(parent)
			}
			ok = true
			if resolved == k.path {
				last = w.last // (no link on the way: what stat and lstat say)
			}
		}
		c.mu.Unlock()
	}
	if !ok {
		do(e)
		return e
	}

	if (k.op == opStat || k.op == opLstat) && last != nil {
		// The walk's lstat of the thing itself, no link: what a stat
		// would say (a change since is in the log, checked above, or
		// drops the answer below).
		e.fi = last
	} else {
		do(e)
	}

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

// watchAll watches every folder of deps and the thing the path names
// (resolved: a folder, or a file). added: a folder's watch was added
// (the walk must be done again under it); can: false when one cannot be
// watched.
func (c *Cache) watchAll(deps []dep, resolved string) (added, can bool) {
	c.mu.Lock()
	w := c.w
	c.mu.Unlock()
	if w == nil {
		return false, false
	}
	var last string
	for _, d := range deps {
		if d.dir == last {
			continue
		}
		last = d.dir
		if w.has(d.dir) {
			continue
		}
		if !w.add(d.dir, true) {
			return false, false
		}
		added = true
	}
	if w.has(resolved) {
		return added, true
	}
	fi, err := lstat(resolved)
	switch {
	case err != nil:
		// Nothing there: its creation is an entry of a watched folder.
		return added, true
	case fi.IsDir():
		if !w.add(resolved, true) {
			return false, false
		}
	case fi.Mode().IsRegular():
		if !w.add(resolved, false) {
			return false, false
		}
	default:
		// A device, a socket, a pipe: asked every time.
		return false, false
	}
	// A new watch of the thing itself needs no second walk: the answer
	// is computed after it is in place, and replacing the thing is an
	// entry of a watched folder.
	return added, true
}

// walker walks paths as filepath.EvalSymlinks does, collecting the
// folder entries (folder, name) the walk goes through: every entry
// whose change could change where the path leads.
type walker struct {
	deps  []dep
	links int
	// last is the lstat of the last entry stepped into, when it exists
	// and is no link.
	last fs.FileInfo
}

// walk walks an absolute, clean path from the root. resolved is where
// it leads, as far as the walk got; complete: every entry exists.
func (w *walker) walk(path string) (resolved string, complete bool) {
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
		next, ok := w.step(cur, name)
		if !ok {
			return next, false
		}
		cur = next
	}
	return cur, true
}

// step walks from the resolved folder cur into its entry name.
func (w *walker) step(cur, name string) (string, bool) {
	w.deps = append(w.deps, dep{cur, name})
	next := filepath.Join(cur, name)
	fi, err := lstat(next)
	w.last = nil
	if err != nil {
		return next, false
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		w.last = fi
		return next, true
	}
	w.links++
	if w.links > maxWalk {
		return next, false
	}
	target, err := readlink(next)
	if err != nil {
		return next, false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(cur, target)
	}
	return w.walk(filepath.Clean(target))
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
