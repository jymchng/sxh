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
	"regexp/syntax"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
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

func (t *searchText) Definition() tools.Definition {
	return tools.Definition{
		Name:        "Grep",
		Description: ClaudeCodeDescription("Grep"),
		InputSchema: ClaudeCodeSchema("Grep"),
		Effects:     []tools.Effect{tools.EffectRead},
		// Claude Code 2.1.351 runs a response's reads at the same time
		// (parity harness parallel.stream-json: the second Read's result
		// came first).
		ConcurrencySafe: true,
		ResourceKey:     "pattern",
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
	// The parameters of sxh's Grep before 0.1.7, still taken:
	// query is a literal (a regular expression with regex: true) whose
	// default output is "content"; max_hits is head_limit.
	Query   string   `json:"query"`
	Regex   flexBool `json:"regex"`
	MaxHits flexInt  `json:"max_hits"`
}

// Validate implements tools.Validator: Claude Code's Grep checks
// head_limit and offset, and refuses a device or process file, before
// asking for permission (2.1.358, live: the refusals come in
// <tool_use_error> tags).
func (t *searchText) Validate(_ context.Context, input json.RawMessage) string {
	var a grepArgs
	if err := arg(input, &a); err != nil {
		return ""
	}
	if !a.HeadLimit.set && a.MaxHits.set {
		a.HeadLimit = a.MaxHits
	}
	if msg := grepLimitRefusal(a); msg != "" {
		return msg
	}
	if a.Path != "" {
		abs := t.ws.Locate(a.Path).Abs
		if msg := deviceRefusal(a.Path, abs); msg != "" {
			return msg
		}
	}
	return ""
}

// grepLimitRefusal is Claude Code's refusal of a head_limit or offset
// that is not a whole number of 0 or more.
func grepLimitRefusal(a grepArgs) string {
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
			return msg
		}
	}
	return ""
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
	// An empty pattern matches every line (Claude Code 2.1.358, live:
	// `pattern: ""` lists every file).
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
	if msg := grepLimitRefusal(a); msg != "" {
		return fail(msg)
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
	re, src, refusal := compileGrepPattern(flags, a.Pattern, a.Multiline.v)
	if re == nil {
		return fail(refusal)
	}
	if a.Multiline.v {
		// Claude Code 2.1.346: `$` also matches at the end of a CRLF
		// line. A line search drops the "\r" before matching; a
		// multiline search sees the whole file, so `$` allows it.
		if crlf, cerr := regexp.Compile(crlfEndOfLine(src)); cerr == nil {
			re = crlf
		}
	}
	var types []*regexp.Regexp
	if a.Type != "" {
		var ok bool
		if types, ok = compileType(a.Type); !ok {
			return fail(grepRejected + "rg: unrecognized file type: " + a.Type)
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
	// The search has a time limit of its own, as Claude Code's rg has.
	limit := grepTimeLimit(netx.LookupFor(ctx))
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var files []string
	globs := splitGlobs(a.Glob)
	for _, glob := range globs {
		if bad := checkGlob(glob); bad != "" {
			return fail(bad)
		}
	}
	if g.isDir {
		files, g.timedOut = walkSearch(ctx, loc.Real, newOverrides(loc.Real, globs), types)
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
	if g.timedOut && len(g.files) == 0 {
		return cutShort(parent, limit, false, "", nil), nil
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
	// What was counted, for clients (the print stream's tool_use_result).
	search := map[string]any{}
	for k, v := range data {
		search[k] = v
	}
	data["search"] = search
	if g.timedOut {
		return cutShort(parent, limit, true, out, data), nil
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

// Grep's time limit (Claude Code 2.1.337, _tr): 20 seconds, 60 under
// WSL; CLAUDE_CODE_GLOB_TIMEOUT_SECONDS sets it, up to 10 minutes.
const (
	grepTimeDefault = 20 * time.Second
	grepTimeWSL     = 60 * time.Second
	grepTimeMax     = 10 * time.Minute
	envGlobTimeout  = "CLAUDE_CODE_GLOB_TIMEOUT_SECONDS"
)

func grepTimeLimit(lookup netx.Lookup) time.Duration {
	if lookup != nil {
		if v, ok := lookup(envGlobTimeout); ok {
			if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && n > 0 {
				return min(time.Duration(n*float64(time.Second)), grepTimeMax)
			}
		}
		if v, ok := lookup("WSL_DISTRO_NAME"); ok && v != "" {
			return grepTimeWSL
		}
	}
	return grepTimeDefault
}

// grepRun is one Grep call.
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

// crlfEndOfLine rewrites every end-of-line assertion of pattern to
// allow a carriage return before it (ripgrep's --crlf: `$` becomes
// `\r?$`). A pattern that does not parse is returned unchanged.
func crlfEndOfLine(pattern string) string {
	tree, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return pattern
	}
	var walk func(re *syntax.Regexp) *syntax.Regexp
	walk = func(re *syntax.Regexp) *syntax.Regexp {
		for i, sub := range re.Sub {
			re.Sub[i] = walk(sub)
		}
		if re.Op != syntax.OpEndLine {
			return re
		}
		cr := &syntax.Regexp{Op: syntax.OpLiteral, Rune: []rune{'\r'}}
		opt := &syntax.Regexp{Op: syntax.OpQuest, Sub: []*syntax.Regexp{cr}}
		return &syntax.Regexp{Op: syntax.OpConcat, Sub: []*syntax.Regexp{opt, re}}
	}
	return walk(tree).String()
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
	// As ripgrep, which reads UTF-16 behind its byte-order mark as text
	// (Claude Code 2.1.358, live: a match in a UTF-16LE file is "1:hi").
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		data = []byte(decodeUTF16LE(data[2:]))
	} else if len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF {
		swapped := make([]byte, len(data)-2)
		for i := 0; i+1 < len(swapped); i += 2 {
			swapped[i], swapped[i+1] = data[i+3], data[i+2]
		}
		data = []byte(decodeUTF16LE(swapped))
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
			// As ripgrep with --crlf: the "\r" of a CRLF line end is
			// not part of the line, so `$` matches before it.
			text := strings.TrimSuffix(lineText(i), "\r")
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
			text += "\n\n[Showing results with pagination = " + note + "]"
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
		text += fmt.Sprintf("\n\nFound %d total %s across %d %s.", matches, plural(matches, "occurrence", "occurrences"), len(g.files), plural(len(g.files), "file", "files"))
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
