// Package facts is the daemon's workspace fact cache (PERF-DMN-15): the
// answers of the file system to the questions the daemon asks again and
// again (does this file exist, what does it hold, what does this folder
// list, where does this link lead), kept in memory and dropped the moment
// the file system changes them.
//
// Every request used to walk the same folders: the instruction files of
// every parent folder, the settings files, the trust state, the git
// repository. A cached answer here is exact: on Linux the cache watches
// (inotify) every folder an answer depends on, from the root down,
// including the folders links lead to, and before it answers it reads
// the watch's queue without waiting. The kernel queues an event within
// the call that changes a folder entry or a file, so a change made
// before a question is asked is seen by that question, exactly as when
// the question went to the file system: edits, creations, removals,
// renames and changed links count at once, as before.
//
// Where the cache cannot watch (another system, a remote or FUSE file
// system, the watch limits reached, a relative path) it asks the file
// system every time, as before.
//
// [FS] is the file-system seam: the cache and the plain [OS] implement
// it, and [Counts] tells how many questions reached the file system
// (PERF-GUARD-09 counts them per tool call and per attach).
package facts

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
)

// FS is the file-system seam: the questions the daemon asks of files
// and folders. Paths should be absolute (a relative path is passed
// through uncached).
type FS interface {
	// Stat is os.Stat.
	Stat(name string) (fs.FileInfo, error)
	// Lstat is os.Lstat.
	Lstat(name string) (fs.FileInfo, error)
	// ReadFile is os.ReadFile. The bytes are shared: do not change them.
	ReadFile(name string) ([]byte, error)
	// ReadDir lists a folder in its own order (os.File.ReadDir(-1), not
	// sorted). The entries are shared: do not change the slice.
	ReadDir(name string) ([]fs.DirEntry, error)
	// EvalSymlinks is filepath.EvalSymlinks.
	EvalSymlinks(name string) (string, error)
}

// Counts are the calls that reached the file system through the seam.
type Counts struct {
	Stat, Lstat, Open, ReadDir, Readlink int64
}

// Total is the number of stat and open calls (Readlink and the folder
// listings included).
func (c Counts) Total() int64 { return c.Stat + c.Lstat + c.Open + c.ReadDir + c.Readlink }

// Sub returns c - o.
func (c Counts) Sub(o Counts) Counts {
	return Counts{c.Stat - o.Stat, c.Lstat - o.Lstat, c.Open - o.Open, c.ReadDir - o.ReadDir, c.Readlink - o.Readlink}
}

var counts struct {
	stat, lstat, open, readDir, readlink atomic.Int64
}

// ReadCounts returns the calls that reached the file system through the
// seam since the process started.
func ReadCounts() Counts {
	return Counts{counts.stat.Load(), counts.lstat.Load(), counts.open.Load(), counts.readDir.Load(), counts.readlink.Load()}
}

// OS is the file system itself (counted).
var OS FS = osFS{}

type osFS struct{}

func (osFS) Stat(name string) (fs.FileInfo, error) {
	counts.stat.Add(1)
	return os.Stat(name)
}

func (osFS) Lstat(name string) (fs.FileInfo, error) {
	counts.lstat.Add(1)
	return os.Lstat(name)
}

func (osFS) ReadFile(name string) ([]byte, error) {
	counts.open.Add(1)
	return os.ReadFile(name)
}

func (osFS) ReadDir(name string) ([]fs.DirEntry, error) {
	counts.readDir.Add(1)
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func (osFS) EvalSymlinks(name string) (string, error) {
	// filepath.EvalSymlinks lstats every component: count it as one
	// call per component.
	n := int64(1)
	for _, c := range name {
		if c == filepath.Separator {
			n++
		}
	}
	counts.lstat.Add(n)
	return filepath.EvalSymlinks(name)
}

func readlink(name string) (string, error) {
	counts.readlink.Add(1)
	return os.Readlink(name)
}

func lstat(name string) (fs.FileInfo, error) {
	counts.lstat.Add(1)
	return os.Lstat(name)
}

// def is the process's cache.
var def atomic.Pointer[Cache]

// Default returns the process's cache (created on first use).
func Default() *Cache {
	if c := def.Load(); c != nil {
		return c
	}
	c := New()
	if def.CompareAndSwap(nil, c) {
		return c
	}
	c.Close()
	return def.Load()
}

// Generation returns the process cache's generation: it changes every
// time a cached answer is dropped because the file system changed it.
// A consumer that derives a value from cached answers (a settings
// snapshot, an instruction bundle) may keep the value while the
// generation stays the same, and must not trust it beyond that: the
// generation is read after a drain of the change queue.
func Generation() uint64 { return Default().Generation() }

// Cached is the process's cache as an [FS] (created on first use, so a
// package may hold it in a variable without watching anything until it
// asks).
var Cached FS = lazy{}

type lazy struct{}

func (lazy) Stat(name string) (fs.FileInfo, error)      { return Default().Stat(name) }
func (lazy) Lstat(name string) (fs.FileInfo, error)     { return Default().Lstat(name) }
func (lazy) ReadFile(name string) ([]byte, error)       { return Default().ReadFile(name) }
func (lazy) ReadDir(name string) ([]fs.DirEntry, error) { return Default().ReadDir(name) }
func (lazy) EvalSymlinks(name string) (string, error)   { return Default().EvalSymlinks(name) }
