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

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// search_files is Claude Code's Glob (2.1.336; docs/cc-parity/read-glob-notebook.md):
// ripgrep's file list (rg --files --glob <pattern> --hidden --no-ignore,
// symbolic links not followed) sorted by modification time, oldest
// first (rg --sort=modified), at most 100 paths.

// globMaxResults is the number of paths search_files returns (Claude
// Code: 100).
const globMaxResults = 100

// searchFiles finds files by glob pattern.
type searchFiles struct{ ws *workspace.Workspace }

func (t *searchFiles) Definition() tools.Definition {
	return tools.Definition{
		Name: "search_files",
		Description: "- Fast file pattern matching tool that works with any codebase size\n" +
			"- Supports glob patterns like \"**/*.js\" or \"src/**/*.ts\"\n" +
			"- Returns matching file paths sorted by modification time\n" +
			"- Use this tool when you need to find files by name patterns\n" +
			"- When you are doing an open ended search that may require multiple rounds of globbing and grepping, use the task tool instead (if available)\n" +
			"- Files under the workspace root are named relative to it, others by absolute path. Searching outside the workspace and its additional directories asks the user for permission unless the permission mode or rules allow it.",
		InputSchema: schema(`{"pattern":{"type":"string","description":"The glob pattern to match files against"},` +
			`"path":{"type":"string","description":"The directory to search in. If not specified, the workspace root will be used. IMPORTANT: Omit this field to use the default directory. DO NOT enter \"undefined\" or \"null\" - simply omit it for the default behavior. Must be a valid directory path if provided."}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "pattern",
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

func (t *searchFiles) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a globArgs
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	fail := func(msg string) (tools.Result, error) { return tools.Result{Output: msg, IsError: true}, nil }
	if a.Pattern == "" {
		return fail("pattern is required")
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
	files, err := globFiles(loc.Abs, pattern)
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
	if len(names) == 0 {
		return tools.Result{Output: "No files found", Data: data}, nil
	}
	out := strings.Join(names, "\n")
	if truncated {
		out += fmt.Sprintf("\n(Showing %d of %d matching files; %d more are not listed. Narrow the pattern or path to see the rest.)", len(names), total, total-len(names))
	}
	return tools.Result{Output: out, Data: data}, nil
}

// globFiles lists the regular files below root that match pattern as
// ripgrep's --glob does (gitignore syntax: a pattern without a slash
// matches a name at any depth, one with a slash is anchored at root),
// hidden files included, no ignore file applied, symbolic links not
// followed, oldest modification first.
func globFiles(root, pattern string) ([]string, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("Path is not a directory: %s", root)
	}
	ov := newGlobOverride(root, pattern)
	type hit struct {
		path  string
		mtime int64
	}
	var hits []hit
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable folder is skipped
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
		if ov.overrideMatch(p, false) != matchWhitelist {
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
	return out, nil
}

// newGlobOverride compiles a search_files pattern as one rg --glob.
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
