package market

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// policyEntry is one entry of strictKnownMarketplaces or
// blockedMarketplaces: a source, or a pattern of hosts or paths.
type policyEntry struct {
	Source      string `json:"source"`
	Repo        string `json:"repo"`
	URL         string `json:"url"`
	Path        string `json:"path"`
	Ref         string `json:"ref"`
	HostPattern string `json:"hostPattern"`
	PathPattern string `json:"pathPattern"`
}

// hostOf is the host a source is fetched from ("" for a local source).
func hostOf(s Source) string {
	switch s.Source {
	case SourceGitHub:
		return "github.com"
	case SourceGit, SourceURL:
		if strings.HasPrefix(s.URL, "git@") {
			rest := strings.TrimPrefix(s.URL, "git@")
			if i := strings.IndexAny(rest, ":/"); i > 0 {
				return rest[:i]
			}
			return rest
		}
		if u, err := url.Parse(s.URL); err == nil {
			return u.Hostname()
		}
	}
	return ""
}

// repoOf is "owner/repo" of a source on github.com ("" otherwise).
func repoOf(s Source) string {
	switch s.Source {
	case SourceGitHub:
		return strings.ToLower(s.Repo)
	case SourceGit:
		u := strings.ToLower(strings.TrimSuffix(s.URL, ".git"))
		for _, p := range []string{"https://github.com/", "http://github.com/", "git@github.com:", "ssh://git@github.com/"} {
			if strings.HasPrefix(u, p) {
				return strings.Trim(strings.TrimPrefix(u, p), "/")
			}
		}
	}
	return ""
}

// matches reports whether a policy entry names the source, as an entry
// of strictKnownMarketplaces: exactly, except a github owner wildcard
// and refs; a pathPattern never matches a path with a ".." segment or a
// folder named ~ (Claude Code 2.1.341).
func (e policyEntry) matches(s Source) bool {
	if e.Source == "pathPattern" && (s.Source == SourceDirectory || s.Source == SourceFile) && tildeOrDotDot(s.Path) {
		return false
	}
	return e.matchesExact(s)
}

// tildeOrDotDot reports a path with a ".." segment or a folder named ~.
func tildeOrDotDot(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." || seg == "~" {
			return true
		}
	}
	return false
}

// blocks reports whether an entry of blockedMarketplaces names the
// source (Claude Code 2.1.341): a file or directory entry with a full or
// ~/ path also matches the same path written with ~/, a trailing slash,
// dot segments or another letter case, ignoring trailing dots and spaces
// in a folder name and invisible characters; it also matches a relative
// source that resolves to that path from the launch folder or the
// project folder. A relative entry is not resolved, though it still
// ignores those name differences. A pathPattern is also tried against
// the resolved paths. Links are not followed.
func (e policyEntry) blocks(s Source, project string) bool {
	local := s.Source == SourceDirectory || s.Source == SourceFile
	switch {
	case e.Source == "pathPattern" && local:
		re, err := regexp.Compile(e.PathPattern)
		if err != nil {
			return false
		}
		for _, p := range resolvedPaths(s.Path, project) {
			if re.MatchString(p) {
				return true
			}
		}
		return re.MatchString(s.Path)
	case (e.Source == SourceDirectory || e.Source == SourceFile) && local:
		if s.Source != e.Source {
			return false
		}
		if !isFullPath(e.Path) {
			return pathKey(e.Path) == pathKey(s.Path)
		}
		want := pathKey(expandTilde(e.Path))
		for _, p := range resolvedPaths(s.Path, project) {
			if pathKey(p) == want {
				return true
			}
		}
		return false
	}
	return e.matchesExact(s)
}

// isFullPath: an absolute or ~/ path.
func isFullPath(p string) bool {
	return filepath.IsAbs(p) || p == "~" || strings.HasPrefix(p, "~/")
}

func expandTilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// resolvedPaths are the absolute paths a recorded source path names: ~/
// expanded, or a relative path read from the launch folder and from the
// project folder.
func resolvedPaths(p, project string) []string {
	if isFullPath(p) {
		return []string{filepath.Clean(expandTilde(p))}
	}
	var out []string
	if wd, err := os.Getwd(); err == nil {
		out = append(out, filepath.Join(wd, p))
	}
	if project != "" {
		out = append(out, filepath.Join(project, p))
	}
	return out
}

// pathKey is a path with the spellings blockedMarketplaces ignores taken
// out: dot segments, a trailing slash, letter case, trailing dots and
// spaces in a name and invisible characters.
func pathKey(p string) string {
	p = strings.Map(func(r rune) rune {
		switch r {
		case '\u00ad', '\u200b', '\u200c', '\u200d', '\u200e', '\u200f', '\u2060', '\ufeff':
			return -1
		}
		return r
	}, p)
	abs := strings.HasPrefix(p, "/")
	var segs []string
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		seg = strings.TrimRight(seg, ". ")
		if seg == "" {
			continue
		}
		segs = append(segs, strings.ToLower(seg))
	}
	out := strings.Join(segs, "/")
	if abs {
		out = "/" + out
	}
	return out
}

// tildeFolder reports a recorded path that, after ~/ is expanded, has a
// folder named exactly ~ (older versions could record a ~/ path as a
// folder named ~ inside the project).
func tildeFolder(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(expandTilde(p)), "/") {
		if seg == "~" {
			return true
		}
	}
	return false
}

// matchesExact reports whether a policy entry names the source exactly.
func (e policyEntry) matchesExact(s Source) bool {
	switch e.Source {
	case "hostPattern":
		re, err := regexp.Compile(e.HostPattern)
		h := hostOf(s)
		return err == nil && h != "" && re.MatchString(h)
	case "pathPattern":
		re, err := regexp.Compile(e.PathPattern)
		return err == nil && (s.Source == SourceDirectory || s.Source == SourceFile) && re.MatchString(s.Path)
	case SourceGitHub:
		want := strings.ToLower(e.Repo)
		got := repoOf(s)
		if got == "" {
			return false
		}
		if owner, ok := strings.CutSuffix(want, "/*"); ok {
			return strings.HasPrefix(got, owner+"/")
		}
		return got == want && (e.Ref == "" || e.Ref == s.Ref)
	case SourceGit:
		if r := repoOf(Source{Source: SourceGit, URL: e.URL}); r != "" && r == repoOf(s) {
			return e.Ref == "" || e.Ref == s.Ref
		}
		return (s.Source == SourceGit || s.Source == SourceGitHub) && strings.TrimSuffix(e.URL, ".git") == strings.TrimSuffix(s.GitURL(), ".git") && (e.Ref == "" || e.Ref == s.Ref)
	case SourceURL:
		return s.Source == SourceURL && e.URL == s.URL
	case SourceDirectory, SourceFile:
		return s.Source == e.Source && e.Path == s.Path
	}
	return false
}

func policyEntries(raw []json.RawMessage) []policyEntry {
	out := make([]policyEntry, 0, len(raw))
	for _, r := range raw {
		var e policyEntry
		if json.Unmarshal(r, &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

// CheckPolicy refuses a marketplace source the managed settings refuse:
// one that blockedMarketplaces lists, or, when strictKnownMarketplaces
// is set, one it does not list (an empty list allows none).
func (m *Market) CheckPolicy(s Source) error {
	if m.Settings == nil {
		return nil
	}
	if raw, set := m.Settings.ManagedList(KeyBlocked); set {
		entries := policyEntries(raw)
		for _, e := range entries {
			if e.blocks(s, m.Project) {
				return fmt.Errorf("Marketplace source '%s' is blocked by enterprise policy", s.Label())
			}
		}
		// While a file, directory or path pattern entry is set, a path
		// with a folder named exactly ~ is blocked too.
		if s.Source == SourceDirectory || s.Source == SourceFile {
			for _, e := range entries {
				if (e.Source == SourceDirectory || e.Source == SourceFile || e.Source == "pathPattern") && tildeFolder(s.Path) {
					return fmt.Errorf("Marketplace source '%s' is blocked by enterprise policy", s.Label())
				}
			}
		}
	}
	if raw, set := m.Settings.ManagedList(KeyStrictKnown); set {
		for _, e := range policyEntries(raw) {
			if e.matches(s) {
				return nil
			}
		}
		return fmt.Errorf("Marketplace source '%s' is not in the allowed marketplace list", s.Label())
	}
	return nil
}
