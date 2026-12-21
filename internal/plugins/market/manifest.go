package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ManifestRel is where a marketplace keeps its catalog.
var ManifestRel = filepath.Join(".claude-plugin", "marketplace.json")

// Manifest is a marketplace catalog (.claude-plugin/marketplace.json).
type Manifest struct {
	Name  string `json:"name"`
	Owner struct {
		Name  string `json:"name"`
		Email string `json:"email,omitempty"`
	} `json:"owner"`
	Metadata struct {
		Description string `json:"description,omitempty"`
		Version     string `json:"version,omitempty"`
		// PluginRoot is the folder bare plugin sources resolve under.
		PluginRoot string `json:"pluginRoot,omitempty"`
	} `json:"metadata"`
	Description string  `json:"description,omitempty"`
	Plugins     []Entry `json:"plugins"`
	// AllowCrossMarketplaceDependenciesOn lists the marketplaces this
	// one's plugins may take dependencies from.
	AllowCrossMarketplaceDependenciesOn []string `json:"allowCrossMarketplaceDependenciesOn,omitempty"`
	// ForceRemoveDeletedPlugins: the plugins this marketplace stops
	// listing are uninstalled at the next session start (delisted.go).
	ForceRemoveDeletedPlugins bool `json:"forceRemoveDeletedPlugins,omitempty"`
}

// Entry is one plugin of a catalog.
type Entry struct {
	Name        string          `json:"name"`
	Source      json.RawMessage `json:"source"`
	Description string          `json:"description,omitempty"`
	Version     string          `json:"version,omitempty"`
	Author      json.RawMessage `json:"author,omitempty"`
	Homepage    string          `json:"homepage,omitempty"`
	Category    string          `json:"category,omitempty"`
	Keywords    []string        `json:"keywords,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	// Strict false: the entry itself is the plugin's manifest (the
	// plugin folder needs no plugin.json).
	Strict *bool `json:"strict,omitempty"`
	// raw keeps every member of the entry: with strict false they are
	// the manifest of a plugin without plugin.json.
	raw json.RawMessage
}

// UnmarshalJSON keeps the entry as written.
func (e *Entry) UnmarshalJSON(b []byte) error {
	type plain Entry
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*e = Entry(p)
	e.raw = append(json.RawMessage(nil), b...)
	return nil
}

// Plugin source kinds of a catalog entry.
const (
	PluginRelative  = "relative"
	PluginGitHub    = "github"
	PluginGitURL    = "url"
	PluginGitSubdir = "git-subdir"
	PluginNPM       = "npm"
)

// PluginSource is where a catalog entry's plugin comes from.
type PluginSource struct {
	Kind string
	// Path is the folder of a relative source, below the marketplace
	// root, or the folder inside the repository of a git-subdir source.
	Path string
	Repo string
	URL  string
	Ref  string
	SHA  string
	// Package is the name of an npm source.
	Package string
}

// GitURL is the address a git plugin source is cloned from.
func (s PluginSource) GitURL() string {
	if s.Kind == PluginGitHub {
		return "https://github.com/" + s.Repo + ".git"
	}
	return s.URL
}

// PluginSource reads the entry's source: a "./path" string (a bare
// name resolves under metadata.pluginRoot), or an object
// {source: "github", repo}, {source: "url", url}, {source:
// "git-subdir", url, path} or {source: "npm", package}, each with an
// optional ref and sha.
func (e Entry) PluginSource(m *Manifest) (PluginSource, error) {
	var s string
	if json.Unmarshal(e.Source, &s) == nil {
		if s == "" {
			return PluginSource{}, fmt.Errorf("plugin %q has an empty source", e.Name)
		}
		if !strings.HasPrefix(s, "./") && !strings.HasPrefix(s, "../") && s != "." {
			root := m.Metadata.PluginRoot
			if root == "" {
				return PluginSource{}, errors.New(`Bare source names resolve under metadata.pluginRoot, which this marketplace does not set (or sets to a path outside the marketplace root). Use a "./relative/path" source, or set metadata.pluginRoot to allow bare names.`)
			}
			s = filepath.Join(root, s)
		}
		clean := filepath.Clean(s)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return PluginSource{}, fmt.Errorf("plugin %q: the source %q leaves the marketplace folder", e.Name, s)
		}
		return PluginSource{Kind: PluginRelative, Path: clean}, nil
	}
	var o struct {
		Source  string `json:"source"`
		Repo    string `json:"repo"`
		URL     string `json:"url"`
		Path    string `json:"path"`
		Ref     string `json:"ref"`
		SHA     string `json:"sha"`
		Package string `json:"package"`
	}
	if err := json.Unmarshal(e.Source, &o); err != nil {
		return PluginSource{}, fmt.Errorf("plugin %q has no readable source", e.Name)
	}
	out := PluginSource{Kind: o.Source, Repo: o.Repo, URL: o.URL, Path: o.Path, Ref: o.Ref, SHA: o.SHA, Package: o.Package}
	switch o.Source {
	case PluginGitHub:
		if !ownerRepoRE.MatchString(o.Repo) {
			return PluginSource{}, fmt.Errorf("plugin %q: invalid GitHub repository %q", e.Name, o.Repo)
		}
	case PluginGitURL:
		if o.URL == "" {
			return PluginSource{}, fmt.Errorf("plugin %q: the url source has no url", e.Name)
		}
	case PluginGitSubdir:
		clean := filepath.Clean(o.Path)
		if o.URL == "" || o.Path == "" || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return PluginSource{}, fmt.Errorf("plugin %q: the git-subdir source needs a url and a path inside the repository", e.Name)
		}
		out.Path = clean
	case PluginNPM:
		if o.Package == "" {
			return PluginSource{}, fmt.Errorf("plugin %q: the npm source has no package", e.Name)
		}
	default:
		return PluginSource{}, fmt.Errorf("plugin %q: unsupported source type %q", e.Name, o.Source)
	}
	return out, nil
}

// ReadManifest reads the catalog of a marketplace folder (its
// .claude-plugin/marketplace.json) or a marketplace.json file.
func ReadManifest(path string) (*Manifest, error) {
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		path = filepath.Join(path, ManifestRel)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("Marketplace file not found at %s", path)
		}
		return nil, err
	}
	return ParseManifest(b)
}

// ParseManifest reads a catalog.
func ParseManifest(b []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("Invalid marketplace.json: %v", err)
	}
	if m.Name == "" {
		return nil, errors.New(`Invalid marketplace.json: "name" is required`)
	}
	seen := map[string]bool{}
	for _, e := range m.Plugins {
		if e.Name == "" {
			return nil, errors.New(`Invalid marketplace.json: a plugin entry has no "name"`)
		}
		if seen[e.Name] {
			return nil, fmt.Errorf("Invalid marketplace.json: the plugin %q is listed twice", e.Name)
		}
		seen[e.Name] = true
	}
	return &m, nil
}

// Find returns the catalog's entry of a plugin.
func (m *Manifest) Find(name string) (Entry, bool) {
	for _, e := range m.Plugins {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}
