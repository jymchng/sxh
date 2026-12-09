package market

import (
	"encoding/json"
	"fmt"
	"net/url"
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

// matches reports whether a policy entry names the source.
func (e policyEntry) matches(s Source) bool {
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
		for _, e := range policyEntries(raw) {
			if e.matches(s) {
				return fmt.Errorf("Marketplace source '%s' is blocked by enterprise policy", s.Label())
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
