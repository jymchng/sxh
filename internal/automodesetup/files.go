package automodesetup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/ghproc"
)

const (
	stepBudget   = 4 * time.Second // one git call, one file listing, one file read
	readCap      = 10000           // default characters of a project file
	docCap       = 200000          // an instructions file
	walkFileCap  = 50000           // files listed without git
	listMaxDepth = 4
)

// runResult is the outcome of a helper program.
type runResult struct {
	stdout, stderr string
	code           int // -1 when it could not run
}

// Runner runs a helper program (git, gh) and returns its output. env
// nil means the process environment.
type Runner func(ctx context.Context, dir string, env []string, name string, args ...string) (stdout, stderr string, code int)

// ExecRunner runs the program for real, with a cap on its output.
func ExecRunner(ctx context.Context, dir string, env []string, name string, args ...string) (string, string, int) {
	if name == "gh" {
		return ghRun(ctx, dir, env, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	var out, errb capped
	out.max, errb.max = 8<<20, 64<<10
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			return out.String(), errb.String(), cmd.ProcessState.ExitCode()
		}
		code := -1
		if ee, ok := err.(*exec.Error); ok && ee.Err == exec.ErrNotFound {
			code = 127
		}
		return out.String(), errb.String(), code
	}
	return out.String(), errb.String(), 0
}

type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); room > 0 {
		if len(p) > room {
			c.Buffer.Write(p[:room])
		} else {
			c.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// git runs a read-only git command in the project and returns its
// output without the final newline; "" on any failure.
func (g *gatherer) git(ctx context.Context, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, stepBudget)
	defer cancel()
	out, _, code := g.d.Run(ctx, "", gitEnv(), "git", append([]string{"-C", g.dir, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	if code != 0 {
		return ""
	}
	return strings.TrimSuffix(out, "\n")
}

func gitEnv() []string {
	return append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
}

// files lists the files of the project the way `rg --files --hidden`
// does: everything that is not ignored by git, without .git and
// node_modules. In a git repository the list comes from git itself;
// elsewhere from a walk.
func (g *gatherer) files(ctx context.Context) []string {
	g.filesOnce.Do(func() {
		ctx, cancel := context.WithTimeout(ctx, stepBudget)
		defer cancel()
		out, _, code := g.d.Run(ctx, g.dir, gitEnv(), "git", "-c", "core.quotepath=false", "-c", "core.fsmonitor=false", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if code == 0 {
			for _, f := range strings.Split(out, "\x00") {
				if f == "" || skippedPath(f) {
					continue
				}
				g.fileList = append(g.fileList, f)
			}
			return
		}
		g.fileList = walkFiles(ctx, g.dir)
	})
	return g.fileList
}

func skippedPath(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".git" || seg == "node_modules" {
			return true
		}
	}
	return false
}

func walkFiles(ctx context.Context, root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil || len(out) >= walkFileCap {
			return fs.SkipAll
		}
		if d.IsDir() {
			if p != root && (d.Name() == ".git" || d.Name() == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			if rel, err := filepath.Rel(root, p); err == nil {
				out = append(out, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return out
}

// globMatch is ripgrep's -g for the shapes the scan uses: a pattern
// without a slash matches the file name at any depth, "**/name" the
// same, and "**/dir/**" any file below a folder of that name.
func globMatch(pattern, rel string) bool {
	if strings.HasPrefix(pattern, "**/") && strings.HasSuffix(pattern, "/**") {
		dir := pattern[3 : len(pattern)-3]
		segs := strings.Split(rel, "/")
		for _, s := range segs[:len(segs)-1] {
			if ok, _ := path.Match(dir, s); ok {
				return true
			}
		}
		return false
	}
	pattern = strings.TrimPrefix(pattern, "**/")
	ok, _ := path.Match(pattern, path.Base(rel))
	return ok
}

// find returns the project files that match one of the globs (and the
// filter, when given), at most depth folders deep (0: any depth),
// sorted, at most limit.
func (g *gatherer) find(ctx context.Context, globs []string, limit, depth int, filter *regexp.Regexp) []string {
	var hits []string
	for _, f := range g.files(ctx) {
		if depth > 0 && strings.Count(f, "/") >= depth {
			continue
		}
		if filter != nil && !filter.MatchString(f) {
			continue
		}
		for _, p := range globs {
			if globMatch(p, f) {
				hits = append(hits, f)
				break
			}
		}
	}
	return uniqueSorted(hits, limit)
}

// readProjectFile reads a file of the project by its relative path,
// only when no part of the path is a symlink. A longer file is cut at
// max characters, with a marker. ok is false when it cannot be read.
func (g *gatherer) readProjectFile(rel string, max int) (string, bool) {
	root, err := filepath.EvalSymlinks(g.dir)
	if err != nil {
		return "", false
	}
	want := filepath.Join(root, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(want)
	if err != nil || real != want {
		return "", false
	}
	r, err := filepath.Rel(root, real)
	if err != nil || r == "." || strings.HasPrefix(r, "..") || filepath.IsAbs(r) {
		return "", false
	}
	return readCapped(real, max)
}

// readCapped reads a regular file without following a symlink.
func readCapped(p string, max int) (string, bool) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	// A character is at most four bytes: this much always holds max of
	// them plus one.
	buf := make([]byte, min64(st.Size(), int64(max)*4+4))
	n, _ := readFull(f, buf)
	text := strings.ToValidUTF8(string(buf[:n]), "\ufffd")
	if runes := []rune(text); len(runes) > max {
		return string(runes[:max]) + "\n…[truncated at " + itoa(max) + " chars of " + itoa(int(st.Size())) + " bytes]", true
	}
	return text, true
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func readFull(f *os.File, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := f.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// quoted renders content as one JSON string: file content never reads
// as markdown structure of the recon block.
func quoted(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return `""`
	}
	return escapeMarkers(strings.TrimSuffix(b.String(), "\n"))
}

// quotedBlock is a "#### name" block with quoted content.
func quotedBlock(name, content string) string {
	return "#### " + showName(name) + "\n" + quoted(content)
}

// matches returns the first capture group of every match of re.
func matches(text string, re *regexp.Regexp) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 && m[1] != "" {
			out = append(out, m[1])
		}
	}
	return out
}

// scanFiles collects the captures of re in the files that match globs.
func (g *gatherer) scanFiles(ctx context.Context, globs []string, re *regexp.Regexp, limit int, filter *regexp.Regexp) []string {
	var all []string
	for _, f := range g.find(ctx, globs, 40, listMaxDepth, filter) {
		if text, ok := g.readProjectFile(f, 64000); ok {
			all = append(all, matches(text, re)...)
		}
	}
	return uniqueSorted(all, limit)
}

// gatherer is one run of the scan.
type gatherer struct {
	dir string
	d   Deps

	filesOnce sync.Once
	fileList  []string
}

// ghRun runs gh without killing it when ctx ends: gh may be renewing
// its token (internal/ghproc).
func ghRun(ctx context.Context, dir string, env []string, args ...string) (string, string, int) {
	cmd := exec.Command("gh", args...)
	cmd.Dir = dir
	cmd.Env = env
	so, se, err := ghproc.Output(ctx, cmd)
	if len(so) > 8<<20 {
		so = so[:8<<20]
	}
	if len(se) > 64<<10 {
		se = se[:64<<10]
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.Exited() {
			return string(so), string(se), ee.ExitCode()
		}
		code := -1
		if errors.Is(err, exec.ErrNotFound) {
			code = 127
		}
		return string(so), string(se), code
	}
	return string(so), string(se), 0
}
