package builtin

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The file selection of Grep, as ripgrep makes it for Claude
// Code's Grep (rg --hidden --no-follow --glob '!.git' ...): ripgrep's
// ignore rules (the Rust ignore crate) re-implemented, so sxh needs no
// rg binary. Precedence, as the crate's Ignore::matched gives it:
//
//  1. --glob overrides (Grep's glob, and the VCS folders): the
//     last glob that matches decides (a "!" glob excludes, another one
//     includes, even an ignored file); with an including glob given, a
//     file that matches none is left out;
//  2. ignore files, the deepest folder first: .rgignore, then .ignore,
//     then .gitignore, then .git/info/exclude, then the global git
//     excludes file. The git files count only inside a git work tree
//     (a folder with .git, or one below it), and only up to its root;
//     ignore files of the folders above the searched one count too;
//  3. the type filter (Grep's type);
//
// hidden files are searched (--hidden) and symbolic links are not
// followed (--no-follow).

// vcsDirs are the folders Claude Code's Grep always leaves out (its
// --glob '!<dir>' list).
var vcsDirs = []string{".git", ".svn", ".hg", ".bzr", ".jj", ".sl"}

// matchResult is the verdict of one matcher.
type matchResult int

const (
	matchNone matchResult = iota
	matchIgnore
	matchWhitelist
)

// globRule is one gitignore-style pattern.
type globRule struct {
	re      *regexp.Regexp
	negate  bool // "!" pattern
	dirOnly bool // trailing "/"
}

// globSet is the patterns of one ignore file, or the --glob overrides,
// matched against paths relative to base.
type globSet struct {
	base       string
	rules      []globRule
	whitelists int // override sets: non-negated globs
}

// parseGitignoreLine compiles one line of an ignore file (or one glob);
// ok is false for blank lines, comments and patterns that do not
// compile.
func parseGitignoreLine(line string) (globRule, bool) {
	line = strings.TrimSuffix(line, "\r")
	// Trailing spaces are dropped unless escaped.
	for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, "\\ ") {
		line = line[:len(line)-1]
	}
	if line == "" || strings.HasPrefix(line, "#") {
		return globRule{}, false
	}
	var r globRule
	if strings.HasPrefix(line, "!") {
		r.negate = true
		line = line[1:]
	} else if strings.HasPrefix(line, "\\!") || strings.HasPrefix(line, "\\#") {
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") && !strings.HasSuffix(line, "\\/") {
		r.dirOnly = true
		line = strings.TrimSuffix(line, "/")
	}
	if line == "" {
		return globRule{}, false
	}
	// A pattern with a slash before its end is anchored to the base; one
	// without matches a name at any depth.
	if strings.Contains(line, "/") {
		line = strings.TrimPrefix(line, "/")
	} else if !strings.HasPrefix(line, "**") {
		line = "**/" + line
	}
	src, err := globToRegexp(line)
	if err != nil {
		return globRule{}, false
	}
	re, err := regexp.Compile("^" + src + "$")
	if err != nil {
		return globRule{}, false
	}
	r.re = re
	return r, true
}

// checkGlob returns the refusal of a glob ripgrep does not take, "" for
// one it takes.
func checkGlob(glob string) string {
	line := strings.TrimPrefix(strings.TrimRight(glob, " "), "!")
	if _, err := globToRegexp(line); err != nil {
		return fmt.Sprintf("%srg: error parsing glob '%s': %v", grepRejected, glob, err)
	}
	return ""
}

// globToRegexp translates a glob (globset syntax, with literal
// separators: "*" and "?" stop at "/", "**" crosses folders, "[...]"
// classes, "{a,b}" alternatives, "\" escapes) into a regular expression.
func globToRegexp(g string) (string, error) {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(g); i++ {
		c := g[i]
		switch c {
		case '*':
			if i+1 < len(g) && g[i+1] == '*' {
				atStart := i == 0 || g[i-1] == '/'
				j := i + 2
				switch {
				case atStart && j == len(g):
					b.WriteString(".*")
				case atStart && g[j] == '/':
					b.WriteString("(?:.*/)?")
					j++
				default:
					b.WriteString("[^/]*")
				}
				i = j - 1
				continue
			}
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		case '[':
			j := i + 1
			if j < len(g) && (g[j] == '!' || g[j] == '^') {
				j++
			}
			if j < len(g) && g[j] == ']' {
				j++
			}
			for j < len(g) && g[j] != ']' {
				j++
			}
			if j >= len(g) {
				return "", errors.New("unclosed character class; missing ']'")
			}
			class := g[i+1 : j]
			neg := false
			if strings.HasPrefix(class, "!") || strings.HasPrefix(class, "^") {
				neg, class = true, class[1:]
			}
			for rs, k := []rune(class), 1; k+1 < len(rs); k++ {
				if rs[k] == '-' && rs[k-1] > rs[k+1] {
					return "", fmt.Errorf("invalid range; '%c' > '%c'", rs[k-1], rs[k+1])
				}
			}
			b.WriteString("[")
			if neg {
				b.WriteString("^")
			}
			for _, r := range class {
				if r == '\\' || r == '[' || r == ']' || r == '^' {
					b.WriteByte('\\')
				}
				b.WriteRune(r)
			}
			b.WriteString("]")
			i = j
		case '{':
			if depth++; depth > 1 {
				return "", errors.New("nested alternate groups are not allowed")
			}
			b.WriteString("(?:")
		case '}':
			// One that closes nothing is passed over.
			if depth > 0 {
				depth--
				b.WriteString(")")
			}
		case ',':
			if depth > 0 {
				b.WriteString("|")
			} else {
				b.WriteString(",")
			}
		case '\\':
			if i+1 < len(g) {
				i++
				b.WriteString(regexp.QuoteMeta(g[i : i+1]))
			} else {
				return "", errors.New(`dangling '\'`)
			}
		default:
			b.WriteString(regexp.QuoteMeta(g[i : i+1]))
		}
	}
	if depth > 0 {
		return "", errors.New("unclosed alternate group; missing '}' (maybe escape '{' with '[{]'?)")
	}
	return b.String(), nil
}

// loadIgnoreFile reads the ignore file at path (nil when it is missing
// or has no pattern).
func loadIgnoreFile(path, base string) *globSet {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	gs := &globSet{base: base}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if r, ok := parseGitignoreLine(sc.Text()); ok {
			gs.rules = append(gs.rules, r)
		}
	}
	if len(gs.rules) == 0 {
		return nil
	}
	return gs
}

// match returns the verdict of an ignore file for the absolute path: the
// last matching pattern decides (a "!" pattern whitelists).
func (gs *globSet) match(abs string, isDir bool) matchResult {
	if gs == nil {
		return matchNone
	}
	rel, err := filepath.Rel(gs.base, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return matchNone
	}
	rel = filepath.ToSlash(rel)
	for i := len(gs.rules) - 1; i >= 0; i-- {
		r := gs.rules[i]
		if r.dirOnly && !isDir {
			continue
		}
		if r.re.MatchString(rel) {
			if r.negate {
				return matchWhitelist
			}
			return matchIgnore
		}
	}
	return matchNone
}

// overrideMatch is the verdict of the --glob overrides (an including
// glob whitelists, a "!" glob ignores; inverted ignore-file sense).
func (gs *globSet) overrideMatch(abs string, isDir bool) matchResult {
	if gs == nil || len(gs.rules) == 0 {
		return matchNone
	}
	switch gs.match(abs, isDir) {
	case matchIgnore: // a plain glob matched
		return matchWhitelist
	case matchWhitelist: // a "!" glob matched
		return matchIgnore
	}
	if gs.whitelists > 0 && !isDir {
		return matchIgnore
	}
	return matchNone
}

// newOverrides builds the --glob overrides: the VCS folders, then the
// globs given (in order: the last match wins).
func newOverrides(base string, globs []string) *globSet {
	gs := &globSet{base: base}
	add := func(g string) {
		if r, ok := parseGitignoreLine(g); ok {
			gs.rules = append(gs.rules, r)
			if !r.negate {
				gs.whitelists++
			}
		}
	}
	for _, d := range vcsDirs {
		add("!" + d)
	}
	for _, g := range globs {
		add(g)
	}
	return gs
}

// dirIgnores are the ignore files of one folder.
type dirIgnores struct {
	dir                      string
	rg, ignore, git, exclude *globSet
	hasGit                   bool
}

// ignoreTree caches the ignore files of the folders a search visits.
type ignoreTree struct {
	dirs   map[string]*dirIgnores
	global *globSet
	loaded bool
}

func newIgnoreTree() *ignoreTree { return &ignoreTree{dirs: map[string]*dirIgnores{}} }

func (t *ignoreTree) at(dir string) *dirIgnores {
	if d, ok := t.dirs[dir]; ok {
		return d
	}
	d := &dirIgnores{
		dir:    dir,
		rg:     loadIgnoreFile(filepath.Join(dir, ".rgignore"), dir),
		ignore: loadIgnoreFile(filepath.Join(dir, ".ignore"), dir),
		git:    loadIgnoreFile(filepath.Join(dir, ".gitignore"), dir),
	}
	if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		d.hasGit = true
		if st.IsDir() {
			d.exclude = loadIgnoreFile(filepath.Join(dir, ".git", "info", "exclude"), dir)
		}
	}
	t.dirs[dir] = d
	return d
}

// globalExcludes is git's global excludes file (core.excludesFile from
// ~/.gitconfig, else $XDG_CONFIG_HOME/git/ignore or ~/.config/git/ignore),
// matched from root.
func (t *ignoreTree) globalExcludes(root string) *globSet {
	if t.loaded {
		return t.global
	}
	t.loaded = true
	home, _ := os.UserHomeDir()
	path := ""
	if home != "" {
		if f, err := os.Open(filepath.Join(home, ".gitconfig")); err == nil {
			sc := bufio.NewScanner(f)
			section := ""
			for sc.Scan() {
				l := strings.TrimSpace(sc.Text())
				if strings.HasPrefix(l, "[") {
					section = strings.ToLower(strings.Trim(l, "[] "))
					continue
				}
				if k, v, ok := strings.Cut(l, "="); ok && section == "core" && strings.EqualFold(strings.TrimSpace(k), "excludesfile") {
					path = strings.Trim(strings.TrimSpace(v), `"`)
					if strings.HasPrefix(path, "~/") {
						path = filepath.Join(home, path[2:])
					}
				}
			}
			f.Close()
		}
	}
	if path == "" {
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" && home != "" {
			cfg = filepath.Join(home, ".config")
		}
		if cfg != "" {
			path = filepath.Join(cfg, "git", "ignore")
		}
	}
	if path != "" {
		t.global = loadIgnoreFile(path, root)
	}
	return t.global
}

// ignored applies the ignore files to the absolute path (whose parent
// folder is parent): the deepest match of each kind, then .rgignore over
// .ignore over .gitignore over .git/info/exclude over the global file.
func (t *ignoreTree) ignored(abs, parent string, isDir bool) matchResult {
	var chain []*dirIgnores
	for d := parent; ; {
		chain = append(chain, t.at(d))
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	anyGit := false
	for _, d := range chain {
		if d.hasGit {
			anyGit = true
			break
		}
	}
	var mRg, mIgnore, mGit, mExclude matchResult
	sawGit := false
	repoRoot := ""
	for _, d := range chain {
		if mRg == matchNone {
			mRg = d.rg.match(abs, isDir)
		}
		if mIgnore == matchNone {
			mIgnore = d.ignore.match(abs, isDir)
		}
		if anyGit && !sawGit {
			if mGit == matchNone {
				mGit = d.git.match(abs, isDir)
			}
			if mExclude == matchNone {
				mExclude = d.exclude.match(abs, isDir)
			}
		}
		if d.hasGit && !sawGit {
			sawGit, repoRoot = true, d.dir
		}
	}
	for _, m := range []matchResult{mRg, mIgnore, mGit, mExclude} {
		if m != matchNone {
			return m
		}
	}
	if anyGit {
		return t.globalExcludes(repoRoot).match(abs, isDir)
	}
	return matchNone
}

// typeMatch applies the type filter (rg --type): a file whose name
// matches one of the type's globs is whitelisted, another one ignored;
// folders are not judged.
func typeMatch(types []*regexp.Regexp, name string, isDir bool) matchResult {
	if len(types) == 0 || isDir {
		return matchNone
	}
	for _, re := range types {
		if re.MatchString(name) {
			return matchWhitelist
		}
	}
	return matchIgnore
}

// compileType compiles a ripgrep type's globs (matched against file
// names); ok is false for an unknown type.
func compileType(name string) ([]*regexp.Regexp, bool) {
	globs, ok := rgTypes[name]
	if !ok {
		return nil, false
	}
	var out []*regexp.Regexp
	for _, g := range globs {
		src, err := globToRegexp(g)
		if err != nil {
			continue
		}
		if re, err := regexp.Compile("^" + src + "$"); err == nil {
			out = append(out, re)
		}
	}
	return out, true
}
