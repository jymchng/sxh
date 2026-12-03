// Package fsperm keeps the daemon's state private to its user.
//
// The daemon's files are its trust boundary on a multi-user machine: the
// Unix socket grants control of the daemon, and the database, artifacts
// and logs hold conversations. This package creates directories with
// mode 0700 and files with mode 0600 whatever the process umask is,
// tightens what an older daemon created with wider modes, and reports
// directories the daemon cannot make private.
//
// It never changes the mode of a path owned by another user.
package fsperm

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

const (
	// DirMode is the mode of the daemon's directories.
	DirMode fs.FileMode = 0o700
	// FileMode is the mode of the daemon's files and of its socket.
	FileMode fs.FileMode = 0o600
)

// MkdirAll creates dir and its missing parents with mode 0700,
// independently of the umask. Directories that already exist are left as
// they are (see TightenDir).
func MkdirAll(dir string) error {
	dir = filepath.Clean(dir)
	if fi, err := os.Stat(dir); err == nil {
		if fi.IsDir() {
			return nil
		}
		return &fs.PathError{Op: "mkdir", Path: dir, Err: errors.New("not a directory")}
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := MkdirAll(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, DirMode); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil // created concurrently
		}
		return err
	}
	// A umask can only remove bits from 0700; restore them.
	return os.Chmod(dir, DirMode)
}

// TightenDir makes an existing directory private (0700) when the
// daemon's user owns it and others can access it. A directory owned by
// someone else is never changed; ok=false then reports that other users
// can write to it without the sticky bit, that is, that they can delete
// or replace the files in it. A missing path is ok.
func TightenDir(path string) (ok bool, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return true, err
	}
	if !fi.IsDir() {
		return true, nil
	}
	if isOwner(fi) {
		if fi.Mode().Perm()&0o077 == 0 {
			return true, nil
		}
		return true, os.Chmod(path, DirMode)
	}
	return !writableByOthers(fi), nil
}

// CheckDir reports whether a directory is safe to hold the daemon's
// files without changing it: false when users other than its owner can
// write to it and the sticky bit is not set, or when it is writable by
// others and owned by another user. A missing path is safe.
func CheckDir(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		return true
	}
	return !writableByOthers(fi)
}

// writableByOthers reports group or world write permission without the
// sticky bit (with it, as on /tmp, users cannot remove each other's
// files).
func writableByOthers(fi fs.FileInfo) bool {
	return fi.Mode().Perm()&0o022 != 0 && fi.Mode()&fs.ModeSticky == 0
}

// TightenFile makes an existing regular file private (0600) when the
// daemon's user owns it and others can access it. Missing files, files
// of other users and non-regular files are left alone.
func TightenFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !fi.Mode().IsRegular() || !isOwner(fi) || fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	return os.Chmod(path, FileMode)
}

// CreateFile makes sure a regular file exists at path with mode 0600
// when it is created here; an existing file is tightened like
// TightenFile. The content is not touched.
func CreateFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, FileMode)
	if err != nil {
		return err
	}
	_ = f.Close()
	return TightenFile(path)
}

// State names the daemon's directories for SecureState.
type State struct {
	// Private directories belong to the daemon alone (the data directory,
	// the artifacts directory): they are created 0700 and tightened.
	Private []string
	// Shared directories hold a daemon file (the socket, the database)
	// but may be a directory the user chose for other purposes too. They
	// are created 0700 when missing and tightened only when they lie
	// inside a private directory.
	Shared []string
}

// SecureState creates and tightens the daemon's directories and logs a
// WARN for each one that other users can write to and that the daemon
// did not make private (it is owned by another user, or it is a shared
// directory outside the data directory). Such a directory is not an
// error: the daemon's own files in it are still created private.
func SecureState(log *slog.Logger, st State) error {
	seen := map[string]bool{}
	private := make([]string, 0, len(st.Private))
	for _, dir := range st.Private {
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		private = append(private, dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if err := MkdirAll(dir); err != nil {
			return err
		}
		ok, err := TightenDir(dir)
		if err != nil {
			warn(log, "cannot make the directory private", dir, err)
		} else if !ok {
			warnWritable(log, dir, "it is owned by another user, so the daemon does not change its mode")
		}
	}
	for _, dir := range st.Shared {
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if err := MkdirAll(dir); err != nil {
			return err
		}
		if within(dir, private) {
			if ok, err := TightenDir(dir); err != nil {
				warn(log, "cannot make the directory private", dir, err)
			} else if !ok {
				warnWritable(log, dir, "it is owned by another user, so the daemon does not change its mode")
			}
			continue
		}
		if !CheckDir(dir) {
			warnWritable(log, dir, "it is outside data_dir, so the daemon does not change its mode")
		}
	}
	return nil
}

func within(dir string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(root, dir)
		if err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

func warn(log *slog.Logger, msg, path string, err error) {
	if log != nil {
		log.Warn("state directory: "+msg, "path", path, "err", err)
	}
}

func warnWritable(log *slog.Logger, path, why string) {
	if log == nil {
		return
	}
	log.Warn("STATE DIRECTORY IS WRITABLE BY OTHER USERS: they can delete or replace the daemon's socket and database in it "+
		"(impersonate the daemon to its clients, destroy conversations); "+why,
		"path", path, "fix", "use a directory owned by the daemon's user with mode 0700")
}

// isOwner is ownedByUs; tests replace it to stand in for another user.
var isOwner = ownedByUs
