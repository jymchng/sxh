package shellenv

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PrepareOptions configures [Prepare].
type PrepareOptions struct {
	Shell    Shell
	Snapshot string
	Export   []string
	Command  string
	// Cwd is the working directory carried over from the previous
	// command ("" = Primary).
	Cwd string
	// Primary is the session's primary root; Roots are its additional
	// roots. A working directory outside all of them is reset to Primary.
	Primary string
	Roots   []string
	// Track makes the shell report its final working directory. TmpDir
	// holds the report file (default os.TempDir()).
	Track  bool
	TmpDir string
	// PathFirst is put first on PATH (WrapOptions.PathFirst).
	PathFirst string
}

// Prepared is one command ready to run.
type Prepared struct {
	Argv []string
	// Dir is the directory the command starts in.
	Dir string
	// StartReset is set when the carried-over directory was unusable
	// (gone, or outside the roots) and the command starts in Primary.
	StartReset bool

	cwdFile string
	primary string
	roots   []string
}

// Within reports whether dir is root or lies below it. Both are compared
// after symlink resolution, so a symlink cannot lead out of a root.
func Within(root, dir string) bool {
	root, dir = canonical(root), canonical(dir)
	if root == "" || dir == "" {
		return false
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func canonical(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

// InRoots reports whether dir is an existing directory inside primary or
// one of roots.
func InRoots(dir, primary string, roots []string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	if Within(primary, dir) {
		return true
	}
	for _, r := range roots {
		if Within(r, dir) {
			return true
		}
	}
	return false
}

// Prepare resolves the start directory and wraps the command.
func Prepare(o PrepareOptions) (*Prepared, error) {
	if o.Primary == "" {
		return nil, fmt.Errorf("shellenv: a primary root is required")
	}
	p := &Prepared{Dir: o.Primary, primary: o.Primary, roots: o.Roots}
	if o.Cwd != "" && o.Cwd != o.Primary {
		if InRoots(o.Cwd, o.Primary, o.Roots) {
			p.Dir = o.Cwd
		} else {
			p.StartReset = true
		}
	}
	w := WrapOptions{Command: o.Command, Snapshot: o.Snapshot, Export: o.Export, PathFirst: o.PathFirst}
	if o.Track {
		dir := o.TmpDir
		if dir == "" {
			dir = os.TempDir()
		}
		if err := os.MkdirAll(dir, 0o700); err == nil {
			var r [8]byte
			_, _ = rand.Read(r[:])
			p.cwdFile = filepath.Join(dir, "cwd-"+hex.EncodeToString(r[:]))
			w.CwdFile = p.cwdFile
		}
	}
	p.Argv = o.Shell.Argv(w)
	return p, nil
}

// Finish reads the working directory the shell reported and removes the
// report. ok is false when there is none (the command was killed, or
// replaced the shell with exec): the caller keeps what it had. reset is
// set when the shell ended outside the roots; cwd is then Primary.
func (p *Prepared) Finish() (cwd string, reset, ok bool) {
	if p.cwdFile == "" {
		return "", false, false
	}
	raw, err := os.ReadFile(p.cwdFile)
	_ = os.Remove(p.cwdFile)
	if err != nil {
		return "", false, false
	}
	dir := strings.TrimRight(string(raw), "\r\n")
	if dir == "" || !filepath.IsAbs(dir) {
		return "", false, false
	}
	if !InRoots(dir, p.primary, p.roots) {
		return p.primary, true, true
	}
	return dir, false, true
}

// CwdFile returns the path of the working-directory report ("" when the
// command is not tracked), creating the file so that a sandbox can bind
// it. An empty report reads as "no report".
func (p *Prepared) CwdFile() string {
	if p.cwdFile == "" {
		return ""
	}
	f, err := os.OpenFile(p.cwdFile, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return ""
	}
	_ = f.Close()
	return p.cwdFile
}

// Abandon drops the report of a command whose end is not awaited (it
// moved to the background).
func (p *Prepared) Abandon() {
	if p.cwdFile != "" {
		_ = os.Remove(p.cwdFile)
	}
}
