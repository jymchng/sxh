package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// ErrWorktreeMount is why a worktree with a disk or folder mounted
// inside it is not removed (Claude Code 2.1.352's reason, verbatim).
// Removing it would delete the files of what is mounted: 2.1.351 did
// (live: a FUSE mount in `.claude/worktrees/wt/m` lost its file and the
// worktree was unregistered); 2.1.352 and 2.1.353 leave the worktree,
// its registration, its branch and the mounted files alone and answer
// that the worktree could not be removed.
var ErrWorktreeMount = errors.New("something is mounted in the worktree")

// mountInfoPath lists this process's mounts (Linux, WSL included).
var mountInfoPath = "/proc/self/mountinfo"

// mountPoints returns the mount points of this process's mount table
// (nil where there is none to read: not Linux).
var mountPoints = func() []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	data, err := os.ReadFile(mountInfoPath)
	if err != nil {
		return nil
	}
	return parseMountInfo(string(data))
}

// SetMountPointsForTest makes the mount table list these points until
// restore runs (tests outside this package cannot mount a disk).
func SetMountPointsForTest(points ...string) (restore func()) {
	old := mountPoints
	mountPoints = func() []string { return points }
	return func() { mountPoints = old }
}

// parseMountInfo reads the mount points (fifth field) of
// /proc/<pid>/mountinfo text; spaces, tabs, new lines and backslashes
// in them are written as \040, \011, \012 and \134.
func parseMountInfo(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		out = append(out, unescapeMount(f[4]))
	}
	return out
}

func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// MountedInside reports whether a disk or folder is mounted below dir
// (dir itself being a mount point does not count: removing the
// worktree then only empties what the worktree itself holds).
func MountedInside(dir string) bool {
	root := filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	prefix := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	for _, mp := range mountPoints() {
		if strings.HasPrefix(filepath.Clean(mp), prefix) {
			return true
		}
	}
	return false
}
