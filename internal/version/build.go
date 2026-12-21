package version

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A build id names the binary a process runs: its version, then "+"
// and the file's size and modification time (FileID). runtime.health
// reports the daemon's (build_id), so that a client can tell a daemon
// that still runs a binary since replaced by an install or a rebuild,
// even when the version did not change (OWN-101).

// FileID identifies the file at path by its size and modification time
// (hexadecimal, "<size>-<mtime ns>"), after symbolic links. An install
// replaces the file (a new inode, size and time), and so does a build.
func FileID(path string) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	return fmt.Sprintf("%x-%x", st.Size(), st.ModTime().UnixNano()), nil
}

// BuildID is this version followed by fileID ("0.1.110+1a2b-17c3…").
func BuildID(fileID string) string {
	if fileID == "" {
		return Version
	}
	return Version + "+" + fileID
}

// SplitBuildID returns the version and the file id of a build id (an id
// without "+" is a version alone).
func SplitBuildID(id string) (ver, fileID string) {
	ver, fileID, _ = strings.Cut(id, "+")
	return ver, fileID
}

// Executable is the running binary's path, symbolic links resolved.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// ProbeTimeout bounds ProbeVersion.
var ProbeTimeout = 10 * time.Second

// ProbeVersion runs `<bin> -version` and returns the version it prints
// (Full's "sxh <version> (…)"): the version of a binary installed in
// place of the running one, read without trusting its name.
func ProbeVersion(ctx context.Context, bin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-version")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s -version: %w", bin, err)
	}
	return ParseFull(out.String())
}

// ParseFull reads the version out of Full's text.
func ParseFull(s string) (string, error) {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) < 2 || f[0] != "sxh" {
		return "", errors.New("not an sxh version line: " + strings.TrimSpace(s))
	}
	return f[1], nil
}

// Less reports whether version a is before b ("major.minor.patch"; a
// leading v and a pre-release or build suffix are ignored). Anything
// that is not such a version is never less, nor more.
func Less(a, b string) bool {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
