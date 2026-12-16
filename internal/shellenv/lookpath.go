package shellenv

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sxh-io/sxh/internal/workspace/facts"
	"golang.org/x/sys/unix"
)

// fsys answers the stats of the shell search from the workspace fact
// cache (PERF-DMN-15): the search runs for every model call and every
// command, and its answer changes only when a file on the way does.
var fsys = facts.Cached

// lookPath is exec.LookPath for a plain name: the same search of PATH
// with the same answers, its stats asked of the fact cache. The access
// check of a candidate that exists is asked of the system, as
// exec.LookPath does.
func lookPath(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "/\x00") {
		return exec.LookPath(name)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			dir = "." // Unix shell semantics
		}
		path := filepath.Join(dir, name)
		if !findExecutable(path) {
			continue
		}
		if !filepath.IsAbs(path) {
			return path, &exec.Error{Name: name, Err: exec.ErrDot}
		}
		return path, nil
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// findExecutable is os/exec's check: a file that is no folder and that
// this process may execute.
func findExecutable(path string) bool {
	st, err := fsys.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	err = unix.Faccessat(unix.AT_FDCWD, path, unix.X_OK, unix.AT_EACCESS)
	if err == nil {
		return true
	}
	if !errors.Is(err, syscall.ENOSYS) && !errors.Is(err, syscall.EPERM) {
		return false
	}
	return st.Mode()&0o111 != 0
}
