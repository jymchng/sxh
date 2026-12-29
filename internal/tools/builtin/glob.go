package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Glob is Claude Code's Glob (2.1.336; docs/cc-parity/read-glob-notebook.md):
// ripgrep's file list (rg --files --glob <pattern> --hidden --no-ignore,
// symbolic links not followed) sorted by modification time, oldest
// first (rg --sort=modified), at most 500 paths.

// globMaxResults is the number of paths Glob returns: Claude Code
// 2.1.347 finds up to 500 files at once where no flag service sets the
// limit (changelog; sxh has none), 100 before (D347-51).
const globMaxResults = 500

// searchFiles finds files by glob pattern.
type searchFiles struct{ ws *workspace.Workspace }

func (t *searchFiles) Definition() tools.Definition {
	return tools.Definition{
		Name:        "Glob",
		Description: ClaudeCodeDescription("Glob"),
		InputSchema: ClaudeCodeSchema("Glob"),
		Effects:     []tools.Effect{tools.EffectRead},
		// Claude Code 2.1.351 runs a response's reads at the same time
		// (parity harness parallel.stream-json: the second Read's result
		// came first).
		ConcurrencySafe: true,
		ResourceKey:     "pattern",
	}
}

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

// splitAbsPattern splits an absolute pattern into the folder to search
// and the pattern below it (Claude Code's extractGlobBaseDirectory): the
// folders before the first glob character, or the parent of a pattern
// without one. ok is false for a relative pattern.
func splitAbsPattern(p string) (dir, rel string, ok bool) {
	if !filepath.IsAbs(p) {
		return "", "", false
	}
	i := strings.IndexAny(p, "*?[{")
	if i < 0 {
		return filepath.Dir(p), filepath.Base(p), true
	}
	j := strings.LastIndex(p[:i], "/")
	if j < 0 {
		return "", "", false
	}
	dir = p[:j]
	if dir == "" {
		dir = "/"
	}
	return dir, p[j+1:], true
}

// searchDir is the folder a call searches and the pattern below it.
func (t *searchFiles) searchDir(a globArgs) (workspace.Location, string) {
	if dir, rel, ok := splitAbsPattern(a.Pattern); ok {
		return t.ws.Locate(dir), rel
	}
	return t.ws.Locate(a.Path), a.Pattern
}

func (t *searchFiles) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	var a globArgs
	if json.Unmarshal(in, &a) == nil {
		if dir, _, ok := splitAbsPattern(a.Pattern); ok {
			raw, _ := json.Marshal(map[string]string{"path": dir})
			return pathScope(t.ws, raw, "path", false)
		}
	}
	return pathScope(t.ws, in, "path", false)
}

// Validate implements tools.Validator: Claude Code's Glob refuses a
// relative pattern with a ".." folder before asking for permission.
func (t *searchFiles) Validate(_ context.Context, input json.RawMessage) string {
	var a globArgs
	if err := arg(input, &a); err != nil {
		return ""
	}
	return globDotDotRefusal(a.Pattern)
}

// globDotDotRefusal is Claude Code 2.1.358's refusal (live) of a
// relative pattern that climbs out of the folder searched.
func globDotDotRefusal(pattern string) string {
	if strings.HasPrefix(pattern, "/") {
		return ""
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == ".." {
			return "A relative pattern with a \"..\" folder matches nothing. Give the folder to search as `path`."
		}
	}
	return ""
}

func (t *searchFiles) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	began := time.Now()
	var a globArgs
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	fail := func(msg string) (tools.Result, error) { return tools.Result{Output: msg, IsError: true}, nil }
	if a.Pattern == "" {
		// Claude Code 2.1.358 (live): an empty pattern lists every file.
		a.Pattern = "**"
	}
	if msg := globDotDotRefusal(a.Pattern); msg != "" {
		return fail(msg)
	}
	if a.Path != "" {
		loc := t.ws.Locate(a.Path)
		st, err := os.Stat(loc.Abs)
		if err != nil {
			if !os.IsNotExist(err) {
				return fail(err.Error())
			}
			msg := fmt.Sprintf("Directory does not exist: %s. Note: your current working directory is %s.", a.Path, t.ws.Root())
			if s := underCwd(t.ws.Root(), loc.Abs); s != "" {
				msg += " Did you mean " + s + "?"
			}
			return fail(msg)
		}
		if !st.IsDir() {
			return fail("Path is not a directory: " + a.Path)
		}
	}
	dir, pattern := t.searchDir(a)
	loc, err := reach(ctx, t.ws, dir.Abs)
	if err != nil {
		return fail(err.Error())
	}
	if bad := checkGlob(pattern); bad != "" {
		return fail(bad)
	}
	limit := grepTimeLimit(netx.LookupFor(ctx)) // Grep's: both are rg in Claude Code
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	files, stopped, err := globFiles(ctx, loc.Abs, pattern)
	if err != nil {
		return fail(err.Error())
	}
	total := len(files)
	truncated := total > globMaxResults
	if truncated {
		files = files[:globMaxResults]
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = t.ws.DisplayPath(f)
	}
	data := map[string]any{"count": len(names), "total": total, "truncated": truncated}
	// The print stream's durationMs.
	data["search"] = map[string]any{"count": len(names), "total": total, "truncated": truncated, "duration_ms": time.Since(began).Milliseconds()}
	if stopped && len(names) == 0 {
		return cutShort(parent, limit, false, "", data), nil
	}
	if len(names) == 0 {
		return tools.Result{Output: "No files found", Data: data}, nil
	}
	out := strings.Join(names, "\n")
	if truncated {
		out += fmt.Sprintf("\n(Showing %d of %d matching files; %d more are not listed. Narrow the pattern or path to see the rest.)", len(names), total, total-len(names))
	}
	if stopped {
		return cutShort(parent, limit, true, out, data), nil
	}
	return tools.Result{Output: out, Data: data}, nil
}

// globFiles lists the regular files below root that match pattern as
// ripgrep's --glob does (gitignore syntax: a pattern without a slash
// matches a name at any depth, one with a slash is anchored at root),
// hidden files included, no ignore file applied, symbolic links not
// followed, oldest modification first, files of one time in the order
// their folders list them. stopped: ctx ended the walk, with
// what it had found.
func globFiles(ctx context.Context, root, pattern string) (_ []string, stopped bool, _ error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, false, err
	}
	if !st.IsDir() {
		return nil, false, fmt.Errorf("Path is not a directory: %s", root)
	}
	ov := newGlobOverride(root, pattern)
	type hit struct {
		path  string
		mtime int64
	}
	var hits []hit
	n := 0
	// Files of one modification time keep the order of the walk, which is
	// the folders' own order (ripgrep's --sort=modified is a stable sort
	// of an unsorted walk: Claude Code 2.1.358, live, oddsearch).
	_ = walkDirOrder(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable folder is skipped
		}
		if n++; n%256 == 0 && ctx.Err() != nil {
			stopped = true
			return filepath.SkipAll
		}
		if p == root {
			return nil
		}
		if d.IsDir() {
			if ov.overrideMatch(p, true) == matchIgnore {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // symbolic links and devices
		}
		// A pattern that only excludes ("!*.txt") lets every other file
		// through, as rg --glob does (Claude Code 2.1.358, live).
		if ov.overrideMatch(p, false) == matchIgnore {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		hits = append(hits, hit{p, info.ModTime().UnixNano()})
		return nil
	})
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].mtime < hits[j].mtime })
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.path
	}
	return out, stopped, nil
}

// newGlobOverride compiles a Glob pattern as one rg --glob.
func newGlobOverride(root, pattern string) *globSet {
	gs := &globSet{base: root}
	if r, ok := parseGitignoreLine(pattern); ok {
		gs.rules = append(gs.rules, r)
		if !r.negate {
			gs.whitelists++
		}
	}
	if len(gs.rules) == 0 {
		// A pattern that does not compile matches nothing.
		gs.whitelists = 1
	}
	return gs
}

// walkDirOrder is filepath.WalkDir without its sorting: the entries of a
// folder come in the order the folder lists them (readdir), a folder's
// contents right after it, as ripgrep's single-threaded walk gives them.
func walkDirOrder(root string, fn fs.WalkDirFunc) error {
	err := walkDirOrderIn(root, fn)
	if err == filepath.SkipAll || err == filepath.SkipDir {
		return nil
	}
	return err
}

func walkDirOrderIn(dir string, fn fs.WalkDirFunc) error {
	f, err := os.Open(dir)
	if err != nil {
		if err = fn(dir, nil, err); err == filepath.SkipDir {
			return nil
		}
		return err
	}
	entries, _ := f.ReadDir(-1) // what could be read of it
	_ = f.Close()
	for _, d := range entries {
		p := filepath.Join(dir, d.Name())
		if err := fn(p, d, nil); err != nil {
			if err == filepath.SkipDir && d.IsDir() {
				continue
			}
			if err == filepath.SkipDir {
				return nil // the rest of this folder
			}
			return err
		}
		if d.IsDir() {
			if err := walkDirOrderIn(p, fn); err != nil {
				return err
			}
		}
	}
	return nil
}
