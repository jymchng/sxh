package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Structured git status and diff for clients ("/diff", status line). All
// commands run with the scrubbed git environment of git.go: global and
// system configuration are ignored, so a repository owned by another
// user is reported as unusable (RepoState.Reason) instead of trusting a
// safe.directory setting the daemon cannot verify.

// emptyTree is git's well-known empty tree object, the diff base of a
// repository without commits.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Diff bounds.
const (
	DefaultDiffBytes  = 1 << 20
	MaxDiffBytes      = 8 << 20
	maxUntrackedFiles = 200
	maxUntrackedBytes = 256 << 10 // per untracked file shown as an addition
)

// runRaw executes git and returns its untrimmed stdout, capped at
// maxBytes (truncated reports the cut). stderr is used for the error
// text only.
func (g *Git) runRaw(ctx context.Context, maxBytes int64, args ...string) (stdout []byte, truncated bool, err error) {
	tctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", args...)
	cmd.Dir = g.dir()
	cmd.Env = cleanGitEnv()
	var errBuf bytes.Buffer
	cmd.Stderr = &capWriter{w: &errBuf, room: 8 << 10}
	var outBuf bytes.Buffer
	cw := &capWriter{w: &outBuf, room: maxBytes}
	cmd.Stdout = cw
	if err := cmd.Run(); err != nil {
		if tctx.Err() != nil {
			return nil, false, fmt.Errorf("git %s: timed out: %w", strings.Join(args, " "), tctx.Err())
		}
		return nil, false, fmt.Errorf("git %s: %s: %w", strings.Join(args, " "), strings.TrimSpace(errBuf.String()), err)
	}
	return outBuf.Bytes(), cw.cut, nil
}

// capWriter keeps the first room bytes and swallows the rest.
type capWriter struct {
	w    io.Writer
	room int64
	cut  bool
}

func (c *capWriter) Write(p []byte) (int, error) {
	n := len(p)
	if int64(len(p)) > c.room {
		p = p[:c.room]
		c.cut = true
	}
	c.room -= int64(len(p))
	if len(p) > 0 {
		if _, err := c.w.Write(p); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// RepoState says whether the root is a usable git work tree and, when it
// is not, why.
type RepoState struct {
	IsRepo bool
	Reason string
}

// State probes the root. Reasons are stable, human-readable sentences.
func (g *Git) State(ctx context.Context) RepoState {
	if _, err := exec.LookPath("git"); err != nil {
		return RepoState{Reason: "git is not installed on the daemon host"}
	}
	out, err := g.run(ctx, "rev-parse", "--is-inside-work-tree")
	if err == nil && out == "true" {
		return RepoState{IsRepo: true}
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	switch {
	case strings.Contains(msg, "dubious ownership"):
		return RepoState{Reason: "the repository is owned by a different user than the daemon (git reports dubious ownership)"}
	case strings.Contains(msg, "not a git repository"), out == "false":
		return RepoState{Reason: "the workspace is not a git repository"}
	case err != nil && errors.Is(err, context.DeadlineExceeded):
		return RepoState{Reason: "git did not answer in time"}
	}
	return RepoState{Reason: "the workspace is not a usable git repository"}
}

// StatusEntry is one changed path. Index and Worktree are the porcelain
// status letters of the staged and unstaged sides ("." = unchanged,
// M modified, A added, D deleted, R renamed, C copied, T type changed,
// U unmerged, "?" untracked on both sides).
type StatusEntry struct {
	Path      string `json:"path"`
	OrigPath  string `json:"orig_path,omitempty"`
	Index     string `json:"index"`
	Worktree  string `json:"worktree"`
	Untracked bool   `json:"untracked,omitempty"`
	Unmerged  bool   `json:"unmerged,omitempty"`
}

// StatusResult is the structured repository status.
type StatusResult struct {
	IsRepo bool
	Reason string
	// Branch is the checked-out branch; empty with Detached set when HEAD
	// is detached.
	Branch   string
	Detached bool
	// Head is the HEAD commit id ("" before the first commit).
	Head     string
	Upstream string
	// Ahead and Behind are only meaningful when HasUpstream is true.
	HasUpstream bool
	Ahead       int
	Behind      int
	Entries     []StatusEntry
	// Truncated reports that the entry list was cut at the output cap.
	Truncated bool
}

// StatusEntries returns the parsed `git status --porcelain=v2 --branch`.
func (g *Git) StatusEntries(ctx context.Context) (StatusResult, error) {
	st := g.State(ctx)
	if !st.IsRepo {
		return StatusResult{Reason: st.Reason, Entries: []StatusEntry{}}, nil
	}
	// The status covers the workspace directory only ("-- ."); porcelain
	// paths are relative to the repository root, so the workspace prefix
	// is removed to make them workspace-relative like every other path.
	out, cut, err := g.runRaw(ctx, 16<<20, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return StatusResult{}, err
	}
	res := parseStatusV2(out)
	if prefix, err := g.run(ctx, "rev-parse", "--show-prefix"); err == nil && prefix != "" {
		for i := range res.Entries {
			res.Entries[i].Path = stripPrefix(prefix, res.Entries[i].Path)
			if res.Entries[i].OrigPath != "" {
				res.Entries[i].OrigPath = stripPrefix(prefix, res.Entries[i].OrigPath)
			}
		}
	}
	res.IsRepo = true
	res.Truncated = cut
	return res, nil
}

// stripPrefix makes a repository-relative path relative to the workspace
// directory (prefix is `git rev-parse --show-prefix`, e.g. "sub/dir/").
func stripPrefix(prefix, p string) string {
	if strings.HasPrefix(p, prefix) {
		return p[len(prefix):]
	}
	rel, err := filepath.Rel(filepath.FromSlash(prefix), filepath.FromSlash(p))
	if err != nil {
		return p
	}
	return filepath.ToSlash(rel)
}

// parseStatusV2 parses NUL-separated porcelain v2 output.
func parseStatusV2(out []byte) StatusResult {
	res := StatusResult{Entries: []StatusEntry{}}
	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if rec == "" {
			continue
		}
		switch rec[0] {
		case '#':
			f := strings.Fields(rec)
			if len(f) < 3 {
				continue
			}
			switch f[1] {
			case "branch.oid":
				if f[2] != "(initial)" {
					res.Head = f[2]
				}
			case "branch.head":
				if f[2] == "(detached)" {
					res.Detached = true
				} else {
					res.Branch = f[2]
				}
			case "branch.upstream":
				res.Upstream = f[2]
			case "branch.ab":
				if len(f) >= 4 {
					a, errA := strconv.Atoi(strings.TrimPrefix(f[2], "+"))
					b, errB := strconv.Atoi(strings.TrimPrefix(f[3], "-"))
					if errA == nil && errB == nil {
						res.Ahead, res.Behind, res.HasUpstream = a, b, true
					}
				}
			}
		case '1':
			// 1 XY sub mH mI mW hH hI path
			f := strings.SplitN(rec, " ", 9)
			if len(f) == 9 && len(f[1]) == 2 {
				res.Entries = append(res.Entries, StatusEntry{Path: f[8], Index: f[1][:1], Worktree: f[1][1:]})
			}
		case '2':
			// 2 XY sub mH mI mW hH hI Xscore path NUL origPath
			f := strings.SplitN(rec, " ", 10)
			if len(f) == 10 && len(f[1]) == 2 {
				e := StatusEntry{Path: f[9], Index: f[1][:1], Worktree: f[1][1:]}
				if i+1 < len(recs) {
					e.OrigPath = recs[i+1]
					i++
				}
				res.Entries = append(res.Entries, e)
			}
		case 'u':
			// u XY sub m1 m2 m3 mW h1 h2 h3 path
			f := strings.SplitN(rec, " ", 11)
			if len(f) == 11 && len(f[1]) == 2 {
				res.Entries = append(res.Entries, StatusEntry{Path: f[10], Index: f[1][:1], Worktree: f[1][1:], Unmerged: true})
			}
		case '?':
			if len(rec) > 2 {
				res.Entries = append(res.Entries, StatusEntry{Path: rec[2:], Index: "?", Worktree: "?", Untracked: true})
			}
		}
	}
	return res
}

// DiffOptions configures DiffFull.
type DiffOptions struct {
	// Staged diffs the index against HEAD (`git diff --cached`). The
	// default diffs the work tree against HEAD (staged and unstaged
	// changes together) and adds untracked files as additions.
	Staged bool
	// Path limits the diff to one file or directory (relative to the
	// root, or absolute inside it).
	Path string
	// StatOnly returns the per-file counts without the patch text.
	StatOnly bool
	// MaxBytes caps the patch text (default 1 MiB, at most 8 MiB).
	MaxBytes int64
	// Branch diffs the work tree against the merge base of HEAD and
	// the remote's default branch (origin/HEAD, else origin/main, else
	// origin/master): the changes of the branch, committed or not. The
	// result's Base names that branch; without one the diff is against
	// HEAD as usual and Base stays "HEAD".
	Branch bool
}

// DiffFile summarises one changed file.
type DiffFile struct {
	Path     string `json:"path"`
	OrigPath string `json:"orig_path,omitempty"`
	// Added and Removed are line counts; both are 0 for a binary file.
	Added   int `json:"added"`
	Removed int `json:"removed"`
	// Binary marks a file git (or the untracked-file probe) treats as
	// binary: it has no line counts and no textual patch.
	Binary bool `json:"binary,omitempty"`
	// Untracked marks a new file that is not in the index; its patch is
	// synthesised as an addition of the whole file.
	Untracked bool `json:"untracked,omitempty"`
	// Truncated marks an untracked file whose synthesised patch was cut
	// at the per-file cap (the counts then cover the shown part only).
	Truncated bool `json:"truncated,omitempty"`
}

// DiffResult is a diff with per-file statistics.
type DiffResult struct {
	IsRepo bool
	Reason string
	// Base names what the work tree or index was compared with: "HEAD",
	// "empty tree" before the first commit, or the base branch of a
	// Branch diff ("origin/main").
	Base  string
	Diff  string
	Files []DiffFile
	// Truncated reports that Diff was cut at MaxBytes, or that the
	// untracked-file list was cut at its cap.
	Truncated bool
}

// baseBranch is the remote's default branch as a short ref name
// ("origin/main"), or "" when the repository has none.
func (g *Git) baseBranch(ctx context.Context) string {
	if out, err := g.run(ctx, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if ref := strings.TrimSpace(out); ref != "" {
			return ref
		}
	}
	for _, ref := range []string{"origin/main", "origin/master"} {
		if _, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/"+ref); err == nil {
			return ref
		}
	}
	return ""
}

// DiffFull returns the uncommitted changes of the repository.
func (g *Git) DiffFull(ctx context.Context, opts DiffOptions) (DiffResult, error) {
	st := g.State(ctx)
	if !st.IsRepo {
		return DiffResult{Reason: st.Reason, Files: []DiffFile{}}, nil
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultDiffBytes
	}
	if maxBytes > MaxDiffBytes {
		maxBytes = MaxDiffBytes
	}
	pathArgs := []string{}
	if opts.Path != "" {
		rel, err := g.relPath(opts.Path)
		if err != nil {
			return DiffResult{}, err
		}
		pathArgs = []string{"--", rel}
	}

	res := DiffResult{IsRepo: true, Base: "HEAD", Files: []DiffFile{}}
	base := "HEAD"
	if _, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		base, res.Base = emptyTree, "empty tree"
	}
	if opts.Branch && base == "HEAD" && !opts.Staged {
		if ref := g.baseBranch(ctx); ref != "" {
			if mb, err := g.run(ctx, "merge-base", "HEAD", ref); err == nil && strings.TrimSpace(mb) != "" {
				base, res.Base = strings.TrimSpace(mb), ref
			}
		}
	}
	// --relative limits the diff to the workspace directory and makes
	// its paths workspace-relative when the workspace is a subdirectory
	// of the repository.
	common := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--relative"}
	if opts.Staged {
		common = append(common, "--cached")
	}
	common = append(common, base)

	numstat, _, err := g.runRaw(ctx, 16<<20, append(append(append([]string{}, common...), "--numstat", "-z"), pathArgs...)...)
	if err != nil {
		return DiffResult{}, err
	}
	res.Files = parseNumstatZ(numstat)

	var patch bytes.Buffer
	if !opts.StatOnly {
		out, cut, err := g.runRaw(ctx, maxBytes, append(append([]string{}, common...), pathArgs...)...)
		if err != nil {
			return DiffResult{}, err
		}
		patch.Write(out)
		res.Truncated = cut
	}

	if !opts.Staged {
		untracked, cut, err := g.untracked(ctx, pathArgs)
		if err != nil {
			return DiffResult{}, err
		}
		res.Truncated = res.Truncated || cut
		for _, rel := range untracked {
			file, text := g.untrackedDiff(rel)
			res.Files = append(res.Files, file)
			if opts.StatOnly || res.Truncated {
				continue
			}
			if int64(patch.Len()+len(text)) > maxBytes {
				room := maxBytes - int64(patch.Len())
				if room > 0 {
					patch.WriteString(text[:room])
				}
				res.Truncated = true
				continue
			}
			patch.WriteString(text)
		}
	}
	res.Diff = cutAtLine(patch.String(), res.Truncated)
	return res, nil
}

// cutAtLine drops a trailing partial line of a truncated patch so the
// text never ends mid-line (or mid-rune).
func cutAtLine(s string, truncated bool) string {
	if !truncated || s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[:i+1]
	}
	return ""
}

// relPath maps a caller path onto a root-relative path, rejecting escapes.
func (g *Git) relPath(p string) (string, error) {
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(g.dir(), p)
	}
	full = filepath.Clean(full)
	if !within(g.dir(), full) {
		return "", fmt.Errorf("workspace: path %q escapes workspace root %q", p, g.dir())
	}
	rel, err := filepath.Rel(g.dir(), full)
	if err != nil {
		return "", err
	}
	// ":(literal)" stops git from reading the path as a pathspec pattern.
	return ":(literal)" + filepath.ToSlash(rel), nil
}

// parseNumstatZ parses `git diff --numstat -z`.
func parseNumstatZ(out []byte) []DiffFile {
	files := []DiffFile{}
	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			continue
		}
		df := DiffFile{Path: f[2]}
		if f[0] == "-" && f[1] == "-" {
			df.Binary = true
		} else {
			df.Added, _ = strconv.Atoi(f[0])
			df.Removed, _ = strconv.Atoi(f[1])
		}
		if f[2] == "" && i+2 < len(recs) { // rename/copy: "\0old\0new\0"
			df.OrigPath, df.Path = recs[i+1], recs[i+2]
			i += 2
		}
		files = append(files, df)
	}
	return files
}

// untracked lists untracked, not ignored files (root-relative).
func (g *Git) untracked(ctx context.Context, pathArgs []string) ([]string, bool, error) {
	args := append([]string{"ls-files", "-o", "--exclude-standard", "-z"}, pathArgs...)
	out, cut, err := g.runRaw(ctx, 4<<20, args...)
	if err != nil {
		return nil, false, err
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" {
			continue
		}
		if len(paths) >= maxUntrackedFiles {
			cut = true
			break
		}
		paths = append(paths, p)
	}
	return paths, cut, nil
}

// untrackedDiff renders an untracked file as an addition of its content.
func (g *Git) untrackedDiff(rel string) (DiffFile, string) {
	df := DiffFile{Path: rel, Untracked: true}
	full := filepath.Join(g.dir(), filepath.FromSlash(rel))
	header := "diff --git a/" + rel + " b/" + rel + "\n"
	info, err := os.Lstat(full)
	if err != nil {
		return df, ""
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, _ := os.Readlink(full)
		df.Added = 1
		return df, header + "new file mode 120000\n--- /dev/null\n+++ b/" + rel + "\n@@ -0,0 +1 @@\n+" + target + "\n\\ No newline at end of file\n"
	}
	if !info.Mode().IsRegular() {
		return df, ""
	}
	mode := "100644"
	if info.Mode()&0o111 != 0 {
		mode = "100755"
	}
	header += "new file mode " + mode + "\n"
	f, err := os.Open(full)
	if err != nil {
		return df, ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxUntrackedBytes+1))
	if err != nil {
		return df, ""
	}
	probe := data
	if len(probe) > 8000 {
		probe = probe[:8000]
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		df.Binary = true
		return df, header + "Binary files /dev/null and b/" + rel + " differ\n"
	}
	if len(data) == 0 {
		return df, header
	}
	if len(data) > maxUntrackedBytes {
		df.Truncated = true
		data = data[:maxUntrackedBytes]
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i+1]
		}
	}
	noEOL := !bytes.HasSuffix(data, []byte("\n"))
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	df.Added = len(lines)
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("--- /dev/null\n+++ b/" + rel + "\n")
	if len(lines) == 1 {
		b.WriteString("@@ -0,0 +1 @@\n")
	} else {
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
	}
	for _, l := range lines {
		b.WriteString("+")
		b.WriteString(l)
		b.WriteString("\n")
	}
	if noEOL && !df.Truncated {
		b.WriteString("\\ No newline at end of file\n")
	}
	return df, b.String()
}
