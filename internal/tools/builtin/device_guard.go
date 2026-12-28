package builtin

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Claude Code's device guard (bundle 2.1.337 `Pf`, `Byt`; live 2.1.358):
// Read and Grep refuse a path that names a device or a process file,
// before any permission question, with
// "Cannot read '<path>': this path names a device or process file that
// this tool does not read." (/dev/zero would never end, /proc/N/environ
// holds another program's secrets).

var (
	deviceFiles = map[string]bool{
		"/dev/zero": true, "/dev/random": true, "/dev/urandom": true, "/dev/full": true, "/dev/hwrng": true,
		"/dev/stdin": true, "/dev/tty": true, "/dev/console": true, "/proc/kmsg": true, "/dev/kmsg": true,
		"/proc/kcore": true, "/proc/vmcore": true, "/dev/core": true, "/dev/mem": true, "/dev/kmem": true,
		"/dev/port": true, "/dev/stdout": true, "/dev/stderr": true, "/dev/fd/0": true, "/dev/fd/1": true, "/dev/fd/2": true,
	}
	deviceRoot     = regexp.MustCompile(`^/(?:proc|dev)(?:/|$)`)
	deviceLinks    = regexp.MustCompile(`^/proc/[^/]+/cwd/|^/proc/[^/]+/fd/\d+/|^/dev/fd/\d+/|^/dev/(?:stdin|stdout|stderr)/`)
	deviceTTY      = regexp.MustCompile(`^/dev/(?:pts/(?:\d+|ptmx)|ptmx|tty[^/]*)$`)
	deviceMapFiles = regexp.MustCompile(`^/proc/[^/]+/map_files(/|$)`)
	deviceOtherFD  = regexp.MustCompile(`^/proc/([^/]+)/fd/\d+$`)
	deviceProcFile = regexp.MustCompile(`^/proc/[^/]+/(environ|cmdline|auxv|maps|smaps|smaps_rollup|numa_maps|pagemap|mem|stat|statm|status|syscall|stack)$`)
	deviceProcRoot = regexp.MustCompile(`^/proc/[^/]+/root/`)
	deviceProcTask = regexp.MustCompile(`^(/proc/[^/]+)/task/[^/]+/`)
	deviceSelfCwd  = regexp.MustCompile(`^/proc/(?:self|\d+)/cwd/`)
)

// deviceKind is "file" for a device or process file, "links" for a
// path through a /proc or /dev link, "" for any other path.
func deviceKind(p string) string {
	if strings.HasPrefix(p, "/") && strings.Contains(p, "/..") {
		var seen []string
		for _, seg := range strings.Split(p, "/") {
			switch {
			case seg == "..":
				if len(seen) >= 2 && (seen[0] == "proc" || seen[0] == "dev" && seen[1] != "shm") {
					return "links"
				}
				if len(seen) > 0 {
					seen = seen[:len(seen)-1]
				}
			case seg != "" && seg != ".":
				seen = append(seen, seg)
			}
		}
	}
	n := path.Clean(p)
	self := "/proc/" + itoa(os.Getpid()) + "/cwd/"
	for i := 0; ; i++ {
		if strings.HasPrefix(n, "/proc/self/cwd/") || strings.HasPrefix(n, self) {
			if cwd, err := os.Getwd(); err == nil {
				n = path.Clean(cwd + "/" + deviceSelfCwd.ReplaceAllString(n, ""))
			}
		}
		if !deviceRoot.MatchString(n) {
			return ""
		}
		if deviceLinks.MatchString(n) {
			return "links"
		}
		if deviceFiles[n] || deviceTTY.MatchString(n) || deviceMapFiles.MatchString(n) || deviceProcFile.MatchString(n) {
			return "file"
		}
		if m := deviceOtherFD.FindStringSubmatch(n); m != nil && m[1] != "self" && m[1] != itoa(os.Getpid()) {
			return "file"
		}
		if strings.HasPrefix(n, "/proc/") && (strings.HasSuffix(n, "/fd/0") || strings.HasSuffix(n, "/fd/1") || strings.HasSuffix(n, "/fd/2")) {
			return "file"
		}
		s := deviceProcRoot.ReplaceAllString(n, "/")
		s = deviceProcTask.ReplaceAllString(s, "$1/")
		if s == n {
			return ""
		}
		if i >= 8 {
			return "links"
		}
		n = s
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// deviceRefusal is Claude Code's refusal of shown when one of the
// path's spellings (as given, where it leads) names a device or process
// file; "" when none does.
func deviceRefusal(shown string, spellings ...string) string {
	kind := ""
	for _, sp := range spellings {
		switch deviceKind(sp) {
		case "file":
			kind = "file"
		case "links":
			if kind == "" {
				kind = "links"
			}
		}
	}
	switch kind {
	case "file":
		return "Cannot read '" + shown + "': this path names a device or process file that this tool does not read."
	case "links":
		return "Cannot read '" + shown + "': it is or leads to a path through a /proc or /dev link that this tool does not follow; give the file's own path."
	}
	return ""
}

// nodeErrno names an errno as Node does in its file errors, with its
// description.
var nodeErrno = []struct {
	errno syscall.Errno
	code  string
	text  string
}{
	{syscall.EACCES, "EACCES", "permission denied"},
	{syscall.EPERM, "EPERM", "operation not permitted"},
	{syscall.ENOENT, "ENOENT", "no such file or directory"},
	{syscall.EISDIR, "EISDIR", "illegal operation on a directory"},
	{syscall.ENOTDIR, "ENOTDIR", "not a directory"},
	{syscall.ELOOP, "ELOOP", "too many symbolic links encountered"},
	{syscall.EROFS, "EROFS", "read-only file system"},
	{syscall.ENOSPC, "ENOSPC", "no space left on device"},
	{syscall.ENAMETOOLONG, "ENAMETOOLONG", "name too long"},
	{syscall.EEXIST, "EEXIST", "file already exists"},
	{syscall.EBUSY, "EBUSY", "resource busy or locked"},
	{syscall.EMFILE, "EMFILE", "too many open files"},
	{syscall.ETXTBSY, "ETXTBSY", "text file is busy"},
}

// nodeFileError is the text Claude Code's tools give for a failed file
// operation, which is Node's: "EACCES: permission denied, open '<path>'"
// (live 2.1.358: Read and Write on a file without permissions). ok is
// false for an error that is not one of the known errnos.
func nodeFileError(err error, op, shown string) (string, bool) {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return "", false
	}
	for _, e := range nodeErrno {
		if e.errno == errno {
			if shown == "" {
				return e.code + ": " + e.text + ", " + op, true
			}
			return e.code + ": " + e.text + ", " + op + " '" + shown + "'", true
		}
	}
	return "", false
}

// realOrSelf is where p leads, or p itself when that cannot be told.
func realOrSelf(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
