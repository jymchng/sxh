package workspace

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// File listing for "@" completion and file pickers: every file under the
// session's workspace roots, gitignore-aware inside git repositories,
// fuzzy-ranked on the server and returned in pages.

// File kinds.
const (
	KindFile = "file"
	KindDir  = "dir"
)

// Listing defaults and bounds.
const (
	DefaultListLimit   = 200
	MaxListLimit       = 1000
	DefaultMaxFiles    = 5000   // non-git walk cap
	gitListCap         = 200000 // git ls-files entries considered
	DefaultWalkBudget  = 2 * time.Second
	maxListQueryLength = 256
)

// FileEntry is one listed file or directory. Path is relative to the
// primary root (slash-separated) for entries under it and absolute for
// entries of an additional root, so it can be passed straight back to the
// file tools.
type FileEntry struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	// Size is the file size in bytes; nil for directories and for files
	// that vanished between listing and stat.
	Size *int64 `json:"size,omitempty"`
	// Score is the fuzzy score for the query (0 without a query).
	Score int `json:"score,omitempty"`
}

// ListOptions configures ListFiles.
type ListOptions struct {
	// Query is a fuzzy subsequence filter ("" lists everything by path).
	Query string
	// Limit is the page size (default 200, at most 1000).
	Limit int
	// IncludeDirs adds the directories that contain listed files.
	IncludeDirs bool
	// Cursor is the NextCursor of the previous page ("" = first page).
	Cursor string
	// MaxFiles caps a non-git walk (default 5000).
	MaxFiles int
	// Budget bounds a non-git walk in time (default 2s).
	Budget time.Duration
	// IncludeIgnored lists the files .gitignore excludes too
	// (respectGitignore false).
	IncludeIgnored bool
	// Mode is "" (the listing above), ModeMention or ModePath (Claude
	// Code's "@" listings, mention.go).
	Mode string
	// ConfigRoots are the configuration folders outside the workspace
	// (the user's and the managed one) whose markdown files a ModeMention
	// query also searches (mention.go configIndex).
	ConfigRoots []string
}

// ListResult is one page of a listing.
type ListResult struct {
	Files []FileEntry
	// NextCursor is non-empty when more matches follow this page.
	NextCursor string
	// Truncated reports that the underlying listing itself was cut short
	// (walk cap, time budget or git entry cap), so matches may be missing
	// no matter how many pages are read.
	Truncated bool
	// Total is the number of matches across all pages.
	Total int
}

// skipDirs are never descended into by the non-git walk.
var skipDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, "node_modules": true,
	".venv": true, "venv": true, "__pycache__": true, ".cache": true,
	".idea": true, ".tox": true, ".mypy_cache": true, ".pytest_cache": true,
	".gradle": true, ".terraform": true,
}

// ListFiles lists the files under the workspace roots.
func (w *Workspace) ListFiles(ctx context.Context, opts ListOptions) (ListResult, error) {
	if len(opts.Query) > maxListQueryLength {
		return ListResult{}, fmt.Errorf("workspace: query exceeds %d bytes", maxListQueryLength)
	}
	switch opts.Mode {
	case ModeMention:
		return w.mentionFiles(ctx, opts)
	case ModePath:
		return w.pathCompletions(opts), nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultListLimit
	}
	if limit > MaxListLimit {
		limit = MaxListLimit
	}
	offset := 0
	if opts.Cursor != "" {
		n, err := strconv.Atoi(opts.Cursor)
		if err != nil || n < 0 {
			return ListResult{}, fmt.Errorf("workspace: invalid cursor %q", opts.Cursor)
		}
		offset = n
	}
	maxFiles := opts.MaxFiles
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	budget := opts.Budget
	if budget <= 0 {
		budget = DefaultWalkBudget
	}

	var all []FileEntry
	truncated := false
	for i, root := range w.Roots() {
		paths, cut, err := listRoot(ctx, root, maxFiles, budget, opts.IncludeIgnored)
		if err != nil {
			return ListResult{}, err
		}
		truncated = truncated || cut
		dirs := map[string]bool{}
		for _, rel := range paths {
			name := rel
			if i > 0 {
				name = filepath.ToSlash(filepath.Join(root, filepath.FromSlash(rel)))
			}
			all = append(all, FileEntry{Path: name, Kind: KindFile})
			if !opts.IncludeDirs {
				continue
			}
			for d := parentDir(rel); d != ""; d = parentDir(d) {
				if dirs[d] {
					break
				}
				dirs[d] = true
				dn := d
				if i > 0 {
					dn = filepath.ToSlash(filepath.Join(root, filepath.FromSlash(d)))
				}
				all = append(all, FileEntry{Path: dn, Kind: KindDir})
			}
		}
		if opts.IncludeDirs && i > 0 {
			all = append(all, FileEntry{Path: filepath.ToSlash(root), Kind: KindDir})
		}
	}
	if err := ctx.Err(); err != nil {
		return ListResult{}, err
	}

	matches := rank(all, opts.Query)
	res := ListResult{Truncated: truncated, Total: len(matches), Files: []FileEntry{}}
	if offset >= len(matches) {
		return res, nil
	}
	end := offset + limit
	if end > len(matches) {
		end = len(matches)
	}
	page := append([]FileEntry(nil), matches[offset:end]...)
	for i := range page {
		if page[i].Kind != KindFile {
			continue
		}
		full := page[i].Path
		if !filepath.IsAbs(full) {
			full = filepath.Join(w.Root(), filepath.FromSlash(full))
		}
		if info, err := os.Lstat(full); err == nil && info.Mode().IsRegular() {
			size := info.Size()
			page[i].Size = &size
		}
	}
	res.Files = page
	if end < len(matches) {
		res.NextCursor = strconv.Itoa(end)
	}
	return res, nil
}

func parentDir(rel string) string {
	i := strings.LastIndexByte(rel, '/')
	if i <= 0 {
		return ""
	}
	return rel[:i]
}

// listRoot returns the slash-separated paths of the files under root,
// relative to root. Inside a git work tree it asks git (tracked plus
// untracked-but-not-ignored files, minus files deleted from the work
// tree); elsewhere, or when git cannot be used, it walks the directory.
func listRoot(ctx context.Context, root string, maxFiles int, budget time.Duration, ignored bool) ([]string, bool, error) {
	if paths, cut, ok := gitListFiles(ctx, root, ignored); ok {
		return paths, cut, nil
	}
	return walkFiles(ctx, root, maxFiles, budget)
}

func gitListFiles(ctx context.Context, root string, ignored bool) (paths []string, truncated, ok bool) {
	g := NewGit(root)
	if !g.IsRepo(ctx) {
		return nil, false, false
	}
	args := []string{"ls-files", "-co", "--exclude-standard", "--deduplicate", "-z"}
	if ignored {
		// respectGitignore false: untracked files .gitignore excludes too.
		args = []string{"ls-files", "-co", "--deduplicate", "-z"}
	}
	out, _, err := g.runRaw(ctx, 64<<20, args...)
	if err != nil {
		return nil, false, false
	}
	deleted := map[string]bool{}
	if del, _, err := g.runRaw(ctx, 16<<20, "ls-files", "-d", "-z"); err == nil {
		for _, p := range bytes.Split(del, []byte{0}) {
			if len(p) > 0 {
				deleted[string(p)] = true
			}
		}
	}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) == 0 || deleted[string(p)] {
			continue
		}
		if len(paths) >= gitListCap {
			truncated = true
			break
		}
		paths = append(paths, string(p))
	}
	return paths, truncated, true
}

func walkFiles(ctx context.Context, root string, maxFiles int, budget time.Duration) ([]string, bool, error) {
	deadline := time.Now().Add(budget)
	var out []string
	truncated := false
	n := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable subtrees are skipped
		}
		n++
		if n%64 == 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if time.Now().After(deadline) {
				truncated = true
				return filepath.SkipAll
			}
		}
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // symlinks, sockets and devices are not offered
		}
		if len(out) >= maxFiles {
			truncated = true
			return filepath.SkipAll
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil && err != filepath.SkipAll {
		return nil, false, err
	}
	return out, truncated, nil
}

// rank filters entries by the fuzzy query and orders them best first.
// Without a query the order is by path.
func rank(entries []FileEntry, query string) []FileEntry {
	query = strings.TrimSpace(query)
	if query == "" {
		out := append([]FileEntry(nil), entries...)
		sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
		return out
	}
	out := make([]FileEntry, 0, len(entries)/4)
	for _, e := range entries {
		if s, ok := FuzzyScore(query, e.Path); ok {
			e.Score = s
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if len(out[i].Path) != len(out[j].Path) {
			return len(out[i].Path) < len(out[j].Path)
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// FuzzyScore reports whether query is a subsequence of path (matching
// anywhere in the path) and how good the match is. Matching is
// case-insensitive unless the query contains an upper-case letter (smart
// case). Higher scores are better: consecutive runs, matches at the start
// of a path segment or word, matches in the base name and an exact
// base-name or substring hit are rewarded; gaps and long paths are
// penalised. Whitespace in the query is ignored.
func FuzzyScore(query, path string) (int, bool) {
	q := []rune(strings.Join(strings.Fields(query), ""))
	if len(q) == 0 {
		return 0, true
	}
	smart := false
	for _, r := range q {
		if unicode.IsUpper(r) {
			smart = true
			break
		}
	}
	p := []rune(path)
	cmp := p
	if !smart {
		cmp = []rune(strings.ToLower(path))
		if len(cmp) != len(p) { // rare case-folding length change
			p = cmp
		}
		q = []rune(strings.ToLower(string(q)))
	}
	if len(q) > len(cmp) {
		return 0, false
	}
	baseStart := 0
	for i, r := range p {
		if r == '/' {
			baseStart = i + 1
		}
	}

	// Greedy forward match from each candidate start of the first rune,
	// keeping the best score; bounded so pathological inputs stay cheap.
	best, found := 0, false
	tries := 0
	for start := 0; start < len(cmp) && tries < 32; start++ {
		if cmp[start] != q[0] {
			continue
		}
		tries++
		score, ok := scoreFrom(q, cmp, p, start, baseStart)
		if ok && (!found || score > best) {
			best, found = score, true
		}
	}
	if !found {
		return 0, false
	}
	qs := string(q)
	base := string(cmp[baseStart:])
	switch {
	case base == qs:
		best += 200
	case strings.HasPrefix(base, qs):
		best += 120
	case strings.Contains(base, qs):
		best += 80
	case strings.Contains(string(cmp), qs):
		best += 40
	}
	best -= len(p) / 8
	return best, true
}

func scoreFrom(q, cmp, orig []rune, start, baseStart int) (int, bool) {
	score := 0
	qi := 0
	prev := -2
	for i := start; i < len(cmp) && qi < len(q); i++ {
		if cmp[i] != q[qi] {
			continue
		}
		s := 10
		if i == prev+1 {
			s += 15 // consecutive run
		} else if prev >= 0 {
			gap := i - prev - 1
			if gap > 10 {
				gap = 10
			}
			s -= gap
		}
		if i == 0 || isBoundary(orig[i-1]) || (unicode.IsUpper(orig[i]) && unicode.IsLower(orig[i-1])) {
			s += 12 // start of a segment or word
		}
		if i >= baseStart {
			s += 6 // in the base name
		}
		score += s
		prev = i
		qi++
	}
	if qi < len(q) {
		return 0, false
	}
	return score, true
}

func isBoundary(r rune) bool {
	switch r {
	case '/', '_', '-', '.', ' ':
		return true
	}
	return false
}
