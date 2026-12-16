package facts

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// maxWatches bounds the folders watched; past it the cache stops adding
// (answers needing another folder are read every time).
const maxWatches = 4096

// inotifyMask is every change of a folder's entries, of the files in
// it, and of the folder itself.
const inotifyMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_CLOSE_WRITE |
	unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW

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
	buf   []byte
}

func newWatcher() watcher {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil
	}
	return &inotify{fd: fd, byDir: map[string]int32{}, byWD: map[int32]string{}, buf: make([]byte, 64<<10)}
}

func (w *inotify) add(dir string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd < 0 {
		return false
	}
	if _, ok := w.byDir[dir]; ok {
		return true
	}
	if len(w.byDir) >= maxWatches {
		return false
	}
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil || !localFS[int64(st.Type)] {
		return false
	}
	wd, err := unix.InotifyAddWatch(w.fd, dir, inotifyMask)
	if err != nil {
		return false
	}
	if old, ok := w.byWD[int32(wd)]; ok && old != dir {
		// The same folder under another name (a link resolved
		// elsewhere): one watch, reported under the first name.
		w.byDir[dir] = int32(wd)
		return false
	}
	w.byDir[dir] = int32(wd)
	w.byWD[int32(wd)] = dir
	return true
}

func (w *inotify) drain(f func(dir, name string, all bool)) {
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
				f("", "", true)
			default:
				dir, ok := w.byWD[ev.Wd]
				if !ok {
					continue
				}
				if ev.Mask&(unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT) != 0 {
					if ev.Mask&unix.IN_IGNORED != 0 {
						// The watch is gone (folder removed): watched
						// again when asked about again.
						delete(w.byWD, ev.Wd)
						for d, wd := range w.byDir {
							if wd == ev.Wd {
								delete(w.byDir, d)
							}
						}
					}
					f(dir, "", false)
					continue
				}
				f(dir, name, false)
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
