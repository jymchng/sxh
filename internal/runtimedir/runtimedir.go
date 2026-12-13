// Package runtimedir decides where the daemon's Unix socket lives.
//
// Sockets are kept apart from persistent data, in a runtime directory
// that is verified before use (ARCH-12, ARCH-13; the Claude Code study is
// docs/cc-parity/research/runtime-dirs.md). The candidates, in order:
//
//  1. $SXH_RUNTIME_DIR/<id>
//  2. $XDG_RUNTIME_DIR/sxh/<id>
//  3. <os.TempDir()>/sxh-<uid>/<id> (on Termux, TERMUX_VERSION and
//     PREFIX set: <$PREFIX/tmp>/sxh-<uid>/<id>)
//  4. <data_dir>/run
//
// <id> is 8 hex digits of the SHA-256 of the data directory's path, so
// daemons on different data directories never share a socket (Claude
// Code does the same with its config directory).
//
// A candidate is used only when it is a real directory (not a symlink)
// owned by the current user with mode 0700, under ancestors that belong
// to the user or to root and that other users cannot write (unless
// sticky, as /tmp). A candidate that fails is never used: the refusal
// says which path failed, who owns it, its mode and how to fix it, and
// the next candidate is tried.
//
// The daemon, the CLI and the TUI all call this package, so they agree on
// the default socket path. An explicit socket path (socket.path,
// SXH_SOCKET_PATH, --socket) bypasses it.
package runtimedir

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Sources of a runtime directory.
const (
	SourceEnv      = "SXH_RUNTIME_DIR"
	SourceXDG      = "XDG_RUNTIME_DIR"
	SourceTemp     = "tmp"
	SourceDataDir  = "data_dir"
	SourceExplicit = "explicit" // socket path set by the user; nothing was resolved
)

// SocketName is the daemon's socket file name.
const SocketName = "sxh.sock"

// maxSocketPath is the longest socket path used: sun_path holds 104 bytes
// on macOS and 108 on Linux, including the terminating NUL.
const maxSocketPath = 103

// Refusal kinds.
const (
	KindForeignOwner = "foreign_owner"  // the directory belongs to another user
	KindLeafShape    = "leaf_shape"     // the directory is a symlink or a file
	KindDirRule      = "directory_rule" // an ancestor is shared or owned by a third user
	KindNotDirectory = "not_directory"  // an ancestor is not a directory
	KindSymlinkLoop  = "symlink_loop"
	KindRaced        = "raced"      // a level appeared while being created and is not ours
	KindPermission   = "permission" // the directory cannot be reached, created or tightened
	KindTooLong      = "too_long"   // the socket path would not fit a Unix socket address
	KindRelative     = "relative"   // the directory is not an absolute path
	// KindDanglingLink: an ancestor is a symlink whose target does not
	// exist (Claude Code's dangling_link).
	KindDanglingLink = "dangling_link"
	// KindUIDCollapse: the process runs in a user namespace without a
	// uid mapping, so ownership cannot be verified (Claude Code's
	// uid_collapse).
	KindUIDCollapse = "uid_collapse"
)

// Options are the inputs of Resolve. The zero value of every field but
// DataDir means "ask the operating system".
type Options struct {
	// DataDir is the daemon's data directory. Each data directory gets
	// its own subfolder of the runtime directory, so two daemons of one
	// user never share a socket path; the last candidate is
	// <DataDir>/run.
	DataDir string
	// Getenv replaces os.Getenv.
	Getenv func(string) string
	// TempDir replaces os.TempDir().
	TempDir string
}

// Candidate is one place the runtime directory may be.
type Candidate struct {
	// Dir is the directory the socket would be in.
	Dir string
	// Source names where Dir comes from (Source*).
	Source string
}

// Refusal explains why a candidate was not used.
type Refusal struct {
	Dir    string // the candidate
	Source string
	Kind   string // Kind*
	// Path is the component that failed (Dir itself or an ancestor); UID,
	// GID and Mode describe it when Known.
	Path     string
	UID, GID int
	Mode     fs.FileMode
	Known    bool
	// OwnerRefused: a directory_rule refusal caused by the owner rather
	// than by the mode.
	OwnerRefused bool
	Err          error
}

// Result is the outcome of Resolve.
type Result struct {
	// Dir is the verified runtime directory, "" when every candidate was
	// refused.
	Dir    string
	Source string
	// Socket is the default socket path in Dir.
	Socket string
	// Refused lists the candidates tried before Dir, in order.
	Refused []Refusal
}

// ErrNoRuntimeDir reports that every candidate was refused.
var ErrNoRuntimeDir = errors.New("no usable runtime directory")

// Candidates lists the runtime directories in the order they are tried.
func Candidates(o Options) []Candidate {
	getenv := o.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	tmp := o.TempDir
	if tmp == "" {
		tmp = os.TempDir()
		// Termux has no /tmp: its temporary folder is $PREFIX/tmp
		// (Claude Code 2.1.337 `r3e`, `T2l`: TERMUX_VERSION and PREFIX).
		if getenv("TERMUX_VERSION") != "" && getenv("PREFIX") != "" {
			tmp = filepath.Join(getenv("PREFIX"), "tmp")
		}
	}
	sub := instanceDir(o)
	var out []Candidate
	add := func(base, source string) {
		out = append(out, Candidate{Dir: filepath.Join(base, sub), Source: source})
	}
	if v := getenv("SXH_RUNTIME_DIR"); v != "" {
		add(v, SourceEnv)
	}
	if v := getenv("XDG_RUNTIME_DIR"); v != "" {
		add(filepath.Join(v, "sxh"), SourceXDG)
	}
	if uid := sys.uid(); uid >= 0 {
		add(filepath.Join(tmp, fmt.Sprintf("sxh-%d", uid)), SourceTemp)
	}
	if o.DataDir != "" {
		// Already specific to the data directory: no subfolder.
		out = append(out, Candidate{Dir: filepath.Join(o.DataDir, "run"), Source: SourceDataDir})
	}
	return out
}

// instanceDir is the subfolder of the daemon of one data directory: 8
// hex digits of the hash of its path.
func instanceDir(o Options) string {
	if o.DataDir == "" {
		return ""
	}
	dir := filepath.Clean(o.DataDir)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:4])
}

// Resolve returns the first candidate that passes Vet, creating it when
// missing. The error is ErrNoRuntimeDir (with every refusal in Result)
// when none does.
func Resolve(o Options) (Result, error) {
	var res Result
	for _, c := range Candidates(o) {
		socket := filepath.Join(c.Dir, SocketName)
		var ref *Refusal
		if len(socket) > maxSocketPath {
			ref = &Refusal{Kind: KindTooLong, Path: socket}
		} else {
			ref = Vet(c.Dir)
		}
		if ref == nil {
			res.Dir, res.Source, res.Socket = c.Dir, c.Source, socket
			return res, nil
		}
		ref.Dir, ref.Source = c.Dir, c.Source
		res.Refused = append(res.Refused, *ref)
	}
	return res, fmt.Errorf("%w: %s", ErrNoRuntimeDir, joinRefusals(res.Refused))
}

func joinRefusals(refs []Refusal) string {
	parts := make([]string, 0, len(refs))
	for _, r := range refs {
		parts = append(parts, r.Message())
	}
	return strings.Join(parts, "; ")
}

// Vet creates dir (mode 0700) when it is missing and verifies that a
// socket in it cannot be reached or replaced by another user. It returns
// nil when dir is safe to use.
//
// The directory itself must be a real directory owned by the current
// user; a wider mode is tightened to 0700. Every ancestor must be a
// directory owned by the user or root, without group or world write
// permission unless the sticky bit is set; a symlink among the ancestors
// must belong to the user or root, and what it points to is checked the
// same way.
func Vet(dir string) *Refusal {
	if !filepath.IsAbs(dir) {
		return &Refusal{Kind: KindRelative, Path: dir}
	}
	if sys.collapsed() {
		return &Refusal{Kind: KindUIDCollapse, Path: dir}
	}
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	if ref := vetChain(parent, 0); ref != nil {
		return ref
	}
	// Create the missing levels, each 0700. A level that appears in the
	// meantime must be a directory of ours.
	var missing []string
	for p := parent; ; p = filepath.Dir(p) {
		if _, err := sys.lstat(p); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return errRefusal(p, err)
		}
		missing = append([]string{p}, missing...)
		if filepath.Dir(p) == p {
			break
		}
	}
	for _, p := range append(missing, dir) {
		err := sys.mkdir(p, 0o700)
		if err == nil || errors.Is(err, fs.ErrExist) {
			continue
		}
		return errRefusal(p, err)
	}
	for _, p := range missing {
		st, err := sys.lstat(p)
		if err != nil {
			return errRefusal(p, err)
		}
		if !st.Mode.IsDir() || !ours(st) {
			return described(KindRaced, p, st)
		}
	}
	st, err := sys.lstat(dir)
	if err != nil {
		return errRefusal(dir, err)
	}
	switch {
	case st.Mode&fs.ModeSymlink != 0, !st.Mode.IsDir():
		return described(KindLeafShape, dir, st)
	case !ours(st):
		return described(KindForeignOwner, dir, st)
	}
	if st.Mode.Perm() != 0o700 {
		if err := sys.chmod(dir, 0o700); err != nil {
			return errRefusal(dir, err)
		}
	}
	return nil
}

// maxLinks bounds the symlinks followed among the ancestors.
const maxLinks = 16

// vetChain checks start and every ancestor of it that exists.
func vetChain(start string, depth int) *Refusal {
	if depth > maxLinks {
		return &Refusal{Kind: KindSymlinkLoop, Path: start}
	}
	for p := start; ; p = filepath.Dir(p) {
		st, err := sys.lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// Created later, by us.
		case err != nil:
			return errRefusal(p, err)
		case st.Mode&fs.ModeSymlink != 0:
			if !oursOrRoot(st) {
				return described(KindForeignOwner, p, st)
			}
			target, err := sys.readlink(p)
			if err != nil {
				return errRefusal(p, err)
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(p), target)
			}
			if _, err := sys.lstat(filepath.Clean(target)); errors.Is(err, fs.ErrNotExist) {
				ref := described(KindDanglingLink, p, st)
				return ref
			}
			if ref := vetChain(filepath.Clean(target), depth+1); ref != nil {
				return ref
			}
		case !st.Mode.IsDir():
			return described(KindNotDirectory, p, st)
		default:
			if !oursOrRoot(st) {
				ref := described(KindDirRule, p, st)
				ref.OwnerRefused = true
				return ref
			}
			if !privateOrSticky(st) {
				return described(KindDirRule, p, st)
			}
		}
		if filepath.Dir(p) == p || p == termuxRoot() {
			return nil
		}
	}
}

// termuxEnv reads the environment for termuxRoot (tests replace it).
var termuxEnv = os.Getenv

// termuxRoot is where the ancestor check stops on Termux: the app's
// own folder, two levels above $PREFIX (/data/data/com.termux for
// /data/data/com.termux/files/usr). The folders above it belong to
// Android and to no user of the device, and an app cannot inspect
// them (Claude Code 2.1.337: the sockets-directory chain stops there
// when TERMUX_VERSION and PREFIX are set). "" elsewhere.
func termuxRoot() string {
	prefix := termuxEnv("PREFIX")
	if termuxEnv("TERMUX_VERSION") == "" || prefix == "" || !filepath.IsAbs(prefix) {
		return ""
	}
	return filepath.Dir(filepath.Dir(filepath.Clean(prefix)))
}

// privateOrSticky reports whether other users cannot create or replace
// entries in a directory: sticky, or neither group- nor world-writable.
// A group-writable directory passes when it is ours and its group is the
// user's own private group (the common umask 002 layout).
func privateOrSticky(st stat) bool {
	if st.Mode&fs.ModeSticky != 0 {
		return true
	}
	perm := st.Mode.Perm()
	if perm&0o002 != 0 {
		return false
	}
	if perm&0o020 != 0 {
		uid, gid := sys.uid(), sys.gid()
		return ours(st) && st.GID == gid && gid == uid
	}
	return true
}

// ours reports that the current user owns the file. Where ownership is
// unknown (non-unix platforms) everything counts as ours.
func ours(st stat) bool {
	uid := sys.uid()
	return uid < 0 || st.UID == uid
}

func oursOrRoot(st stat) bool { return ours(st) || st.UID == 0 }

func described(kind, path string, st stat) *Refusal {
	return &Refusal{Kind: kind, Path: path, UID: st.UID, GID: st.GID, Mode: st.Mode, Known: true}
}

func errRefusal(path string, err error) *Refusal {
	kind := KindPermission
	switch {
	case errors.Is(err, syscall.ENOTDIR):
		kind = KindNotDirectory
	case errors.Is(err, syscall.ELOOP):
		kind = KindSymlinkLoop
	}
	ref := &Refusal{Kind: kind, Path: path, Err: err}
	// Say who owns what stopped us, when that can be read.
	for p := path; ; p = filepath.Dir(p) {
		if st, serr := sys.lstat(p); serr == nil {
			if p == path || !ours(st) {
				ref.Path, ref.UID, ref.GID, ref.Mode, ref.Known = p, st.UID, st.GID, st.Mode, true
			}
			break
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return ref
}

// remedy is the advice every refusal ends with.
const remedy = "use a private directory (SXH_RUNTIME_DIR / XDG_RUNTIME_DIR), or pass --socket"

// Message is the one-line explanation of a refusal: the path that failed,
// its owner and mode, and what to do about it.
func (r Refusal) Message() string {
	path := quote(r.Path)
	who := ""
	if r.Known {
		who = fmt.Sprintf(" (owner %d:%d, mode %04o)", r.UID, r.GID, modeBits(r.Mode))
	}
	switch r.Kind {
	case KindForeignOwner:
		return path + " is owned by another user" + who + " — " + remedy
	case KindLeafShape:
		what := "is not a directory"
		if r.Mode&fs.ModeSymlink != 0 {
			what = "is a symlink, not a directory"
		}
		return path + " " + what + who + " — remove it or " + remedy
	case KindNotDirectory:
		return path + " is not a directory" + who + " — remove it or " + remedy
	case KindDirRule:
		perm := r.Mode.Perm()
		switch {
		case r.OwnerRefused:
			return path + " is not owned by you or root" + who + " — " + remedy
		case perm&0o002 != 0:
			return path + " is world-writable without the sticky bit" + who + " — chmod o-w it (or chmod +t), or " + remedy
		default:
			return path + " is group-writable without the sticky bit" + who + " — chmod g-w it, or " + remedy
		}
	case KindSymlinkLoop:
		return path + " runs through a symlink loop — " + remedy
	case KindRaced:
		return path + " appeared while being created and is not your directory" + who + " — " + remedy
	case KindTooLong:
		return fmt.Sprintf("%s is too long for a Unix socket (%d bytes, max %d) — use a shorter SXH_RUNTIME_DIR, or pass --socket", path, len(r.Path), maxSocketPath)
	case KindRelative:
		return path + " is not an absolute path — set SXH_RUNTIME_DIR to an absolute path, or pass --socket"
	case KindDanglingLink:
		return path + " is a symlink whose target does not exist" + who + " — create the target (0700) or repoint the link, or " + remedy
	case KindUIDCollapse:
		return "this process runs in a user namespace without a uid mapping (its own uid reads as the kernel overflow uid), so file ownership cannot be verified — start it with a uid map (e.g. `unshare -Ur` / `--map-current-user`), or pass --socket"
	}
	why := "cannot be used"
	if r.Known && !ours(stat{UID: r.UID}) {
		// The usual case: XDG_RUNTIME_DIR names another user's directory.
		why = "belongs to another user and cannot be used"
	}
	if r.Err != nil {
		why += ": " + errText(r.Err)
	}
	return path + " " + why + who + " — " + remedy
}

// errText is the cause of a path error without the path (Message names
// it already).
func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Op + ": " + pe.Err.Error()
	}
	return err.Error()
}

// modeBits are the permission, setuid, setgid and sticky bits the way
// ls and chmod number them.
func modeBits(m fs.FileMode) uint32 {
	bits := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return bits
}

// quote puts a path in single quotes, replacing characters that could
// confuse a terminal or a reader by "?".
func quote(p string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			strings.ContainsRune("._/ ~+=:@,#%-", r):
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// stat is what the checks need to know about a path.
type stat struct {
	Mode     fs.FileMode
	UID, GID int
}

// sys is the operating system as the checks see it; tests replace parts
// of it to stand in for other users.
var sys = struct {
	lstat    func(string) (stat, error)
	readlink func(string) (string, error)
	mkdir    func(string, fs.FileMode) error
	chmod    func(string, fs.FileMode) error
	uid, gid func() int
	// collapsed reports a user namespace without a uid mapping.
	collapsed func() bool
}{
	collapsed: uidCollapsed,
	lstat:     osLstat,
	readlink:  os.Readlink,
	mkdir:     os.Mkdir,
	chmod:     os.Chmod,
	uid:       osUID,
	gid:       osGID,
}

func osLstat(path string) (stat, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return stat{}, err
	}
	uid, gid := owner(fi)
	return stat{Mode: fi.Mode(), UID: uid, GID: gid}, nil
}
