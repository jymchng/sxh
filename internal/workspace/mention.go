package workspace

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// "@" mention listings as Claude Code 2.1.339 computes them for its
// typeahead (ListOptions.Mode):
//
//   - ModeMention, empty query (or "." or "./"): the entries of the
//     primary root in directory order (readdir, unsorted), the first 15,
//     directories with a trailing slash;
//   - ModeMention with a query: Claude Code's file index searched with its
//     scorer (mentionSearch, a port of its FileIndex), at most 15 rows;
//     the index holds the tracked files, their directories, the untracked
//     files and their directories, in that order (ties keep it);
//   - ModePath: the path completion of a query that starts like a path
//     ("./", "../", "/", "~/", ".", "..", "~"): the entries of the named
//     directory whose name starts with the last segment, hidden ones left
//     out, directories first and then by name, at most 10.

// Listing modes.
const (
	ModeMention = "mention"
	ModePath    = "path"
)

// mentionLimit is Claude Code's limit of the "@" rows ($en, eQ: 15).
const mentionLimit = 15

// pathLimit is the path completion limit (maxResults 10).
const pathLimit = 10

// IsPathQuery reports whether an "@" query completes a path (Claude Code's
// CRe): it starts with "~/", "/", "./" or "../", or is "~", "." or "..".
func IsPathQuery(q string) bool {
	return strings.HasPrefix(q, "~/") || strings.HasPrefix(q, "/") || strings.HasPrefix(q, "./") ||
		strings.HasPrefix(q, "../") || q == "~" || q == "." || q == ".."
}

func (w *Workspace) mentionFiles(ctx context.Context, opts ListOptions) (ListResult, error) {
	limit := opts.Limit
	if limit <= 0 || limit > mentionLimit {
		limit = mentionLimit
	}
	root := w.Root()
	q := opts.Query
	if q == "" || q == "." || q == "./" {
		return listResult(topLevel(root, limit)), nil
	}
	if strings.HasPrefix(q, "./") {
		q = q[2:]
	}
	if strings.HasPrefix(q, "~") {
		q = expandHome(q)
	}
	paths, cut := mentionIndex(ctx, root, opts.IncludeIgnored)
	if err := ctx.Err(); err != nil {
		return ListResult{}, err
	}
	paths = dedupe(append(paths, configIndex(opts.ConfigRoots)...))
	var out []FileEntry
	for _, p := range mentionSearch(paths, q, limit) {
		e := FileEntry{Path: p, Kind: KindFile}
		if strings.HasSuffix(p, "/") {
			e = FileEntry{Path: strings.TrimSuffix(p, "/"), Kind: KindDir}
		}
		out = append(out, e)
	}
	res := listResult(out)
	res.Truncated = cut
	return res, nil
}

func listResult(files []FileEntry) ListResult {
	if files == nil {
		files = []FileEntry{}
	}
	return ListResult{Files: files, Total: len(files)}
}

func expandHome(p string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// topLevel lists dir's entries in directory order (Claude Code: readdir,
// sliced), directories with a slash.
func topLevel(dir string, limit int) []FileEntry {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	ents, _ := f.ReadDir(-1) // directory order: (*os.File).ReadDir does not sort
	var out []FileEntry
	for _, e := range ents {
		if len(out) == limit {
			break
		}
		kind := KindFile
		if e.IsDir() {
			kind = KindDir
		}
		out = append(out, FileEntry{Path: e.Name(), Kind: kind})
	}
	return out
}

// mentionIndex lists the paths Claude Code's file index holds, relative
// to root, directories with a trailing slash: inside a git work tree the
// tracked files (`git ls-files --recurse-submodules` from the top level),
// their directories, the untracked files (`git ls-files --others
// --exclude-standard`, without the exclusion when ignored files are
// wanted) and theirs; elsewhere the walked files and their directories.
func mentionIndex(ctx context.Context, root string, ignored bool) ([]string, bool) {
	g := NewGit(root)
	top, err := g.run(ctx, "rev-parse", "--show-toplevel")
	if err == nil && top != "" {
		tg := NewGit(top)
		tracked, cut, err := tg.runRaw(ctx, 64<<20, "-c", "core.quotepath=false", "ls-files", "--recurse-submodules", "-z")
		if err == nil {
			args := []string{"-c", "core.quotepath=false", "ls-files", "--others", "--exclude-standard", "-z"}
			if ignored {
				args = []string{"-c", "core.quotepath=false", "ls-files", "--others", "-z"}
			}
			untracked, cut2, _ := tg.runRaw(ctx, 64<<20, args...)
			rel := func(raw []byte) []string {
				var out []string
				for _, p := range bytes.Split(raw, []byte{0}) {
					if len(p) == 0 {
						continue
					}
					abs := filepath.Join(top, filepath.FromSlash(string(p)))
					r, err := filepath.Rel(root, abs)
					if err != nil {
						continue
					}
					out = append(out, filepath.ToSlash(r))
				}
				return out
			}
			t, u := rel(tracked), rel(untracked)
			all := append(append(append(t, dirsOf(t)...), u...), dirsOf(u)...)
			return dedupe(all), cut || cut2
		}
	}
	files, cut, _ := walkFiles(ctx, root, DefaultMaxFiles, DefaultWalkBudget)
	return dedupe(append(files, dirsOf(files)...)), cut
}

// configDirs are the folders of a configuration root whose markdown
// files Claude Code adds to the "@" index (2.1.337 Qmd; live 2.1.346,
// captures cc-2.1.346/mention-outside-cwd: `@zzprobe` lists
// `<home>/.claude/skills/zzprobe/` and `.../zzprobe/SKILL.md`, while a
// file elsewhere outside the working directory is not offered).
var configDirs = []string{"commands", "agents", "output-styles", "skills", "workflows", "routines"}

// configIndexMax bounds the configuration files indexed.
const configIndexMax = 2000

// configIndex lists, with absolute paths, the markdown files under the
// configDirs of each root and the directories that hold them (up to the
// configDirs folder itself), directories with a trailing slash.
func configIndex(roots []string) []string {
	var files, dirs []string
	seen := map[string]bool{}
	for _, root := range roots {
		if root == "" || !filepath.IsAbs(root) {
			continue
		}
		for _, name := range configDirs {
			base := filepath.Join(root, name)
			_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					if d != nil && d.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
				if len(files) >= configIndexMax {
					return fs.SkipAll
				}
				if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
					return nil
				}
				files = append(files, filepath.ToSlash(path))
				for dir := filepath.Dir(path); len(dir) >= len(base); dir = filepath.Dir(dir) {
					if k := filepath.ToSlash(dir) + "/"; !seen[k] {
						seen[k] = true
						dirs = append(dirs, k)
					}
					if dir == base {
						break
					}
				}
				return nil
			})
		}
	}
	return append(files, dirs...)
}

// dirsOf lists the directories of paths (Claude Code's v): for each path
// its parent, then the parent's parents, each once, with a trailing slash.
func dirsOf(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		for d := filepath.ToSlash(filepath.Dir(p)); d != "." && d != "/" && d != "" && !seen[d]; d = filepath.ToSlash(filepath.Dir(d)) {
			seen[d] = true
			out = append(out, d+"/")
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	return out
}

func dedupe(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	out := paths[:0:0]
	for _, p := range paths {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// Claude Code's FileIndex scorer (2.1.339; its constants U, T, K, R, M,
// N, F, P).
const (
	fiScoreMatch     = 16 // per matched character
	fiBonusBoundary  = 8  // after / \ - _ . or a space
	fiBonusCamel     = 6  // an upper-case letter after a lower-case one
	fiBonusConsec    = 4  // a match right after the previous one
	fiBonusFirst     = 8  // a match at the first character
	fiPenaltyGapOpen = 3
	fiPenaltyGapExt  = 1
	fiMaxQuery       = 64
)

type fiEntry struct {
	orig, lower []rune
	letters     uint32 // a-z present in the path
	base        int    // where the base name starts (0: unknown)
	baseLetters uint32 // a-z present in the base name
}

func fiIndex(p string) fiEntry {
	orig := []rune(p)
	lowerS := strings.ToLower(p)
	lower := []rune(lowerS)
	e := fiEntry{orig: orig, lower: lower}
	var base int
	var bl uint32
	for i, r := range lower {
		switch {
		case r >= 'a' && r <= 'z':
			e.letters |= 1 << (r - 'a')
			bl |= 1 << (r - 'a')
		case (r == '/' || r == '\\') && i < len(lower)-1:
			base, bl = i+1, 0
		}
	}
	if len(lower) == len(orig) {
		e.base = base
	}
	e.baseLetters = bl
	return e
}

func runeIndex(s []rune, r rune, from int) int {
	for i := max(from, 0); i < len(s); i++ {
		if s[i] == r {
			return i
		}
	}
	return -1
}

type fiHit struct {
	idx      int
	score    int
	scanFrom int
}

// mentionSearch returns the best limit paths for query q, best first, as
// Claude Code's FileIndex.search ranks them (smart case, greedy
// left-to-right match, a second try inside the base name, ties in index
// order).
func mentionSearch(paths []string, q string, limit int) []string {
	if limit <= 0 || q == "" {
		return nil
	}
	smart := q != strings.ToLower(q)
	qr := []rune(q)
	if len(qr) > fiMaxQuery {
		qr = qr[:fiMaxQuery]
	}
	var qmask uint32
	for _, r := range qr {
		if r >= 'a' && r <= 'z' {
			qmask |= 1 << (r - 'a')
		}
	}
	o := len(qr)
	bound := o*(fiScoreMatch+fiBonusBoundary) + fiBonusFirst + 32
	pos := make([]int, o)
	alt := make([]int, o)
	var top []fiHit // ascending by score once full
	minScore := 0
	for l, p := range paths {
		e := fiIndex(p)
		if e.letters&qmask != qmask {
			continue
		}
		u := e.lower
		if smart {
			u = e.orig
		}
		h := runeIndex(u, qr[0], 0)
		if h < 0 {
			continue
		}
		pos[0] = h
		gaps, consec, prev := 0, 0, h
		ok := true
		for f := 1; f < o; f++ {
			h = runeIndex(u, qr[f], prev+1)
			if h < 0 {
				ok = false
				break
			}
			pos[f] = h
			if g := h - prev - 1; g == 0 {
				consec += fiBonusConsec
			} else {
				gaps += fiPenaltyGapOpen + g*fiPenaltyGapExt
			}
			prev = h
		}
		if !ok {
			continue
		}
		A := e.base
		altScore, hasAlt := 0, false
		if gaps > 0 && pos[0] < A && e.baseLetters&qmask == qmask {
			altScore, hasAlt = fiBaseMatch(u, qr, A, alt)
		}
		if len(top) == limit {
			best := consec - gaps
			if hasAlt && altScore > best {
				best = altScore
			}
			if bound+best <= minScore {
				continue
			}
		}
		score := consec - gaps + fiBonuses(e.orig, pos)
		scanFrom := 0
		if hasAlt {
			if f := altScore + fiBonuses(e.orig, alt); f >= score {
				score, scanFrom = f, A
			}
		}
		score += o*fiScoreMatch + max(0, 32-(len(e.lower)>>2))
		hit := fiHit{idx: l, score: score, scanFrom: scanFrom}
		switch {
		case len(top) < limit:
			top = append(top, hit)
			if len(top) == limit {
				sort.SliceStable(top, func(i, j int) bool { return top[i].score < top[j].score })
				minScore = top[0].score
			}
		case score > minScore:
			at := sort.Search(len(top), func(i int) bool { return top[i].score >= score })
			top = append(top[:at], append([]fiHit{hit}, top[at:]...)...)
			top = top[1:]
			minScore = top[0].score
		}
	}
	sort.SliceStable(top, func(i, j int) bool { return top[i].score > top[j].score })
	out := make([]string, len(top))
	for i, t := range top {
		out[i] = paths[t.idx]
	}
	return out
}

// fiBaseMatch is Claude Code's V: the match of q starting in the base
// name (from index base), with consecutive bonuses and gap penalties
// after the first character.
func fiBaseMatch(u, q []rune, base int, at []int) (int, bool) {
	score, prev := 0, base-1
	for c := range q {
		r := runeIndex(u, q[c], prev+1)
		if r < 0 {
			return 0, false
		}
		at[c] = r
		g := r - prev - 1
		if c > 0 {
			if g == 0 {
				score += fiBonusConsec
			} else {
				score -= fiPenaltyGapOpen + g*fiPenaltyGapExt
			}
		}
		prev = r
	}
	return score, true
}

// fiBonuses sums Claude Code's position bonus (X) over the matched
// positions of the path as written.
func fiBonuses(orig []rune, pos []int) int {
	s := 0
	for _, n := range pos {
		switch {
		case n == 0:
			s += fiBonusFirst
		case n >= len(orig):
		case fiBoundary(orig[n-1]):
			s += fiBonusBoundary
		case orig[n-1] >= 'a' && orig[n-1] <= 'z' && orig[n] >= 'A' && orig[n] <= 'Z':
			s += fiBonusCamel
		}
	}
	return s
}

func fiBoundary(r rune) bool {
	switch r {
	case '/', '\\', '-', '_', '.', ' ':
		return true
	}
	return false
}

// pathCompletions is Claude Code's path completion of an "@" query (sZ):
// the directory the query names, the entries whose name starts with its
// last segment (any case), hidden ones left out, directories first then
// by name; each path is the query's directory part as typed and the
// name: Claude Code 2.1.351 keeps a leading "./" (live capture
// cc-2.1.351/probe-tui, D347-40), so the inserted "@./dir/" stays a path
// query and the list goes on with the directory's entries.
func (w *Workspace) pathCompletions(opts ListOptions) ListResult {
	limit := opts.Limit
	if limit <= 0 || limit > pathLimit {
		limit = pathLimit
	}
	q := opts.Query
	root := w.Root()
	var dir, prefix string
	switch {
	case q == "":
		dir = root
	default:
		abs := expandHome(q)
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		if strings.HasSuffix(q, "/") {
			dir = filepath.Clean(abs)
		} else {
			dir, prefix = filepath.Dir(filepath.Clean(abs)), filepath.Base(q)
		}
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return listResult(nil)
	}
	type ent struct {
		name string
		dir  bool
	}
	var es []ent
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		es = append(es, ent{e.Name(), e.IsDir()})
	}
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].dir != es[j].dir {
			return es[i].dir
		}
		return localeLess(es[i].name, es[j].name)
	})
	lead := ""
	if i := strings.LastIndex(q, "/"); i >= 0 {
		lead = q[:i+1]
	}
	lp := strings.ToLower(prefix)
	var out []FileEntry
	for _, e := range es {
		if !strings.HasPrefix(strings.ToLower(e.name), lp) {
			continue
		}
		if len(out) == limit {
			break
		}
		kind := KindFile
		if e.dir {
			kind = KindDir
		}
		out = append(out, FileEntry{Path: lead + e.name, Kind: kind})
	}
	return listResult(out)
}

// localeLess approximates JavaScript's localeCompare (ICU root
// collation) for file names: punctuation before digits before letters,
// letters without regard to case first, lower case before upper case on
// a tie.
func localeLess(a, b string) bool {
	if c := compareKeys(a, b, true); c != 0 {
		return c < 0
	}
	if c := compareKeys(a, b, false); c != 0 {
		return c < 0
	}
	return a < b
}

// icuPunct is the root collation order of ASCII punctuation and symbols.
const icuPunct = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

func collationKey(r rune, fold bool) (int, rune) {
	switch {
	case unicode.IsSpace(r):
		return 0, r
	case strings.ContainsRune(icuPunct, r):
		return 1, rune(strings.IndexRune(icuPunct, r))
	case unicode.IsDigit(r):
		return 2, r
	case unicode.IsLetter(r):
		if fold {
			return 3, unicode.ToLower(r)
		}
		if unicode.IsUpper(r) {
			return 3, 1 // upper after lower on the case level
		}
		return 3, 0
	}
	return 4, r
}

func compareKeys(a, b string, fold bool) int {
	for a != "" && b != "" {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		ga, ka := collationKey(ra, fold)
		gb, kb := collationKey(rb, fold)
		if ga != gb {
			return ga - gb
		}
		if ka != kb {
			if ka < kb {
				return -1
			}
			return 1
		}
		a, b = a[na:], b[nb:]
	}
	return len(a) - len(b)
}
