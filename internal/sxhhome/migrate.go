package sxhhome

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/sxh-io/sxh/internal/lockfile"
)

// Versions of sxh before the ~/.sxh layout kept their files in three
// directories:
//
//	$XDG_CONFIG_HOME/sxh (~/.config/sxh)        settings, extensions, tui.json
//	$XDG_STATE_HOME/sxh  (~/.local/state/sxh)   prompt history, drafts
//	~/.local/share/sxh                          the daemon's data
//
// The first start of this version moves them into ~/.sxh. Nothing is
// deleted and nothing is overwritten: an entry moves only when ~/.sxh
// has no entry of that name (directories are merged entry by entry), and
// an entry that cannot move stays where it was and is reported. When a
// legacy directory ends up empty it is replaced by a symbolic link to
// ~/.sxh, so every path recorded before the move (in the database, in a
// git worktree, in a script) still resolves. The move is idempotent: a
// legacy directory that is missing or already a link is skipped.

// Legacy names the directories of earlier versions.
type Legacy struct {
	// ConfigDirs held settings.json, config.json, tui.json, agents/, ...
	ConfigDirs []string
	// StateDir held history.jsonl, tui/, crash and feedback files.
	StateDir string
	// DataDir held the daemon's database and files.
	DataDir string
}

// DefaultLegacy resolves the legacy directories of the current user the
// way the earlier versions did.
func DefaultLegacy() Legacy {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return Legacy{}
	}
	var lg Legacy
	add := func(d string) {
		if d == "" || !filepath.IsAbs(d) {
			return
		}
		d = filepath.Join(d, "sxh")
		for _, have := range lg.ConfigDirs {
			if have == d {
				return
			}
		}
		lg.ConfigDirs = append(lg.ConfigDirs, d)
	}
	add(os.Getenv("XDG_CONFIG_HOME"))
	add(filepath.Join(home, ".config"))
	if d, err := os.UserConfigDir(); err == nil {
		add(d) // ~/Library/Application Support on macOS
	}
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" || !filepath.IsAbs(state) {
		state = filepath.Join(home, ".local", "state")
	}
	lg.StateDir = filepath.Join(state, "sxh")
	lg.DataDir = filepath.Join(home, ".local", "share", "sxh")
	return lg
}

// MigrateReport lists what a migration did.
type MigrateReport struct {
	// Moved are the entries now in the new directory ("from -> to").
	Moved []string
	// Kept are legacy entries left in place because the new directory
	// already has an entry of that name.
	Kept []string
	// Linked are legacy directories replaced by a link to the new one.
	Linked []string
}

// Empty reports that the migration had nothing to do.
func (r MigrateReport) Empty() bool {
	return len(r.Moved) == 0 && len(r.Kept) == 0 && len(r.Linked) == 0
}

// Lines renders the report for a log or the terminal.
func (r MigrateReport) Lines() []string {
	var out []string
	for _, m := range r.Moved {
		out = append(out, "moved "+m)
	}
	for _, k := range r.Kept {
		out = append(out, "kept "+k+" (the new directory has its own)")
	}
	for _, l := range r.Linked {
		out = append(out, "linked "+l)
	}
	return out
}

func (r *MigrateReport) merge(o MigrateReport) {
	r.Moved = append(r.Moved, o.Moved...)
	r.Kept = append(r.Kept, o.Kept...)
	r.Linked = append(r.Linked, o.Linked...)
}

// ErrLegacyDaemon reports that a daemon of an earlier version still
// holds the legacy data directory; PID is its process.
type ErrLegacyDaemon struct {
	Dir string
	PID int
}

func (e *ErrLegacyDaemon) Error() string {
	if e.PID > 0 {
		return fmt.Sprintf("an sxh-daemon of an earlier version (pid %d) is still running on %s", e.PID, e.Dir)
	}
	return "an sxh-daemon of an earlier version is still running on " + e.Dir
}

// stateRenames maps entries of the legacy state directory to their new
// names. Entries not listed keep their name.
func stateTarget(name string) string {
	switch {
	case strings.HasPrefix(name, "crash-") && strings.HasSuffix(name, ".log"):
		return filepath.Join(DebugDir, name)
	case strings.HasPrefix(name, "feedback-") && strings.HasSuffix(name, ".json"):
		return filepath.Join(FeedbackDir, name)
	}
	return name
}

// dataTarget maps entries of the legacy data directory to their new
// names; "" skips an entry.
func dataTarget(name string) string {
	switch {
	case name == "sxh-daemon.log":
		// Not daemon.log: whoever starts the new daemon has opened that
		// file already, and the old log must not be lost to a conflict.
		return filepath.Join(DebugDir, name)
	case name == "sxh.db.lock", name == "sxh.sock", name == "sxh.pid", name == "run":
		return "" // of the stopped daemon; recreated
	}
	return name
}

// usable reports whether dir is a legacy directory to migrate into home:
// an existing real directory that is neither home nor around it.
func usable(dir, home string) bool {
	if dir == "" || home == "" {
		return false
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() { // missing, or a link left by an earlier run
		return false
	}
	dir, home = filepath.Clean(dir), filepath.Clean(home)
	if dir == home || strings.HasPrefix(home+string(filepath.Separator), dir+string(filepath.Separator)) ||
		strings.HasPrefix(dir+string(filepath.Separator), home+string(filepath.Separator)) {
		return false
	}
	if rd, err := filepath.EvalSymlinks(dir); err == nil {
		if rh, err := filepath.EvalSymlinks(home); err == nil && rd == rh {
			return false
		}
	}
	return true
}

// MigrateUser moves the legacy configuration and state directories into
// home (the terminal client and the daemon both call it at start). It
// is safe to call concurrently: a lock in home serializes it.
func MigrateUser(home string, lg Legacy) (MigrateReport, error) {
	var rep MigrateReport
	var todo []string
	for _, d := range lg.ConfigDirs {
		if usable(d, home) {
			todo = append(todo, d)
		}
	}
	state := usable(lg.StateDir, home)
	if len(todo) == 0 && !state {
		return rep, nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return rep, err
	}
	lock, err := acquireWait(filepath.Join(home, ".migrate.lock"), 30e9)
	if err != nil {
		return rep, err
	}
	defer func() { _ = lock.Release() }()

	var firstErr error
	for _, d := range todo {
		if !usable(d, home) { // another process migrated it meanwhile
			continue
		}
		r, err := moveTree(d, home, func(name string) string { return name })
		rep.merge(r)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		linkBack(d, home, &rep)
	}
	if state && usable(lg.StateDir, home) {
		// The history of an earlier version becomes Claude Code's shape.
		if err := migrateHistory(filepath.Join(lg.StateDir, HistoryFile), filepath.Join(home, HistoryFile), &rep); err != nil && firstErr == nil {
			firstErr = err
		}
		r, err := moveTree(lg.StateDir, home, stateTarget)
		rep.merge(r)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		linkBack(lg.StateDir, home, &rep)
	}
	return rep, firstErr
}

// MigrateData moves the legacy data directory of the daemon into home.
// Only the daemon calls it, before it opens its database. It takes the
// legacy daemon's lock for the duration: when a daemon of an earlier
// version is still running, it returns *ErrLegacyDaemon and moves
// nothing.
func MigrateData(home, legacy string) (MigrateReport, error) {
	var rep MigrateReport
	if !usable(legacy, home) {
		return rep, nil
	}
	if _, err := os.Stat(filepath.Join(home, "sxh.db")); err == nil {
		// Both have a database: this one is in use, the legacy one is
		// the user's to merge or remove.
		rep.Kept = append(rep.Kept, legacy)
		return rep, nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return rep, err
	}
	mlock, err := acquireWait(filepath.Join(home, ".migrate.lock"), 30e9)
	if err != nil {
		return rep, err
	}
	defer func() { _ = mlock.Release() }()
	if !usable(legacy, home) {
		return rep, nil
	}
	lockPath := filepath.Join(legacy, "sxh.db.lock")
	lock, err := lockfile.Acquire(lockPath)
	if err != nil {
		if errors.Is(err, lockfile.ErrLocked) {
			return rep, &ErrLegacyDaemon{Dir: legacy, PID: lockfile.HolderPID(lockPath)}
		}
		return rep, err
	}
	rep, err = moveTree(legacy, home, dataTarget)
	_ = lock.Release()
	if err != nil {
		return rep, err
	}
	for _, name := range []string{"sxh.db.lock", "sxh.sock", "sxh.pid"} {
		_ = os.Remove(filepath.Join(legacy, name))
	}
	_ = os.RemoveAll(filepath.Join(legacy, "run"))
	linkBack(legacy, home, &rep)
	return rep, nil
}

// migrateHistory converts the legacy history file and puts it before
// the lines the new file already has.
func migrateHistory(from, to string, rep *MigrateReport) error {
	old, err := os.ReadFile(from)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	cur, err := os.ReadFile(to)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := WriteFileAtomic(to, append(ConvertHistory(old), cur...), 0o600); err != nil {
		return err
	}
	if err := os.Remove(from); err != nil {
		return err
	}
	rep.Moved = append(rep.Moved, from+" -> "+to)
	return nil
}

// moveTree moves the entries of src into dst. target maps an entry name
// of src to its path below dst ("" leaves the entry alone). An entry
// whose target exists is merged when both are directories and kept in
// src otherwise.
func moveTree(src, dst string, target func(string) string) (MigrateReport, error) {
	var rep MigrateReport
	ents, err := os.ReadDir(src)
	if err != nil {
		return rep, err
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	var firstErr error
	for _, e := range ents {
		rel := target(e.Name())
		if rel == "" {
			continue
		}
		from, to := filepath.Join(src, e.Name()), filepath.Join(dst, rel)
		if err := moveEntry(from, to, &rep); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return rep, firstErr
}

func moveEntry(from, to string, rep *MigrateReport) error {
	tfi, terr := os.Lstat(to)
	if terr == nil {
		ffi, err := os.Lstat(from)
		if err != nil {
			return err
		}
		if ffi.IsDir() && tfi.IsDir() {
			r, err := moveTree(from, to, func(name string) string { return name })
			rep.merge(r)
			if err == nil {
				_ = os.Remove(from) // only when it is empty now
			}
			return err
		}
		rep.Kept = append(rep.Kept, from)
		return nil
	}
	if !errors.Is(terr, fs.ErrNotExist) {
		return terr
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	err := os.Rename(from, to)
	if err != nil && errors.Is(err, syscall.EXDEV) {
		// Another file system: copy, check, then remove the original.
		if err = copyTree(from, to); err == nil {
			err = os.RemoveAll(from)
		} else {
			_ = os.RemoveAll(to)
		}
	}
	if err != nil {
		return fmt.Errorf("move %s to %s: %w", from, to, err)
	}
	rep.Moved = append(rep.Moved, from+" -> "+to)
	return nil
}

// copyTree copies a file, link or directory tree with its modes.
func copyTree(from, to string) error {
	return filepath.Walk(from, func(path string, fi fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		switch {
		case fi.IsDir():
			return os.MkdirAll(dst, fi.Mode().Perm()|0o700)
		case fi.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, dst)
		case fi.Mode().IsRegular():
			return copyFile(path, dst, fi)
		}
		return nil // sockets and the like are not state
	})
}

func copyFile(from, to string, fi fs.FileInfo) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != fi.Size() {
		err = fmt.Errorf("copied %d of %d bytes", n, fi.Size())
	}
	if err == nil {
		err = os.Chtimes(to, fi.ModTime(), fi.ModTime())
	}
	return err
}

// linkBack replaces an emptied legacy directory by a link to home, so
// the paths recorded before the move still resolve. A directory that
// still has entries (kept ones) stays as it is.
func linkBack(legacy, home string, rep *MigrateReport) {
	ents, err := os.ReadDir(legacy)
	if err != nil || len(ents) > 0 {
		return
	}
	if err := os.Remove(legacy); err != nil {
		return
	}
	if err := os.Symlink(home, legacy); err != nil {
		_ = os.Mkdir(legacy, 0o700)
		return
	}
	rep.Linked = append(rep.Linked, legacy+" -> "+home)
}

// EnvNoMigrate turns the automatic move off ("1").
const EnvNoMigrate = "SXH_NO_MIGRATE"

// EnvMigrate lets a source build move the files ("1"); see Build.
const EnvMigrate = "SXH_MIGRATE"

// Build says how this program was built: "release" in a published build
// (the release workflow sets it with -ldflags -X), "source" in every
// other one (go build, go run, make build, a binary a test builds).
//
// Only a release build moves the files of earlier versions on its own.
// A source build never does: a binary built in a checkout and started
// with the developer's own HOME (by a test that forgot to set one, by a
// script, by hand) would otherwise move the developer's real
// directories. That happened on 2026-12-07: a test ran the built `sxh
// -h` with the environment of `go test`, and the owner's ~/.config/sxh
// and ~/.local/state/sxh moved into ~/.sxh.
var Build = "source"

// autoMode is what the automatic move does in this process.
type autoMode int

const (
	autoOff  autoMode = iota // nothing moves, nothing is said
	autoRun                  // the files move
	autoHeld                 // a source build: nothing moves, and legacy files stop the start
)

// autoModeOf decides the automatic move. It is off when another
// directory is in use (an overridden one is the user's own
// arrangement), when it is turned off, and in a Go test (a test never
// touches the developer's real directories). Otherwise it runs in a
// release build, and in a source build only when EnvMigrate asks for it.
func autoModeOf(build string, inTest, overridden bool, getenv func(string) string) autoMode {
	switch {
	case overridden, getenv(EnvNoMigrate) == "1", inTest:
		return autoOff
	case build == "release", getenv(EnvMigrate) == "1":
		return autoRun
	}
	return autoHeld
}

func currentAutoMode() autoMode {
	if Dir() == "" {
		return autoOff
	}
	return autoModeOf(Build, testing.Testing(), Overridden(), os.Getenv)
}

// ErrSourceBuild reports that a source build found files of earlier
// versions and did not move them. The program must not go on: it would
// start a second, empty set of files beside the user's.
type ErrSourceBuild struct {
	Home string   // the directory the files would move into
	Dirs []string // the legacy directories found
}

func (e *ErrSourceBuild) Error() string {
	return fmt.Sprintf("this sxh is a source build, and a source build does not move the files of earlier versions (%s) into %s on its own. "+
		"Set %s=1 to move them now, %s=1 to leave them where they are and use %s as it is, or %s (or HOME) to work in another directory",
		strings.Join(e.Dirs, ", "), e.Home, EnvMigrate, EnvNoMigrate, e.Home, EnvDir)
}

// PendingUser lists the legacy configuration and state directories that
// MigrateUser would move into home.
func PendingUser(home string, lg Legacy) []string {
	var out []string
	for _, d := range lg.ConfigDirs {
		if usable(d, home) {
			out = append(out, d)
		}
	}
	if usable(lg.StateDir, home) {
		out = append(out, lg.StateDir)
	}
	return out
}

// AutoMigrateUser runs MigrateUser for the current user when the
// automatic move applies. In a source build it moves nothing and
// returns *ErrSourceBuild when there is something to move.
func AutoMigrateUser() (MigrateReport, error) {
	return autoMigrateUser(currentAutoMode(), Dir(), DefaultLegacy())
}

func autoMigrateUser(mode autoMode, home string, lg Legacy) (MigrateReport, error) {
	switch mode {
	case autoRun:
		return MigrateUser(home, lg)
	case autoHeld:
		if dirs := PendingUser(home, lg); len(dirs) > 0 {
			return MigrateReport{}, &ErrSourceBuild{Home: home, Dirs: dirs}
		}
	}
	return MigrateReport{}, nil
}

// AutoMigrateData runs MigrateData for the current user when the
// automatic move applies and dataDir, the daemon's data directory, is
// the default one. In a source build it moves nothing (and stops no
// daemon of an earlier version) and returns *ErrSourceBuild when there
// is something to move.
func AutoMigrateData(dataDir string) (MigrateReport, error) {
	return autoMigrateData(currentAutoMode(), Dir(), dataDir, DefaultLegacy().DataDir)
}

func autoMigrateData(mode autoMode, home, dataDir, legacy string) (MigrateReport, error) {
	if mode == autoOff || home == "" || filepath.Clean(dataDir) != filepath.Clean(home) {
		return MigrateReport{}, nil
	}
	if mode == autoHeld {
		if usable(legacy, home) {
			if _, err := os.Stat(filepath.Join(home, "sxh.db")); err != nil {
				return MigrateReport{}, &ErrSourceBuild{Home: home, Dirs: []string{legacy}}
			}
		}
		return MigrateReport{}, nil
	}
	return MigrateData(home, legacy)
}
