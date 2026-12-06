package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// searchText is Claude Code's Grep (2.1.336) under sxh's name: the same
// input (pattern, path, glob, type, output_mode, -A/-B/-C/context, -n,
// -i, -o, multiline, head_limit, offset), the same defaults and the same
// output texts. Claude Code runs ripgrep; sxh searches in Go with
// ripgrep's rules (grep_ignore.go), so it needs no rg binary. See
// docs/cc-parity/edit-grep.md for the remaining differences.
type searchText struct{ ws *workspace.Workspace }

// grepDefaultHeadLimit is Claude Code's default head_limit (Wzn).
const grepDefaultHeadLimit = 250

// grepMaxColumns is ripgrep's --max-columns as Claude Code sets it: a
// longer line is replaced by a note.
const grepMaxColumns = 500

// grepTimedOut prefixes a result the search could not finish (Claude
// Code ZUe).
const grepTimedOut = "The search stopped before it finished, most likely at its time limit, so these results are incomplete: more matches may exist. Search a more specific path or pattern."

func (t *searchText) Definition() tools.Definition {
	return tools.Definition{
		Name: "search_text",
		Description: "A powerful search tool built on ripgrep's rules\n" +
			"  Usage:\n" +
			"  - ALWAYS use search_text for search tasks. NEVER invoke `grep` or `rg` as an execute_shell command. The search_text tool has been optimized for correct permissions and access.\n" +
			"  - Supports full regex syntax (e.g., \"log.*Error\", \"function\\s+\\w+\")\n" +
			"  - Filter files with glob parameter (e.g., \"*.js\", \"**/*.tsx\") or type parameter (e.g., \"js\", \"py\", \"rust\")\n" +
			"  - Output modes: \"content\" shows matching lines, \"files_with_matches\" shows only file paths (default), \"count\" shows match counts\n" +
			"  - Pattern syntax: Uses ripgrep (not grep) - literal braces need escaping (use `interface\\{\\}` to find `interface{}` in Go code)\n" +
			"  - Multiline matching: By default patterns match within single lines only. For cross-line patterns like `struct \\{[\\s\\S]*?field`, use `multiline: true`\n" +
			"  - path is relative to the workspace root or absolute; searching outside the workspace and its additional directories asks the user for permission unless the permission mode or rules allow it.\n",
		InputSchema: schema(`{` +
			`"pattern":{"type":"string","description":"The regular expression pattern to search for in file contents"},` +
			`"path":{"type":"string","description":"File or directory to search in (rg PATH). Defaults to the workspace root. Relative to the workspace root, or absolute."},` +
			`"glob":{"type":"string","description":"Glob pattern to filter files (e.g. \"*.js\", \"*.{ts,tsx}\") - maps to rg --glob"},` +
			`"output_mode":{"type":"string","enum":["content","files_with_matches","count"],"description":"Output mode: \"content\" shows matching lines (supports -A/-B/-C context, -n line numbers, head_limit), \"files_with_matches\" shows file paths (supports head_limit), \"count\" shows match counts (supports head_limit). Defaults to \"files_with_matches\"."},` +
			`"-B":{"type":"number","description":"Number of lines to show before each match (rg -B). Requires output_mode: \"content\", ignored otherwise."},` +
			`"-A":{"type":"number","description":"Number of lines to show after each match (rg -A). Requires output_mode: \"content\", ignored otherwise."},` +
			`"-C":{"type":"number","description":"Alias for context."},` +
			`"context":{"type":"number","description":"Number of lines to show before and after each match (rg -C). Requires output_mode: \"content\", ignored otherwise."},` +
			`"-n":{"type":"boolean","description":"Show line numbers in output (rg -n). Requires output_mode: \"content\", ignored otherwise. Defaults to true."},` +
			`"-i":{"type":"boolean","description":"Case insensitive search (rg -i)"},` +
			`"-o":{"type":"boolean","description":"Print only the matched (non-empty) parts of each matching line, one match per output line (rg -o / --only-matching). Requires output_mode: \"content\", ignored otherwise. Defaults to false."},` +
			`"type":{"type":"string","description":"File type to search (rg --type). Common types: js, py, rust, go, java, etc. More efficient than glob for standard file types."},` +
			`"head_limit":{"type":"number","description":"Limit output to first N lines/entries, equivalent to \"| head -N\". Works across all output modes: content (limits output lines), files_with_matches (limits file paths), count (limits count entries). Defaults to 250 when unspecified. Pass 0 for unlimited (use sparingly — large result sets waste context)."},` +
			`"offset":{"type":"number","description":"Skip first N lines/entries before applying head_limit, equivalent to \"| tail -n +N | head -N\". Works across all output modes. Defaults to 0."},` +
			`"multiline":{"type":"boolean","description":"Enable multiline mode where . matches newlines and patterns can span lines (rg -U --multiline-dotall). Default: false."},` +
			`"query":{"type":"string","description":"Deprecated: use pattern. A literal string to search for (a regular expression with regex: true)."},` +
			`"regex":{"type":"boolean","description":"Deprecated, with query only: query is a regular expression."},` +
			`"max_hits":{"type":"number","description":"Deprecated: use head_limit."}` +
			`}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "pattern",
	}
}

// flexInt is a number given as a JSON number or a numeric string (Claude
// Code's schema coerces both).
type flexInt struct {
	v   int
	set bool
	bad string // what was given, when it is not a whole number
}

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		return nil
	}
	f.set = true
	if uq, err := strconv.Unquote(s); err == nil {
		s = strings.TrimSpace(uq)
	}
	if n, err := strconv.Atoi(s); err == nil {
		f.v = n
		return nil
	}
	if x, err := strconv.ParseFloat(s, 64); err == nil && x == float64(int(x)) {
		f.v = int(x)
		return nil
	}
	f.bad = s
	return nil
}

// flexBool is a boolean given as a JSON boolean or "true"/"false".
type flexBool struct{ v, set bool }

func (f *flexBool) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		return nil
	}
	if uq, err := strconv.Unquote(s); err == nil {
		s = uq
	}
	v, err := strconv.ParseBool(s)
	if err != nil {
		return fmt.Errorf("expected a boolean, got %s", string(b))
	}
	f.v, f.set = v, true
	return nil
}

type grepArgs struct {
	Pattern    string   `json:"pattern"`
	Path       string   `json:"path"`
	Glob       string   `json:"glob"`
	OutputMode string   `json:"output_mode"`
	B          flexInt  `json:"-B"`
	A          flexInt  `json:"-A"`
	C          flexInt  `json:"-C"`
	Context    flexInt  `json:"context"`
	N          flexBool `json:"-n"`
	I          flexBool `json:"-i"`
	O          flexBool `json:"-o"`
	Type       string   `json:"type"`
	HeadLimit  flexInt  `json:"head_limit"`
	Offset     flexInt  `json:"offset"`
	Multiline  flexBool `json:"multiline"`
	// The parameters of sxh's search_text before 0.1.7, still taken:
	// query is a literal (a regular expression with regex: true) whose
	// default output is "content"; max_hits is head_limit.
	Query   string   `json:"query"`
	Regex   flexBool `json:"regex"`
	MaxHits flexInt  `json:"max_hits"`
}

func (t *searchText) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a grepArgs
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	fail := func(msg string) (tools.Result, error) { return tools.Result{Output: msg, IsError: true}, nil }
	if a.Pattern == "" && a.Query != "" {
		a.Pattern = a.Query
		if !a.Regex.v {
			a.Pattern = regexp.QuoteMeta(a.Query)
		}
		if a.OutputMode == "" {
			a.OutputMode = "content"
		}
	}
	if a.Pattern == "" {
		return tools.Result{}, fmt.Errorf("pattern is required")
	}
	if !a.HeadLimit.set && a.MaxHits.set {
		a.HeadLimit = a.MaxHits
	}
	switch a.OutputMode {
	case "":
		a.OutputMode = "files_with_matches"
	case "content", "files_with_matches", "count":
	default:
		return fail(fmt.Sprintf(`output_mode must be "content", "files_with_matches" or "count", got %q.`, a.OutputMode))
	}
	for _, f := range []struct {
		name string
		v    flexInt
	}{{"head_limit", a.HeadLimit}, {"offset", a.Offset}} {
		if f.v.set && (f.v.bad != "" || f.v.v < 0) {
			got := f.v.bad
			if got == "" {
				got = strconv.Itoa(f.v.v)
			}
			msg := fmt.Sprintf("%s must be a whole number of 0 or more, got %s.", f.name, got)
			if f.name == "head_limit" {
				msg += " Pass 0 for unlimited."
			}
			return fail(msg)
		}
	}
	for _, f := range []flexInt{a.A, a.B, a.C, a.Context} {
		if f.set && (f.bad != "" || f.v < 0) {
			return fail("-A, -B, -C and context must be whole numbers of 0 or more.")
		}
	}

	loc, err := reach(ctx, t.ws, a.Path)
	if err != nil {
		return fail(err.Error())
	}
	st, err := os.Stat(loc.Real)
	if err != nil {
		shown := a.Path
		if shown == "" {
			shown = loc.Abs
		}
		return fail(fmt.Sprintf("Path does not exist: %s. Note: your current working directory is %s.", shown, t.ws.Root()))
	}

	flags := "(?m)"
	if a.I.v {
		flags = "(?mi)"
	}
	if a.Multiline.v {
		flags = strings.TrimSuffix(flags, ")") + "s)"
	}
	re, err := regexp.Compile(flags + a.Pattern)
	if err != nil {
		return fail("regex parse error: " + strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	var types []*regexp.Regexp
	if a.Type != "" {
		var ok bool
		if types, ok = compileType(a.Type); !ok {
			return fail(fmt.Sprintf("unrecognized file type: %s", a.Type))
		}
	}

	g := &grepRun{
		ws: t.ws, re: re, multiline: a.Multiline.v, mode: a.OutputMode,
		onlyMatching: a.O.v && a.OutputMode == "content",
		lineNumbers:  !a.N.set || a.N.v,
		baseAbs:      loc.Abs, baseReal: loc.Real, isDir: st.IsDir(),
	}
	if a.OutputMode == "content" {
		g.before, g.after, g.breaks = contextOf(a)
	}
	var files []string
	if g.isDir {
		files, g.timedOut = walkSearch(ctx, loc.Real, newOverrides(loc.Real, splitGlobs(a.Glob)), types)
	} else {
		files = []string{loc.Real}
	}
	for _, f := range files {
		if ctx.Err() != nil {
			g.timedOut = true
			break
		}
		g.searchFile(f, !g.isDir)
	}

	headLimit := grepDefaultHeadLimit
	unlimited := a.HeadLimit.set && a.HeadLimit.v == 0
	if a.HeadLimit.set && a.HeadLimit.v > 0 {
		headLimit = a.HeadLimit.v
	}
	offset := 0
	if a.Offset.set {
		offset = a.Offset.v
	}
	out, data := g.render(headLimit, unlimited, offset)
	if g.timedOut {
		out = grepTimedOut + "\n" + out
		data["timed_out"] = true
	}
	return tools.Result{Output: out, Data: data}, nil
}

// contextOf returns the context lines of a content search as Claude Code
// passes them to rg: context, else -C, as -C; without one (or with 0),
// -B and -A. breaks: any of them is above 0 ("--" between groups).
func contextOf(a grepArgs) (before, after int, breaks bool) {
	var lo *int
	if a.Context.set && a.Context.v != 0 {
		lo = &a.Context.v
	} else if a.C.set {
		lo = &a.C.v
	} else if a.Context.set {
		lo = &a.Context.v
	}
	if lo != nil {
		before, after = *lo, *lo
	}
	if lo == nil || *lo == 0 {
		if a.B.set {
			before = a.B.v
		}
		if a.A.set {
			after = a.A.v
		}
	}
	for _, f := range []flexInt{a.Context, a.C, a.B, a.A} {
		if f.set && f.v > 0 {
			breaks = true
		}
	}
	return before, after, breaks
}

// splitGlobs splits a glob parameter as Claude Code does before passing
// each part to rg --glob: on white space, then on commas outside braces.
func splitGlobs(glob string) []string {
	var out []string
	for _, part := range strings.Fields(glob) {
		if strings.Contains(part, "{") && strings.Contains(part, "}") {
			depth, start := 0, 0
			for i := 0; i < len(part); i++ {
				switch part[i] {
				case '\\':
					i++
				case '[':
					if j := strings.IndexByte(part[i+1:], ']'); j >= 0 {
						i += j + 1
					}
				case '{':
					depth++
				case '}':
					if depth > 0 {
						depth--
					}
				case ',':
					if depth == 0 {
						out = append(out, part[start:i])
						start = i + 1
					}
				}
			}
			out = append(out, part[start:])
		} else {
			for _, p := range strings.Split(part, ",") {
				if p != "" {
					out = append(out, p)
				}
			}
		}
	}
	var kept []string
	for _, p := range out {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return kept
}

// walkSearch lists the files below root that rg would search: overrides,
// ignore files and the type filter (grep_ignore.go); hidden files
// included, symbolic links not followed. timedOut: ctx ended the walk.
func walkSearch(ctx context.Context, root string, overrides *globSet, types []*regexp.Regexp) (files []string, timedOut bool) {
	tree := newIgnoreTree()
	n := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if n++; n%256 == 0 && ctx.Err() != nil {
			timedOut = true
			return filepath.SkipAll
		}
		if p == root {
			return nil
		}
		isDir := d.IsDir()
		if !isDir && !d.Type().IsRegular() {
			return nil // symbolic links, devices, sockets
		}
		keep := true
		switch overrides.overrideMatch(p, isDir) {
		case matchIgnore:
			keep = false
		case matchWhitelist:
		default:
			if tree.ignored(p, filepath.Dir(p), isDir) == matchIgnore {
				keep = false
			} else if typeMatch(types, d.Name(), isDir) == matchIgnore {
				keep = false
			}
		}
		if !keep {
			if isDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !isDir {
			files = append(files, p)
		}
		return nil
	})
	return files, timedOut
}

// grepLine is one output line of a content search.
type grepLine struct {
	n     int    // line number (1-based)
	text  string // the line, or the matched part with -o
	match bool   // a matching line (else context)
	gap   bool   // "--": a break between groups
}

// grepFile is the result of one file.
type grepFile struct {
	shown string // the path as reported
	abs   string
	lines []grepLine // content mode
	count int        // matching lines (count mode)
}

// grepRun is one search_text call.
type grepRun struct {
	ws                *workspace.Workspace
	re                *regexp.Regexp
	multiline         bool
	mode              string
	onlyMatching      bool
	lineNumbers       bool
	before, after     int
	breaks            bool
	baseAbs, baseReal string
	isDir             bool
	timedOut          bool
	files             []grepFile
}

// shownPath names a file of the search as Claude Code does: relative to
// the working directory (the workspace root) when below it, else
// absolute; under the path as the model gave it (not its symlink-free
// form).
func (g *grepRun) shownPath(real string) string {
	abs := g.baseAbs
	if rel, err := filepath.Rel(g.baseReal, real); err == nil && rel != "." {
		abs = filepath.Join(g.baseAbs, rel)
	}
	return g.ws.DisplayPath(abs)
}

// lineStarts returns the byte offset of the start of every line.
func lineStarts(data []byte) []int {
	starts := []int{0}
	for i, c := range data {
		if c == '\n' && i+1 < len(data) {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// lineOf returns the 0-based line holding byte offset off.
func lineOf(starts []int, off int) int {
	return sort.Search(len(starts), func(i int) bool { return starts[i] > off }) - 1
}

// searchFile searches one file. explicit: the path given was this file
// (rg searches a binary file given by name, and reports it).
func (g *grepRun) searchFile(path string, explicit bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	nul := bytes.IndexByte(data, 0)
	if nul >= 0 && !explicit {
		return // binary (rg quits a file at its first NUL byte)
	}
	starts := lineStarts(data)
	if len(data) == 0 {
		starts = nil
	}
	lineText := func(i int) string {
		end := len(data)
		if i+1 < len(starts) {
			end = starts[i+1] - 1
		} else if end > 0 && data[end-1] == '\n' {
			end--
		}
		return string(data[starts[i]:end])
	}
	// Matching lines, and the matched parts (for -o).
	matched := map[int]bool{}
	type part struct {
		line int
		text string
	}
	var parts []part
	count := 0
	if g.multiline {
		for _, m := range g.re.FindAllIndex(data, -1) {
			if len(starts) == 0 {
				break
			}
			first := lineOf(starts, m[0])
			last := first
			if m[1] > m[0] {
				last = lineOf(starts, m[1]-1)
			}
			if !matched[first] {
				count++
			}
			for l := first; l <= last; l++ {
				matched[l] = true
			}
			if m[1] > m[0] {
				for j, s := range strings.Split(string(data[m[0]:m[1]]), "\n") {
					parts = append(parts, part{first + j, strings.TrimRight(s, "\r")})
				}
			}
		}
	} else {
		for i := range starts {
			text := lineText(i)
			if !g.re.MatchString(text) {
				continue
			}
			matched[i] = true
			count++
			if g.onlyMatching {
				for _, m := range g.re.FindAllString(text, -1) {
					if m != "" {
						parts = append(parts, part{i, strings.TrimRight(m, "\r")})
					}
				}
			}
		}
	}
	if count == 0 {
		return
	}
	f := grepFile{shown: g.shownPath(path), abs: path, count: count}
	if g.mode == "content" {
		if nul >= 0 {
			f.lines = []grepLine{{text: fmt.Sprintf(`binary file matches (found "\0" byte around offset %d)`, nul), match: true, n: -1}}
		} else if g.onlyMatching {
			for _, p := range parts {
				f.lines = append(f.lines, grepLine{n: p.line + 1, text: omitLong(p.text, true), match: true})
			}
		} else {
			include := map[int]bool{}
			for l := range matched {
				for c := max(0, l-g.before); c <= min(len(starts)-1, l+g.after); c++ {
					include[c] = true
				}
			}
			prev := -2
			for i := range starts {
				if !include[i] {
					continue
				}
				if g.breaks && prev >= 0 && i > prev+1 {
					f.lines = append(f.lines, grepLine{gap: true})
				}
				text := strings.TrimRight(lineText(i), "\r")
				f.lines = append(f.lines, grepLine{n: i + 1, text: omitLong(text, matched[i]), match: matched[i]})
				prev = i
			}
		}
	}
	g.files = append(g.files, f)
}

// omitLong replaces a line longer than ripgrep's --max-columns (counted
// as Claude Code counts it, in UTF-16 units) by Claude Code's note.
func omitLong(s string, match bool) string {
	if utf16Len(s) <= grepMaxColumns {
		return s
	}
	if match {
		return "[Omitted long matching line]"
	}
	return "[Omitted long context line]"
}

// utf16Len is the JavaScript length of s.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// paginate keeps limit entries from offset (Claude Code Gwt); limited is
// true when entries were left out after the page.
func paginate[T any](items []T, limit int, unlimited bool, offset int) (page []T, limited bool) {
	if offset > len(items) {
		offset = len(items)
	}
	if unlimited {
		return items[offset:], false
	}
	end := offset + limit
	if end >= len(items) {
		return items[offset:], false
	}
	return items[offset:end], true
}

// paginationNote is Claude Code's qwt: "limit: N" when the page was cut,
// "offset: N" when one was given.
func paginationNote(limit int, limited bool, offset int) string {
	var parts []string
	if limited {
		parts = append(parts, fmt.Sprintf("limit: %d", limit))
	}
	if offset > 0 {
		parts = append(parts, fmt.Sprintf("offset: %d", offset))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// render builds Claude Code's result text for the output mode.
func (g *grepRun) render(limit int, unlimited bool, offset int) (string, map[string]any) {
	data := map[string]any{"mode": g.mode}
	switch g.mode {
	case "content":
		sort.SliceStable(g.files, func(i, j int) bool { return g.files[i].shown < g.files[j].shown })
		var all []string
		for _, f := range g.files {
			if g.breaks && len(all) > 0 && len(f.lines) > 0 && all[len(all)-1] != "--" {
				all = append(all, "--")
			}
			for _, l := range f.lines {
				all = append(all, g.contentLine(f, l))
			}
		}
		page, limited := paginate(all, limit, unlimited, offset)
		data["num_lines"], data["total_lines"], data["count"] = len(page), len(all), len(page)
		text := strings.Join(page, "\n")
		if text == "" {
			text = "No matches found"
			if offset > 0 && len(all) > 0 {
				text = "No entries at this offset"
			}
		}
		if note := paginationNote(limit, limited, offset); note != "" {
			text += "\n[Showing results with pagination = " + note + "]"
		}
		return text, data
	case "count":
		sort.SliceStable(g.files, func(i, j int) bool { return g.files[i].shown < g.files[j].shown })
		var all []string
		matches := 0
		for _, f := range g.files {
			all = append(all, fmt.Sprintf("%s:%d", f.shown, f.count))
			matches += f.count
		}
		page, limited := paginate(all, limit, unlimited, offset)
		data["num_matches"], data["num_files"], data["count"] = matches, len(g.files), matches
		text := strings.Join(page, "\n")
		if text == "" {
			text = "No matches found"
			if matches > 0 {
				text = "No entries at this offset"
			}
		}
		text += fmt.Sprintf("\nFound %d total %s across %d %s.", matches, plural(matches, "occurrence", "occurrences"), len(g.files), plural(len(g.files), "file", "files"))
		if note := paginationNote(limit, limited, offset); note != "" {
			text += " with pagination = " + note
		}
		return text, data
	}
	// files_with_matches: the newest first (modification time), then by
	// path.
	type entry struct {
		shown string
		mtime int64
	}
	all := make([]entry, 0, len(g.files))
	for _, f := range g.files {
		e := entry{shown: f.shown}
		if st, err := os.Stat(f.abs); err == nil {
			e.mtime = st.ModTime().UnixNano()
		}
		all = append(all, e)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].mtime != all[j].mtime {
			return all[i].mtime > all[j].mtime
		}
		return all[i].shown < all[j].shown
	})
	page, limited := paginate(all, limit, unlimited, offset)
	data["num_files"], data["total_files"], data["count"] = len(page), len(all), len(page)
	note := paginationNote(limit, limited, offset)
	if len(page) == 0 {
		if offset > 0 && len(all) > 0 {
			return "No entries at this offset. [Showing results with pagination = " + note + "]", data
		}
		return "No files found", data
	}
	names := make([]string, len(page))
	for i, e := range page {
		names[i] = e.shown
	}
	head := fmt.Sprintf("Found %d %s", len(page), plural(len(page), "file", "files"))
	if note != "" {
		head += " " + note
	}
	return head + "\n" + strings.Join(names, "\n"), data
}

// contentLine formats one line as Claude Code shows rg's: "path:N:text"
// for a match, "path-N-text" for context ("path:text" without -n); a
// search of one file leaves the path out.
func (g *grepRun) contentLine(f grepFile, l grepLine) string {
	if l.gap {
		return "--"
	}
	sep := "-"
	if l.match {
		sep = ":"
	}
	body := l.text
	if l.n > 0 && g.lineNumbers {
		body = strconv.Itoa(l.n) + sep + l.text
	}
	if !g.isDir {
		return body
	}
	return f.shown + sep + body
}

// Summary implements tools.Summarizer.
func (t *searchText) Summary(input json.RawMessage) string {
	var a struct {
		Pattern string `json:"pattern"`
		Query   string `json:"query"`
		Path    string `json:"path"`
	}
	_ = json.Unmarshal(input, &a)
	p := a.Pattern
	if p == "" {
		p = a.Query
	}
	if a.Path != "" {
		return fmt.Sprintf("%s in %s", p, a.Path)
	}
	return p
}
