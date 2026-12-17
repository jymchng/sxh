package facts

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// maxWatches bounds the folders watched; past it the cache stops adding
// (answers needing another folder are read every time).
const maxWatches = 4096

// The system's file watches are shared by every program of the user:
// a dev server that cannot add one stops with "No space left on device"
// (ENOSPC). Claude Code 2.1.349 reads the limit
// (/proc/sys/fs/inotify/max_user_watches) and its own use
// (/proc/self/fdinfo) so it never takes them all (D349-38). The cache
// takes at most an eighth of the limit (4096 at most, never under 64),
// and stops adding when the system refuses one.
const (
	maxUserWatchesFile = "/proc/sys/fs/inotify/max_user_watches"
	watchShare         = 8
	minWatches         = 64
)

// watchBudget is the most watches the cache takes under a system limit
// of limit watches per user (0: unknown).
func watchBudget(limit int) int {
	if limit <= 0 {
		return maxWatches
	}
	return min(maxWatches, max(minWatches, limit/watchShare))
}

func readMaxUserWatches() int {
	b, err := os.ReadFile(maxUserWatchesFile)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return n
}

// dirMask is every change of a folder's entries, of the files in it,
// and of the folder itself; fileMask every change of a file (through any
// of its names).
const (
	dirMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_CLOSE_WRITE |
		unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW
	fileMask = unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_CLOSE_WRITE | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_DONT_FOLLOW
)

// localFS are the file systems whose changes inotify reports, whoever
// makes them (a remote or FUSE file system changed from elsewhere does
// not report).
var localFS = map[int64]bool{
	0xEF53:     true, // ext2/3/4
	0x58465342: true, // xfs
	0x9123683E: true, // btrfs
	0x01021994: true, // tmpfs
	0x794C7630: true, // overlayfs
	0x2FC12FC1: true, // zfs
	0xF2F52010: true, // f2fs
	0x3153464A: true, // jfs
	0x52654973: true, // reiserfs
	0x4D44:     true, // msdos/vfat
	0x2011BAB0: true, // exfat
	0x5346544E: true, // ntfs
	0x7366746E: true, // ntfs3
	0x858458F6: true, // ramfs
	0x9660:     true, // isofs
	0x73717368: true, // squashfs
	0x62656572: true, // sysfs (rarely asked)
}

type inotify struct {
	mu    sync.Mutex
	fd    int
	byDir map[string]int32
	byWD  map[int32]string
	// alias: names of something watched under another name (not
	// cached; cleared when that watch goes away).
	alias map[string]bool
	buf   []byte
	// budget is watchBudget of the system's limit; full is set when the
	// system refused a watch for want of room (ENOSPC).
	budget int
	full   bool
}

func newWatcher() watcher {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil
	}
	return &inotify{fd: fd, byDir: map[string]int32{}, byWD: map[int32]string{}, alias: map[string]bool{}, buf: make([]byte, 64<<10),
		budget: watchBudget(readMaxUserWatches())}
}

func (w *inotify) add(dir string, isDir bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd < 0 {
		return false
	}
	if _, ok := w.byDir[dir]; ok {
		return true
	}
	if w.alias[dir] {
		return false
	}
	if w.full || len(w.byDir)+len(w.alias) >= w.budget {
		return false
	}
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil || !localFS[int64(st.Type)] {
		return false
	}
	mask := uint32(fileMask)
	if isDir {
		mask = dirMask
	}
	wd, err := unix.InotifyAddWatch(w.fd, dir, mask)
	if err != nil {
		if err == unix.ENOSPC {
			// The user's watches are used up: leave the rest to the
			// programs that need them (answers are read every time).
			w.full = true
		}
		return false
	}
	if old, ok := w.byWD[int32(wd)]; ok && old != dir {
		w.alias[dir] = true
		// The same folder or file under another name (a hard link, a
		// bind mount): one watch, reported under the first name, so
		// answers under this one are not cached.
		return false
	}
	w.byDir[dir] = int32(wd)
	w.byWD[int32(wd)] = dir
	return true
}

func (w *inotify) has(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.byDir[path]
	return ok
}

func (w *inotify) drain(f func(change)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd < 0 {
		return
	}
	for {
		n, err := unix.Read(w.fd, w.buf)
		if err != nil || n <= 0 {
			if err == unix.EINTR {
				continue
			}
			return // EAGAIN: nothing queued
		}
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&w.buf[off]))
			nameLen := int(ev.Len)
			name := ""
			if nameLen > 0 {
				raw := w.buf[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+nameLen]
				for i, b := range raw {
					if b == 0 {
						raw = raw[:i]
						break
					}
				}
				name = string(raw)
			}
			off += unix.SizeofInotifyEvent + nameLen
			switch {
			case ev.Mask&unix.IN_Q_OVERFLOW != 0:
				f(change{kind: changedAll})
			default:
				dir, ok := w.byWD[ev.Wd]
				if !ok {
					continue
				}
				if ev.Mask&(unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT) != 0 {
					// The folder or file went away or moved: its watch
					// no longer stands for its name (watched again
					// when asked about again), nor do those below it.
					w.unwatchLocked(dir)
					f(change{kind: changedGone, path: dir})
					continue
				}
				if ev.Mask&(unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO) != 0 {
					// Another thing may now stand under this name: the
					// watches of the old one (a folder moved away keeps
					// its watches, under its new name) no longer stand
					// for it, nor for anything below it.
					w.unwatchLocked(filepath.Join(dir, name))
					f(change{kind: changedEntry, path: dir, name: name})
					continue
				}
				if name == "" {
					f(change{kind: changedItself, path: dir})
					continue
				}
				f(change{kind: changedContent, path: dir, name: name})
			}
		}
	}
}

func (w *inotify) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd >= 0 {
		_ = unix.Close(w.fd)
		w.fd = -1
	}
}

// unwatchLocked removes the watches of path and of everything below it.
func (w *inotify) unwatchLocked(path string) {
	clear(w.alias)
	w.full = false // a watch given back: try again
	prefix := path + string(filepath.Separator)
	if path == string(filepath.Separator) {
		prefix = path
	}
	for d, wd := range w.byDir {
		if d != path && !strings.HasPrefix(d, prefix) {
			continue
		}
		delete(w.byDir, d)
		if w.byWD[wd] == d {
			delete(w.byWD, wd)
			_, _ = unix.InotifyRmWatch(w.fd, uint32(wd))
		}
	}
}
