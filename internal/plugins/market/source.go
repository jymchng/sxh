// Package market is Claude Code's plugin marketplaces and installs
// (owner decision 2026-12-09, question 2: as Claude Code): the
// marketplaces a user adds (known_marketplaces.json, the
// extraKnownMarketplaces setting), their catalogs
// (.claude-plugin/marketplace.json), the installed plugins
// (installed_plugins.json, plugins/cache/<marketplace>/<plugin>/<version>)
// and the enabledPlugins setting that turns an installed plugin on in
// the user, project or local scope.
//
// File formats, command outputs and error texts follow Claude Code
// 2.1.339, captured from `claude plugin ...` run against a local
// marketplace.
//
// Privacy: nothing is fetched from Anthropic. A marketplace is read
// from the folder, file, git repository or URL the user names; the
// official marketplace is not added on its own and there is no
// built-in directory.
package market

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Source kinds of a marketplace (known_marketplaces.json "source").
const (
	SourceGitHub    = "github"
	SourceGit       = "git"
	SourceURL       = "url"
	SourceDirectory = "directory"
	SourceFile      = "file"
)

// Source is where a marketplace comes from.
type Source struct {
	Source string `json:"source"`
	// Repo is "owner/repo" of a github source.
	Repo string `json:"repo,omitempty"`
	// URL is the git URL of a git source, or the marketplace.json
	// address of a url source.
	URL string `json:"url,omitempty"`
	// Ref is the branch or tag of a github or git source.
	Ref string `json:"ref,omitempty"`
	// Path is the folder of a directory source or the marketplace.json
	// of a file source.
	Path string `json:"path,omitempty"`
	// SparsePaths limits a git checkout (marketplace add --sparse).
	SparsePaths []string `json:"sparsePaths,omitempty"`
}

// Label is the "Source:" text of `plugin marketplace list`.
func (s Source) Label() string {
	switch s.Source {
	case SourceGitHub:
		return "GitHub (" + s.Repo + ")"
	case SourceGit:
		return "Git (" + s.URL + ")"
	case SourceURL:
		return "URL (" + s.URL + ")"
	case SourceDirectory:
		return "Folder (" + s.Path + ")"
	case SourceFile:
		return "File (" + s.Path + ")"
	}
	return s.Source
}

// Same reports whether two sources name the same place.
func (s Source) Same(o Source) bool {
	return s.Source == o.Source && s.Repo == o.Repo && s.URL == o.URL && s.Path == o.Path && s.Ref == o.Ref
}

// GitURL is the address a github or git source is cloned from. A
// GitHub repository is cloned over HTTPS (Claude Code's
// CLAUDE_CODE_PLUGIN_PREFER_HTTPS behaviour: no SSH key is needed for
// a public repository and nothing prompts).
func (s Source) GitURL() string {
	if s.Source == SourceGitHub {
		return "https://github.com/" + s.Repo + ".git"
	}
	return s.URL
}

// ErrSourceFormat is Claude Code's refusal of a source it cannot read.
var ErrSourceFormat = errors.New("Invalid marketplace source format. Try: owner/repo, https://..., or ./path")

var ownerRepoRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+$`)

// ParseSource reads what `plugin marketplace add` takes: "owner/repo"
// (GitHub, with an optional "#ref" or "@ref"), a git URL (https://…,
// git@host:path, ssh://…; "#ref" names a branch or tag), an https URL
// of a marketplace.json, or a path to a marketplace folder or to its
// marketplace.json ("./x", "../x", "/x", "~/x"). cwd resolves a
// relative path.
func ParseSource(input, cwd string) (Source, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return Source{}, ErrSourceFormat
	}
	withRef := func(s string) (string, string) {
		if i := strings.LastIndex(s, "#"); i > 0 {
			return s[:i], s[i+1:]
		}
		return s, ""
	}
	switch {
	case strings.HasPrefix(in, "git@") || strings.HasPrefix(in, "ssh://"):
		u, ref := withRef(in)
		return Source{Source: SourceGit, URL: u, Ref: ref}, nil
	case strings.HasPrefix(in, "http://") || strings.HasPrefix(in, "https://"):
		raw, ref := withRef(in)
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return Source{}, ErrSourceFormat
		}
		p := strings.TrimSuffix(u.Path, "/")
		switch {
		case strings.HasSuffix(p, ".git") || strings.Contains(p, "/_git/"):
			return Source{Source: SourceGit, URL: raw, Ref: ref}, nil
		case strings.EqualFold(u.Host, "github.com") || strings.EqualFold(u.Host, "www.github.com"):
			parts := strings.Split(strings.Trim(p, "/"), "/")
			if len(parts) >= 2 && !strings.HasSuffix(p, ".json") {
				return Source{Source: SourceGit, URL: "https://github.com/" + parts[0] + "/" + parts[1] + ".git", Ref: ref}, nil
			}
		}
		return Source{Source: SourceURL, URL: in}, nil
	case strings.HasPrefix(in, "./") || strings.HasPrefix(in, "../") || strings.HasPrefix(in, "/") || strings.HasPrefix(in, "~") || in == "." || in == "..":
		p := in
		if strings.HasPrefix(p, "~") {
			home, err := os.UserHomeDir()
			if err != nil {
				return Source{}, err
			}
			p = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		p = filepath.Clean(p)
		st, err := os.Stat(p)
		if err != nil {
			return Source{}, fmt.Errorf("Path does not exist: %s", p)
		}
		if st.IsDir() {
			return Source{Source: SourceDirectory, Path: p}, nil
		}
		return Source{Source: SourceFile, Path: p}, nil
	}
	repo, ref := withRef(in)
	if ref == "" {
		if i := strings.LastIndex(repo, "@"); i > 0 {
			repo, ref = repo[:i], repo[i+1:]
		}
	}
	if ownerRepoRE.MatchString(repo) {
		return Source{Source: SourceGitHub, Repo: repo, Ref: ref}, nil
	}
	return Source{}, ErrSourceFormat
}

// Names Claude Code keeps for its own marketplaces: they are accepted
// only from the anthropics organization on GitHub.
var officialNames = map[string]bool{
	"claude-code-marketplace": true, "claude-code-plugins": true, "claude-plugins-official": true,
	"anthropic-marketplace": true, "anthropic-plugins": true, "agent-skills": true,
	"life-sciences": true, "knowledge-work-plugins": true, "first-party-plugins": true,
	"claude-plugin-directory": true, "anthropic-plugin-directory": true,
}

// reservedNames cannot name a marketplace: Claude Code uses them for
// plugins that come from no marketplace.
var reservedNames = map[string]bool{"builtin": true, "inline": true, "skills-dir": true, "synced": true}

// lookAlikeRE is Claude Code's test of a name that imitates an official
// marketplace (bundle 2.1.339).
var lookAlikeRE = regexp.MustCompile(`^(?:anthropic|claude)(?:marketplace|plugins|official|directory|directories)s?$`)

// CheckName refuses a marketplace name Claude Code refuses.
func CheckName(name string, src Source) error {
	switch {
	case name == "":
		return errors.New("Marketplace has no name")
	case name == "." || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`):
		return errors.New(`Marketplace name cannot contain path separators (/ or \), ".." sequences, or be "."`)
	case strings.ContainsAny(name, " \t\n@"):
		return fmt.Errorf("Marketplace name %q cannot contain spaces or \"@\"", name)
	case reservedNames[strings.ToLower(name)]:
		return fmt.Errorf("The name '%s': Claude Code reserves this name and cannot register a marketplace under it. The name is set by \"name\" in the marketplace's marketplace.json; ask its maintainer to change it.", name)
	}
	official := officialNames[strings.ToLower(name)]
	if !official && lookAlikeRE.MatchString(strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(name))) {
		return errors.New("Marketplace name impersonates an official Anthropic/Claude marketplace")
	}
	if official {
		const org = "anthropics"
		fromOrg := src.Source == SourceGitHub && strings.HasPrefix(strings.ToLower(src.Repo), org+"/") ||
			src.Source == SourceGit && strings.HasPrefix(strings.ToLower(src.URL), "https://github.com/"+org+"/")
		if !fromOrg {
			return fmt.Errorf("The name '%s' is reserved for official Anthropic marketplaces. Only repositories from 'github.com/%s/' can use this name.", name, org)
		}
	}
	return nil
}
