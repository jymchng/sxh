package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/plugins"
)

// Added is the result of adding a marketplace.
type Added struct {
	Name  string
	Scope string
	// Already: the marketplace was known from the same source (it was
	// refreshed).
	Already bool
}

// catalog reads the catalog of a known marketplace.
func (m *Market) catalog(k Known) (*Manifest, error) {
	switch k.Source.Source {
	case SourceFile:
		return ReadManifest(k.Source.Path)
	case SourceURL:
		b, err := os.ReadFile(k.InstallLocation)
		if err != nil {
			return nil, err
		}
		return ParseManifest(b)
	}
	return ReadManifest(k.InstallLocation)
}

// Catalog reads the catalog of a marketplace by name.
func (m *Market) Catalog(name string) (*Manifest, Known, error) {
	known, err := m.KnownMarketplaces()
	if err != nil {
		return nil, Known{}, err
	}
	k, ok := known[name]
	if !ok {
		return nil, Known{}, fmt.Errorf("Marketplace '%s' not found", name)
	}
	man, err := m.catalog(k)
	return man, k, err
}

// materialize fetches a source into the marketplaces folder (git, url)
// or reads it in place (directory, file). It returns the catalog and
// where it lives; cleanup removes a fetched copy that is not kept.
func (m *Market) materialize(ctx context.Context, s Source) (man *Manifest, location string, cleanup func(), err error) {
	cleanup = func() {}
	switch s.Source {
	case SourceDirectory:
		man, err = ReadManifest(s.Path)
		return man, s.Path, cleanup, err
	case SourceFile:
		man, err = ReadManifest(s.Path)
		loc := filepath.Dir(s.Path)
		if filepath.Base(loc) == ".claude-plugin" {
			loc = filepath.Dir(loc)
		}
		return man, loc, cleanup, err
	case SourceGitHub, SourceGit:
		tmp := filepath.Join(m.marketplacesDir(), fmt.Sprintf(".tmp-%d-%d", os.Getpid(), m.now().UnixNano()))
		cleanup = func() { _ = os.RemoveAll(tmp) }
		if _, err = m.cloneSource(ctx, s, tmp); err != nil {
			return nil, "", cleanup, err
		}
		man, err = ReadManifest(tmp)
		return man, tmp, cleanup, err
	case SourceURL:
		var b []byte
		if b, err = m.fetcher().Get(ctx, s.URL); err != nil {
			return nil, "", cleanup, err
		}
		if man, err = ParseManifest(b); err != nil {
			return nil, "", cleanup, err
		}
		tmp := filepath.Join(m.marketplacesDir(), fmt.Sprintf(".tmp-%d-%d.json", os.Getpid(), m.now().UnixNano()))
		cleanup = func() { _ = os.Remove(tmp) }
		if err = os.MkdirAll(m.marketplacesDir(), 0o700); err != nil {
			return nil, "", cleanup, err
		}
		err = os.WriteFile(tmp, b, 0o600)
		return man, tmp, cleanup, err
	}
	return nil, "", cleanup, ErrSourceFormat
}

// AddMarketplace adds a marketplace from a source and declares it in
// the settings of a scope (user when ""). Adding a known marketplace
// again from the same source refreshes it.
func (m *Market) AddMarketplace(ctx context.Context, s Source, scope string) (Added, error) {
	return m.addMarketplace(ctx, s, scope, true)
}

// addMarketplace is AddMarketplace; declare false leaves the settings
// as they are (a marketplace the settings already declare, fetched at
// start-up: userenabled.go).
func (m *Market) addMarketplace(ctx context.Context, s Source, scope string, declare bool) (Added, error) {
	if scope == "" {
		scope = ScopeUser
	}
	if !ValidScope(scope) {
		return Added{}, fmt.Errorf("Unknown scope %q. Use one of: user, project, local", scope)
	}
	if err := m.CheckPolicy(s); err != nil {
		return Added{}, err
	}
	man, loc, cleanup, err := m.materialize(ctx, s)
	if err != nil {
		cleanup()
		return Added{}, err
	}
	if err := CheckName(man.Name, s); err != nil {
		cleanup()
		return Added{}, err
	}
	known, err := m.KnownMarketplaces()
	if err != nil {
		cleanup()
		return Added{}, err
	}
	prev, had := known[man.Name]
	if had && !prev.Source.Same(s) {
		cleanup()
		return Added{}, fmt.Errorf("Marketplace '%s' is already added from a different source (%s). To use this source instead, remove that marketplace first with /plugin marketplace remove %s", man.Name, prev.Source.Label(), man.Name)
	}
	// A fetched copy takes its place under the marketplace's name.
	switch s.Source {
	case SourceGitHub, SourceGit:
		final := filepath.Join(m.marketplacesDir(), man.Name)
		_ = os.RemoveAll(final)
		if err := os.Rename(loc, final); err != nil {
			cleanup()
			return Added{}, err
		}
		loc = final
	case SourceURL:
		final := filepath.Join(m.marketplacesDir(), man.Name+".json")
		if err := os.Rename(loc, final); err != nil {
			cleanup()
			return Added{}, err
		}
		loc = final
	}
	k := Known{Source: s, InstallLocation: loc, LastUpdated: m.stamp(), AutoUpdate: prev.AutoUpdate}
	known[man.Name] = k
	if err := m.saveKnown(known); err != nil {
		return Added{}, err
	}
	if m.Settings != nil && declare {
		if err := m.Settings.SetEntry(scope, KeyExtraKnown, man.Name, map[string]any{"source": s}); err != nil {
			return Added{}, err
		}
	}
	return Added{Name: man.Name, Scope: scope, Already: had}, nil
}

// Removed is the result of removing a marketplace.
type Removed struct {
	Name string
	// Uninstalled are the plugin ids that were installed from it.
	Uninstalled []string
}

// RemoveMarketplace forgets a marketplace: its entry, its declarations
// in the user, project and local settings, its fetched copy, and the
// plugins installed from it.
func (m *Market) RemoveMarketplace(name string) (Removed, error) {
	known, err := m.KnownMarketplaces()
	if err != nil {
		return Removed{}, err
	}
	k, ok := known[name]
	if !ok {
		return Removed{}, failf(CodeNotConfigured, "Marketplace '%s' not found", name)
	}
	res := Removed{Name: name}
	installed, err := m.Installed()
	if err != nil {
		return res, err
	}
	for _, id := range sortedIDs(installed) {
		if _, mk := SplitID(id); mk != name {
			continue
		}
		for _, in := range installed[id] {
			m.orphan(in.InstallPath)
			if m.Settings != nil && m.scopeWritable(in) {
				_ = m.Settings.SetEntry(in.Scope, KeyEnabledPlugins, id, nil)
			}
		}
		delete(installed, id)
		_ = os.RemoveAll(m.DataDir(id))
		_ = m.deleteOptions(id)
		res.Uninstalled = append(res.Uninstalled, id)
	}
	if len(res.Uninstalled) > 0 {
		if err := m.saveInstalled(installed); err != nil {
			return res, err
		}
	}
	delete(known, name)
	if err := m.saveKnown(known); err != nil {
		return res, err
	}
	if m.Settings != nil {
		for _, scope := range []string{ScopeUser, ScopeProject, ScopeLocal} {
			if _, ok := m.Settings.Record(scope, KeyExtraKnown)[name]; ok {
				_ = m.Settings.SetEntry(scope, KeyExtraKnown, name, nil)
			}
		}
	}
	if within(k.InstallLocation, m.marketplacesDir()) {
		_ = os.RemoveAll(k.InstallLocation)
	}
	return res, nil
}

// scopeWritable reports whether an install's scope file belongs to the
// bound project (the user scope always does).
func (m *Market) scopeWritable(in Install) bool {
	return in.Scope == ScopeUser || (ValidScope(in.Scope) && m.applies(in))
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// UpdateMarketplace refreshes one marketplace from its source: a git
// clone is pulled, a URL downloaded again, a local one read again.
func (m *Market) UpdateMarketplace(ctx context.Context, name string) error {
	known, err := m.KnownMarketplaces()
	if err != nil {
		return err
	}
	k, ok := known[name]
	if !ok {
		return failf(CodeNotConfigured, "Marketplace '%s' not found. Available marketplaces: %s", name, strings.Join(KnownNames(known), ", "))
	}
	if err := m.CheckPolicy(k.Source); err != nil {
		return err
	}
	switch k.Source.Source {
	case SourceGitHub, SourceGit:
		// Claude Code 2.1.348: the user's own changes in the folder go
		// to plugins/.trash, not away (trash.go).
		moved := m.keepLocalChanges(ctx, k.InstallLocation, name)
		if _, err := os.Stat(filepath.Join(k.InstallLocation, ".git")); moved || err != nil {
			_ = os.RemoveAll(k.InstallLocation)
			if _, err := m.cloneSource(ctx, k.Source, k.InstallLocation); err != nil {
				return err
			}
		} else if _, err := m.fetcher().Pull(ctx, k.InstallLocation, k.Source.Ref); err != nil {
			return err
		}
	case SourceURL:
		b, err := m.fetcher().Get(ctx, k.Source.URL)
		if err != nil {
			return err
		}
		if _, err := ParseManifest(b); err != nil {
			return err
		}
		if err := os.WriteFile(k.InstallLocation, b, 0o600); err != nil {
			return err
		}
	}
	man, err := m.catalog(k)
	if err != nil {
		return err
	}
	if man.Name != name {
		return fmt.Errorf("Marketplace '%s' now names itself '%s'", name, man.Name)
	}
	k.LastUpdated = m.stamp()
	known[name] = k
	return m.saveKnown(known)
}

func sortedIDs(p map[string][]Install) []string {
	ids := make([]string, 0, len(p))
	for id := range p {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// OrphanFile marks a cached plugin version no install uses; it holds
// the time in milliseconds since the epoch.
const OrphanFile = ".orphaned_at"

func (m *Market) orphan(installPath string) {
	if !within(installPath, m.cacheDir()) {
		return
	}
	if _, err := os.Stat(installPath); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(installPath, OrphanFile), []byte(strconv.FormatInt(m.now().UnixMilli(), 10)), 0o600)
}

// find locates a plugin in the known marketplaces: "name@marketplace",
// or a bare name looked up in every marketplace (by name order).
func (m *Market) find(spec string) (Entry, *Manifest, string, Known, error) {
	name, mk := SplitID(spec)
	known, err := m.KnownMarketplaces()
	if err != nil {
		return Entry{}, nil, "", Known{}, err
	}
	if mk != "" {
		k, ok := known[mk]
		if ok {
			if man, err := m.catalog(k); err == nil {
				if e, ok := man.Find(name); ok {
					return e, man, mk, k, nil
				}
			}
		}
		if !ok {
			// Claude Code 2.1.358 (live): a marketplace that was never added.
			return Entry{}, nil, "", Known{}, failf(CodeNotFound, "Plugin %q not found in marketplace %q. No marketplace by that name has been added. Check the name. If it's right, ask whoever shared the plugin for the marketplace's source (a GitHub repository, git URL, or path), run `sxh plugin marketplace add <source>`, then run the install again.", name, mk)
		}
		return Entry{}, nil, "", Known{}, failf(CodeNotFound, "Plugin %q not found in marketplace %q. Your local copy may be out of date — try `sxh plugin marketplace update %s`.", name, mk, mk)
	}
	for _, n := range KnownNames(known) {
		man, err := m.catalog(known[n])
		if err != nil {
			continue
		}
		if e, ok := man.Find(name); ok {
			return e, man, n, known[n], nil
		}
	}
	return Entry{}, nil, "", Known{}, failf(CodeNotFound, "Plugin %q not found in any configured marketplace", name)
}

// fetched is a plugin's files ready to be cached.
type fetched struct {
	dir     string // the plugin folder
	inPlace bool   // dir is the marketplace's own folder (a local one)
	commit  string
	cleanup func()
	// lfsPointers: the files came from git with Git LFS pointers in
	// place of some of them.
	lfsPointers bool
}

// fetchPlugin brings the files of a catalog entry to a folder.
func (m *Market) fetchPlugin(ctx context.Context, e Entry, man *Manifest, k Known) (fetched, error) {
	return m.fetchPluginAt(ctx, e, man, k, "")
}

// fetchPluginAt is fetchPlugin at a git ref other than the entry's (a
// dependency's "<name>--v<version>" tag); "" keeps the entry's.
func (m *Market) fetchPluginAt(ctx context.Context, e Entry, man *Manifest, k Known, ref string) (fetched, error) {
	src, err := e.PluginSource(man)
	if err != nil {
		return fetched{}, err
	}
	if ref != "" {
		src.Ref, src.SHA = ref, ""
	}
	f := fetched{cleanup: func() {}}
	tmp := filepath.Join(m.cacheDir(), fmt.Sprintf(".tmp-%d-%d", os.Getpid(), m.now().UnixNano()))
	switch src.Kind {
	case PluginRelative:
		if k.Source.Source == SourceURL {
			return f, fmt.Errorf("Cannot install local plugin %q without marketplace install location", e.Name)
		}
		f.dir = filepath.Join(k.InstallLocation, src.Path)
		f.inPlace = k.Source.Source == SourceDirectory || k.Source.Source == SourceFile
		if st, err := os.Stat(f.dir); err != nil || !st.IsDir() {
			return f, failf(CodeSourceMissing, "Source path does not exist: %s", f.dir)
		}
		if !f.inPlace {
			if c, err := git(ctx, k.InstallLocation, "rev-parse", "HEAD"); err == nil {
				f.commit = c
				f.lfsPointers = hasLFSPointers(f.dir)
			}
		}
	case PluginGitHub, PluginGitURL, PluginGitSubdir:
		f.cleanup = func() { _ = os.RemoveAll(tmp) }
		var sparse []string
		if src.Kind == PluginGitSubdir {
			sparse = []string{src.Path}
		}
		c, err := m.fetcher().Clone(ctx, src.GitURL(), src.Ref, src.SHA, tmp, sparse)
		if err != nil {
			return f, err
		}
		f.commit, f.dir = c, tmp
		if src.Kind == PluginGitSubdir {
			f.dir = filepath.Join(tmp, src.Path)
			if st, err := os.Stat(f.dir); err != nil || !st.IsDir() {
				return f, fmt.Errorf("Plugin source not found: %s in %s", src.Path, src.URL)
			}
		}
		f.lfsPointers = hasLFSPointers(f.dir)
	case PluginNPM:
		f.cleanup = func() { _ = os.RemoveAll(tmp) }
		dir, err := npmInstall(ctx, src.Package, src.Ref, tmp)
		if err != nil {
			return f, err
		}
		f.dir = dir
	}
	return f, nil
}

// npmInstall installs an npm package into a scratch folder, without
// running its scripts, and returns the package folder.
func npmInstall(ctx context.Context, pkg, version, tmp string) (string, error) {
	if _, err := exec.LookPath("npm"); err != nil {
		return "", fmt.Errorf("npm is not installed: the plugin package %q cannot be fetched", pkg)
	}
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return "", err
	}
	spec := pkg
	if version != "" {
		spec += "@" + version
	}
	c, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(c, "npm", "install", "--prefix", tmp, "--ignore-scripts", "--no-audit", "--no-fund", "--no-save", "--", spec)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("Failed to install npm package %s: %s", spec, strings.TrimSpace(string(out)))
	}
	return filepath.Join(tmp, "node_modules", filepath.FromSlash(pkg)), nil
}

// pluginManifestPaths are where a plugin keeps its plugin.json.
func pluginManifest(dir string) string {
	for _, p := range []string{filepath.Join(dir, ".claude-plugin", "plugin.json"), filepath.Join(dir, "plugin.json")} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// versionOf is the version an install is recorded under: plugin.json's,
// else the catalog entry's, else the first 12 characters of the git
// commit, else "unknown".
func versionOf(dir string, e Entry, commit string) string {
	if p := pluginManifest(dir); p != "" {
		var v struct {
			Version string `json:"version"`
		}
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &v) == nil && v.Version != "" {
			return v.Version
		}
	}
	if e.Version != "" {
		return e.Version
	}
	if len(commit) >= 12 {
		return commit[:12]
	}
	return "unknown"
}

func plainComponent(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`) && !strings.Contains(s, "..")
}

// entryManifest writes plugin.json for a plugin whose catalog entry is
// its manifest (strict false, no plugin.json in the folder).
func entryManifest(dir string, e Entry) error {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(e.raw, &members); err != nil {
		return err
	}
	for _, k := range []string{"source", "strict", "category", "tags"} {
		delete(members, k)
	}
	b, err := json.MarshalIndent(members, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(dir, ".claude-plugin", "plugin.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

// cache copies fetched plugin files to cache/<marketplace>/<plugin>/<version>.
func (m *Market) cache(f fetched, e Entry, marketplace string) (path, version string, err error) {
	version = versionOf(f.dir, e, f.commit)
	if !plainComponent(version) {
		version = "unknown"
	}
	if !plainComponent(e.Name) || !plainComponent(marketplace) {
		return "", "", fmt.Errorf("Plugin %q cannot be cached under that name", e.Name)
	}
	path = filepath.Join(m.cacheDir(), marketplace, e.Name, version)
	_ = os.RemoveAll(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", "", err
	}
	if err := copyTree(f.dir, path); err != nil {
		_ = os.RemoveAll(path)
		return "", "", err
	}
	if pluginManifest(path) == "" {
		if e.Strict != nil && !*e.Strict {
			if err := entryManifest(path, e); err != nil {
				return "", "", err
			}
		} else if err := entryManifest(path, Entry{raw: mustJSON(map[string]any{"name": e.Name, "version": e.Version, "description": e.Description})}); err != nil {
			return "", "", err
		}
	}
	return path, version, nil
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// InstallResult is the result of an install.
type InstallResult struct {
	ID    string
	Scope string
	// Already: the plugin was installed in the scope; ReadFrom is the
	// folder it loads from.
	Already  bool
	ReadFrom string
	// InPlace: ReadFrom is the marketplace's own folder, not the cache.
	InPlace bool
	Version string
	// Dependencies are the dependencies installed or turned on with the
	// plugin; Unresolved those left out (non-essential traffic off).
	Dependencies []string
	Unresolved   []string
	// MarkedManual: the plugin had come as a dependency and is now
	// recorded as installed by the user.
	MarkedManual bool
	// LFSPointers: the plugin's repository keeps files in Git LFS, and
	// they came as pointers (Claude Code 2.1.353 says so).
	LFSPointers bool
}

// Install installs a plugin ("name" or "name@marketplace") in a scope
// (user when "") and turns it on there.
func (m *Market) Install(ctx context.Context, spec, scope string) (InstallResult, error) {
	if scope == "" {
		scope = ScopeUser
	}
	if !ValidScope(scope) {
		return InstallResult{}, fmt.Errorf("Unknown scope %q. Use one of: user, project, local", scope)
	}
	if scope != ScopeUser && m.Project == "" {
		return InstallResult{}, fmt.Errorf("The %s scope needs a project folder", scope)
	}
	e, man, mk, k, err := m.find(spec)
	if err != nil {
		return InstallResult{}, err
	}
	if err := m.CheckPolicy(k.Source); err != nil {
		return InstallResult{}, err
	}
	id := e.Name + "@" + mk
	res := InstallResult{ID: id, Scope: scope}
	installed, err := m.Installed()
	if err != nil {
		return res, err
	}
	if in, ok := m.installedAt(installed, id, scope); ok {
		res.Already, res.Version = true, in.Version
		res.ReadFrom = m.readFrom(id, in)
		res.InPlace = res.ReadFrom != in.InstallPath
		// Installing again brings the dependencies that are missing, and
		// a plugin that came as a dependency is the user's from now on.
		plan, unresolved, err := m.resolveDeps(ctx, id, res.ReadFrom, scope, installed)
		if err != nil {
			return res, err
		}
		res.MarkedManual = m.markManual(installed, id, scope)
		if res.Dependencies, err = m.commitDeps(plan, scope, installed); err != nil {
			return res, err
		}
		res.Unresolved = unresolved
		if m.Settings != nil {
			if v, set := m.enabledIn(scope, id); !set || !v {
				if err := m.Settings.SetEntry(scope, KeyEnabledPlugins, id, true); err != nil {
					return res, err
				}
			}
		}
		return res, nil
	}
	f, err := m.fetchPlugin(ctx, e, man, k)
	defer func() {
		if f.cleanup != nil {
			f.cleanup()
		}
	}()
	if err != nil {
		return res, err
	}
	if err := m.checkManifest(f.dir); err != nil {
		return res, err
	}
	path, version, err := m.cache(f, e, mk)
	if err != nil {
		return res, err
	}
	now := m.stamp()
	rec := Install{Scope: scope, InstallPath: path, Version: version, InstalledAt: now, LastUpdated: now, GitCommitSha: f.commit}
	if scope != ScopeUser {
		rec.ProjectPath = m.Project
	}
	// The dependencies come at the same scope; when one cannot, nothing
	// is installed.
	before := map[string]Install{}
	for did := range installed {
		if in, ok := m.installedAt(installed, did, scope); ok {
			before[did] = in
		}
	}
	plan, unresolved, err := m.resolveDeps(ctx, id, m.readFrom(id, rec), scope, installed)
	if err != nil {
		m.orphanUnused(installed, path)
		return res, err
	}
	if res.Dependencies, err = m.commitDeps(plan, scope, installed); err != nil {
		return res, err
	}
	res.Unresolved = unresolved
	var kept []Install
	for _, in := range installed[id] {
		if in.Scope == scope && (scope == ScopeUser || m.applies(in)) {
			continue
		}
		kept = append(kept, in)
	}
	installed[id] = append(kept, rec)
	_ = os.Remove(filepath.Join(path, OrphanFile))
	if err := m.saveInstalled(installed); err != nil {
		return res, err
	}
	if m.Settings != nil {
		if err := m.Settings.SetEntry(scope, KeyEnabledPlugins, id, true); err != nil {
			return res, err
		}
	}
	res.Version, res.ReadFrom = version, m.readFrom(id, rec)
	res.LFSPointers = f.lfsPointers
	// Claude Code 2.1.358 (live): a dependency that was installed
	// already at a version outside the range is the command's failure;
	// the plugin stays installed and does not load (`plugin list`).
	if err := m.installedOutOfRange(id, res.ReadFrom, scope, before); err != nil {
		return res, err
	}
	return res, nil
}

// checkManifest refuses a plugin whose plugin.json cannot be read or
// breaks the manifest's schema, as Claude Code 2.1.358 does at install
// (live). It names the manifest by the scratch copy it validates,
// cache/temp_local_<ms>_<six characters>; sxh validates the fetched
// folder and names the same kind of path.
func (m *Market) checkManifest(dir string) error {
	file := pluginManifest(dir)
	if file == "" {
		return nil
	}
	syntax, issues := plugins.ManifestLoadProblems(file)
	if syntax == "" && len(issues) == 0 {
		return nil
	}
	now := m.now()
	tail := strconv.FormatInt(now.UnixNano()%2176782336, 36)
	temp := fmt.Sprintf("temp_local_%d_%s", now.UnixMilli(), strings.Repeat("0", 6-len(tail))+tail)
	rel, _ := filepath.Rel(dir, file)
	shown := filepath.Join(m.cacheDir(), temp, rel)
	if syntax != "" {
		return failf(CodeValidation, "Plugin %s has a corrupt manifest file at %s.\n\nJSON parse error: %s", temp, shown, syntax)
	}
	return failf(CodeValidation, "Plugin %s has an invalid manifest file at %s.\n\nValidation errors: %s", temp, shown, strings.Join(issues, ", "))
}

// readFrom is the folder an installed plugin loads from: the
// marketplace's own folder for a plugin of a local marketplace that has
// its plugin.json (edits there take effect at the next reload), else
// the cached copy.
func (m *Market) readFrom(id string, in Install) string {
	name, mk := SplitID(id)
	known, err := m.KnownMarketplaces()
	if err != nil {
		return in.InstallPath
	}
	k, ok := known[mk]
	if !ok || (k.Source.Source != SourceDirectory && k.Source.Source != SourceFile) {
		return in.InstallPath
	}
	man, err := m.catalog(k)
	if err != nil {
		return in.InstallPath
	}
	e, ok := man.Find(name)
	if !ok {
		return in.InstallPath
	}
	src, err := e.PluginSource(man)
	if err != nil || src.Kind != PluginRelative {
		return in.InstallPath
	}
	dir := filepath.Join(k.InstallLocation, src.Path)
	if pluginManifest(dir) == "" {
		return in.InstallPath
	}
	return dir
}

// resolveInstalled finds the id of an installed plugin from "name" or
// "name@marketplace".
func resolveInstalled(installed map[string][]Install, spec string) (string, bool) {
	if _, ok := installed[spec]; ok {
		return spec, true
	}
	if _, mk := SplitID(spec); mk != "" {
		return "", false
	}
	for _, id := range sortedIDs(installed) {
		if n, _ := SplitID(id); n == spec {
			return id, true
		}
	}
	return "", false
}

// Uninstall removes a plugin from a scope (user when ""). keepData
// keeps its data directory.
func (m *Market) Uninstall(spec, scope string, keepData bool) (id string, err error) {
	id, _, err = m.UninstallReport(spec, scope, keepData)
	return id, err
}

// DataLeftMessage is Claude Code's remark after an uninstall whose data
// folder could not be deleted (2.1.346).
func DataLeftMessage(dir string) string {
	return "Its data folder could not be deleted (" + dir + "); you can delete it yourself."
}

// removeAll deletes a plugin's data folder; tests replace it.
var removeAll = os.RemoveAll

// UninstallReport is Uninstall that also reports the data folder it
// could not delete: dataLeft is that folder, or "" when it is gone,
// was never there, or was kept on request.
func (m *Market) UninstallReport(spec, scope string, keepData bool) (id, dataLeft string, err error) {
	id, dataLeft, _, err = m.UninstallLeft(spec, scope, keepData)
	return id, dataLeft, err
}

// OptionsLeftMessage is Claude Code's remark after an uninstall whose
// saved options or secrets could not be deleted (2.1.346).
const OptionsLeftMessage = "Its saved options and secrets may not have been deleted."

// UninstallLeft is UninstallReport that also reports options and secrets
// it could not delete (optionsLeft).
func (m *Market) UninstallLeft(spec, scope string, keepData bool) (id, dataLeft string, optionsLeft bool, err error) {
	if scope == "" {
		scope = ScopeUser
	}
	if !ValidScope(scope) {
		return "", "", false, fmt.Errorf("Unknown scope %q. Use one of: user, project, local", scope)
	}
	installed, err := m.Installed()
	if err != nil {
		return "", "", false, err
	}
	id, ok := resolveInstalled(installed, spec)
	if !ok {
		return "", "", false, failf(CodeNotInstalled, "Plugin %q not found in installed plugins", spec)
	}
	var kept []Install
	var gone *Install
	for i, in := range installed[id] {
		if gone == nil && in.Scope == scope && (scope == ScopeUser || m.applies(in)) {
			gone = &installed[id][i]
			continue
		}
		kept = append(kept, in)
	}
	if gone == nil {
		// Claude Code 2.1.358 (live): a plugin the project's shared
		// settings turn on is not removed from another scope.
		for _, in := range kept {
			if in.Scope == ScopeProject && m.applies(in) {
				f := failf(CodeEnabledAtProject, "Plugin %q is enabled at project scope (.sxh/settings.json, shared with your team). To disable just for you: sxh plugin disable %s --scope local", spec, id)
				f.More = []Field{{"installedScope", ScopeProject}}
				return id, "", false, f
			}
		}
		return id, "", false, failf(CodeNotInstalledAtScope, "Plugin %q is not installed in %s scope. Use --scope to specify the correct scope.", spec, scope)
	}
	stillUsed := false
	for _, in := range kept {
		stillUsed = stillUsed || in.InstallPath == gone.InstallPath
	}
	if !stillUsed {
		m.orphan(gone.InstallPath)
	}
	if len(kept) == 0 {
		delete(installed, id)
		if !keepData {
			if dir := m.DataDir(id); removeAll(dir) != nil {
				dataLeft = dir
			}
			optionsLeft = !m.deleteOptions(id)
		}
	} else {
		installed[id] = kept
	}
	if err := m.saveInstalled(installed); err != nil {
		return id, dataLeft, optionsLeft, err
	}
	if m.Settings != nil {
		if _, set := m.Settings.Record(scope, KeyEnabledPlugins)[id]; set {
			if err := m.Settings.SetEntry(scope, KeyEnabledPlugins, id, nil); err != nil {
				return id, dataLeft, optionsLeft, err
			}
		}
	}
	return id, dataLeft, optionsLeft, nil
}

// SetEnabled turns an installed plugin on or off in a scope. With scope
// "" it is the most specific scope whose settings name the plugin, else
// the scope of its install. It returns the plugin's id and the scope
// written.
func (m *Market) SetEnabled(spec, scope string, on bool) (id, used string, err error) {
	t, err := m.Toggle(spec, scope, on)
	return t.ID, t.Scope, err
}

// Toggled is the result of Toggle.
type Toggled struct {
	ID, Scope string
	// Also lists the dependencies turned on with the plugin.
	Also []string
}

// Toggle is SetEnabled with plugin dependencies: turning a plugin on
// turns on its installed dependencies (and fails when one is not
// installed); turning off a plugin that another enabled plugin needs is
// refused.
func (m *Market) Toggle(spec, scope string, on bool) (Toggled, error) {
	id, used, err := m.setEnabled(spec, scope, on, true)
	t := Toggled{ID: id, Scope: used}
	if err != nil || !on {
		return t, err
	}
	t.Also, err = m.enableDeps(id, used, map[string]bool{id: true})
	return t, err
}

// enableDeps turns on, at scope, the installed dependencies of id that
// are off, transitively.
func (m *Market) enableDeps(id, scope string, seen map[string]bool) ([]string, error) {
	var also []string
	for _, d := range m.depsOfInstalled(id) {
		_, mk := SplitID(id)
		did := d.ID(mk)
		if seen[did] {
			continue
		}
		seen[did] = true
		if !m.Enabled(did) {
			if err := m.Settings.SetEntry(scope, KeyEnabledPlugins, did, true); err != nil {
				return also, err
			}
			also = append(also, did)
		}
		more, err := m.enableDeps(did, scope, seen)
		also = append(also, more...)
		if err != nil {
			return also, err
		}
	}
	return also, nil
}

// depOffElsewhere finds a dependency of id (transitively) that the
// settings of a scope other than scope turn off, and that scope.
func (m *Market) depOffElsewhere(id, scope string, seen map[string]bool) (dep, at string) {
	_, mk := SplitID(id)
	for _, d := range m.depsOfInstalled(id) {
		did := d.ID(mk)
		if seen[did] {
			continue
		}
		seen[did] = true
		for _, sc := range []string{ScopeManaged, ScopeLocal, ScopeProject, ScopeUser} {
			if v, set := m.enabledIn(sc, did); set {
				if !v && sc != scope {
					return did, sc
				}
				break
			}
		}
		if dep, at = m.depOffElsewhere(did, scope, seen); dep != "" {
			return dep, at
		}
	}
	return "", ""
}

// depsOfInstalled reads the dependencies of an installed plugin.
func (m *Market) depsOfInstalled(id string) []plugins.Dependency {
	installed, err := m.Installed()
	if err != nil {
		return nil
	}
	for _, in := range installed[id] {
		if m.applies(in) {
			return DepsOf(m.readFrom(id, in))
		}
	}
	return nil
}

// missingDeps returns the dependencies of id (transitively) that are
// not installed in the project.
func (m *Market) missingDeps(id string, seen map[string]bool) []string {
	installed, err := m.Installed()
	if err != nil {
		return nil
	}
	var out []string
	_, mk := SplitID(id)
	for _, d := range m.depsOfInstalled(id) {
		did := d.ID(mk)
		if seen[did] {
			continue
		}
		seen[did] = true
		ok := false
		for _, in := range installed[did] {
			ok = ok || m.applies(in)
		}
		if !ok {
			out = append(out, did)
			continue
		}
		out = append(out, m.missingDeps(did, seen)...)
	}
	return out
}

func (m *Market) setEnabled(spec, scope string, on, checkDeps bool) (id, used string, err error) {
	if scope != "" && !ValidScope(scope) {
		return "", "", fmt.Errorf("Unknown scope %q. Use one of: user, project, local", scope)
	}
	if m.Settings == nil {
		return "", "", errors.New("settings are not available")
	}
	installed, err := m.Installed()
	if err != nil {
		return "", "", err
	}
	id, ok := resolveInstalled(installed, spec)
	if !ok {
		// A plugin that settings name without an install record.
		for _, sc := range []string{ScopeLocal, ScopeProject, ScopeUser} {
			for key := range m.Settings.Record(sc, KeyEnabledPlugins) {
				if n, _ := SplitID(key); key == spec || n == spec {
					id, ok = key, true
				}
			}
		}
	}
	if _, mk := SplitID(spec); !ok && mk == SkillsDir {
		id, ok = spec, true
	}
	if bid, builtin := plugins.IsBuiltin(spec); !ok && builtin {
		// A built-in (cc-plugin-<x>@builtin): on unless a scope says off.
		id, ok = bid, true
	}
	if !ok {
		return "", "", failf(CodeAmbiguous, "Plugin %q not found in any editable settings scope. Use plugin@marketplace format.", spec)
	}
	name, _ := SplitID(id)
	explicit := scope != ""
	if scope == "" {
		for _, sc := range []string{ScopeLocal, ScopeProject, ScopeUser} {
			if _, set := m.enabledIn(sc, id); set {
				scope = sc
				break
			}
		}
	}
	if scope == "" {
		for _, in := range installed[id] {
			if m.applies(in) && ValidScope(in.Scope) {
				scope = in.Scope
				break
			}
		}
	}
	if scope == "" {
		scope = ScopeUser
	}
	if v, set := m.enabledIn(scope, id); set && v == on || !set && m.Enabled(id) == on {
		state := "disabled"
		if on {
			state = "enabled"
		}
		// Claude Code 2.1.358 (live): the plugin as it was typed, and the
		// scope when one was asked for.
		f := failf(CodeAlready, "Plugin %q is already %s", spec, state)
		if explicit {
			f.Text += " at " + scope + " scope"
			f.Scope = scope
		}
		f.More = []Field{{"alreadyInGoalState", true}}
		return id, scope, f
	}
	if v, set := m.enabledIn(ScopeManaged, id); set && v != on {
		return id, scope, fmt.Errorf("Plugin %q is set by your organization's managed settings and cannot be changed", name)
	}
	if checkDeps && on {
		if missing := m.missingDeps(id, map[string]bool{id: true}); len(missing) > 0 {
			return id, scope, fmt.Errorf("Dependency %q is not installed. Install it first: sxh plugin install %s", missing[0], missing[0])
		}
		// A dependency that another scope turns off stays off: Claude
		// Code 2.1.358 refuses (live, capture extensions-cli, pl3), and
		// sxh never writes over, or beside, an "off" somebody set
		// elsewhere.
		if did, at := m.depOffElsewhere(id, scope, map[string]bool{id: true}); did != "" {
			return id, scope, fmt.Errorf("%s depends on %s (%s scope), which is disabled there. Enable it at that scope, or use --scope %s to write where the override lives.", name, did, at, at)
		}
	}
	if checkDeps && !on {
		if deps := m.dependents(id); len(deps) > 0 {
			var chain, names []string
			for _, d := range deps {
				chain = append(chain, "sxh plugin disable "+d)
				n, _ := SplitID(d)
				names = append(names, n)
			}
			chain = append(chain, "sxh plugin disable "+id)
			// Claude Code 2.1.358 (live, one dependent and two).
			first := "Disable that plugin first"
			if len(deps) > 1 {
				first = "Disable those plugins first"
			}
			f := failf(CodeRequired, "%s is still required by %s. %s, or disable everything together: %s", name, strings.Join(names, ", "), first, strings.Join(chain, " && "))
			f.More = []Field{{"reverseDependents", names}, {"disableFirst", deps}}
			return id, scope, f
		}
	}
	return id, scope, m.Settings.SetEntry(scope, KeyEnabledPlugins, id, on)
}

// DisableAll turns off every plugin that is on and returns how many.
func (m *Market) DisableAll(scope string) (int, error) {
	list, err := m.List()
	if err != nil {
		return 0, err
	}
	n := 0
	seen := map[string]bool{}
	for _, p := range list {
		if !p.Enabled || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		if _, _, err := m.setEnabled(p.ID, scope, false, false); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Listed is one installed plugin of List.
type Listed struct {
	ID          string
	Name        string
	Marketplace string
	Install
	// ReadFrom is the folder the plugin loads from.
	ReadFrom string
	Enabled  bool
}

// List returns the installs that count in the project, by id.
func (m *Market) List() ([]Listed, error) {
	installed, err := m.Installed()
	if err != nil {
		return nil, err
	}
	var out []Listed
	for _, id := range sortedIDs(installed) {
		name, mk := SplitID(id)
		for _, in := range installed[id] {
			if !m.applies(in) {
				continue
			}
			out = append(out, Listed{ID: id, Name: name, Marketplace: mk, Install: in, ReadFrom: m.readFrom(id, in), Enabled: m.Enabled(id)})
		}
	}
	return out, nil
}

// Active returns the plugins to load in the project: installed there
// and turned on, one per id (the most specific scope's install).
func (m *Market) Active() ([]Listed, error) {
	list, err := m.List()
	if err != nil {
		return nil, err
	}
	rank := map[string]int{ScopeLocal: 0, ScopeProject: 1, ScopeUser: 2, ScopeManaged: 3}
	best := map[string]Listed{}
	for _, p := range list {
		if !p.Enabled {
			continue
		}
		if cur, ok := best[p.ID]; !ok || rank[p.Scope] < rank[cur.Scope] {
			best[p.ID] = p
		}
	}
	out := make([]Listed, 0, len(best))
	for _, p := range best {
		out = append(out, p)
	}
	// The user's enabledPlugins also load plugins never installed here
	// (Claude Code 2.1.347; userenabled.go).
	out = append(out, m.userEnabledInPlace(best)...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Updated is the result of updating a plugin.
type Updated struct {
	ID, Name string
	Scope    string
	Old, New string
	// Current: the plugin already was at the latest version.
	Current bool
	// LFSPointers: the new version's files came with Git LFS pointers
	// in place of some of them (Claude Code 2.1.353 notes it).
	LFSPointers bool
	// ReadFrom is the marketplace folder a plugin of a local marketplace
	// loads from ("" for a cached plugin).
	ReadFrom string
}

// InPlaceNote is the line Claude Code 2.1.358 prints before "already at
// the latest version" for a plugin read from its folder (live).
func (u Updated) InPlaceNote() string {
	if !u.Current || u.ReadFrom == "" {
		return ""
	}
	return fmt.Sprintf("%s is read from its folder, %s: nothing to update. Edits there take effect at the next session start or /reload-plugins.", u.Name, u.ReadFrom)
}

// Update brings an installed plugin to the version its marketplace
// lists now.
func (m *Market) Update(ctx context.Context, spec, scope string) (Updated, error) {
	if scope == "" {
		scope = ScopeUser
	}
	installed, err := m.Installed()
	if err != nil {
		return Updated{}, err
	}
	id, ok := resolveInstalled(installed, spec)
	if !ok {
		// Claude Code 2.1.358 (live): with a marketplace the plugin is
		// "not found" under its bare name (the --json code was not seen).
		if n, mk := SplitID(spec); mk != "" {
			return Updated{}, &Failure{Text: fmt.Sprintf("Plugin %q not found", n)}
		}
		return Updated{}, failf(CodeNotInstalled, "Plugin %q is not installed", spec)
	}
	name, mk := SplitID(id)
	res := Updated{ID: id, Name: name, Scope: scope}
	idx := -1
	for i, in := range installed[id] {
		if in.Scope == scope && (scope == ScopeUser || m.applies(in)) {
			idx = i
			break
		}
	}
	if idx < 0 {
		f := failf(CodeNotInstalledAtScope, "Plugin %q is not installed at scope %s", spec, scope)
		if scope != ScopeUser && m.Project != "" {
			f.Text += " (" + m.Project + ")"
		}
		f.PluginID, f.Scope = id, scope
		return res, f
	}
	cur := installed[id][idx]
	res.Old = cur.Version
	if from := m.readFrom(id, cur); from != cur.InstallPath {
		res.ReadFrom = from
	}
	e, man, _, k, err := m.find(id)
	if err != nil {
		return res, err
	}
	if err := m.CheckPolicy(k.Source); err != nil {
		return res, err
	}
	_ = mk
	f, err := m.fetchPlugin(ctx, e, man, k)
	defer func() {
		if f.cleanup != nil {
			f.cleanup()
		}
	}()
	if err != nil {
		return res, err
	}
	version := versionOf(f.dir, e, f.commit)
	if !plainComponent(version) {
		version = "unknown"
	}
	_, statErr := os.Stat(cur.InstallPath)
	if version == cur.Version && statErr == nil && (f.commit == "" || f.commit == cur.GitCommitSha) {
		res.New, res.Current = version, true
		return res, nil
	}
	path, version, err := m.cache(f, e, mk)
	if err != nil {
		return res, err
	}
	old := cur.InstallPath
	cur.InstallPath, cur.Version, cur.LastUpdated, cur.GitCommitSha = path, version, m.stamp(), f.commit
	installed[id][idx] = cur
	_ = os.Remove(filepath.Join(path, OrphanFile))
	if old != path {
		used := false
		for _, in := range installed[id] {
			used = used || in.InstallPath == old
		}
		if !used {
			m.orphan(old)
		}
	}
	res.New, res.LFSPointers = version, f.lfsPointers
	return res, m.saveInstalled(installed)
}

// Prune removes cached plugin versions that were orphaned longer ago
// than maxAgeMs and returns the folders removed.
func (m *Market) Prune(maxAgeMs int64) []string {
	var removed []string
	marks, _ := filepath.Glob(filepath.Join(m.cacheDir(), "*", "*", "*", OrphanFile))
	for _, mark := range marks {
		b, err := os.ReadFile(mark)
		if err != nil {
			continue
		}
		at, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || m.now().UnixMilli()-at < maxAgeMs {
			continue
		}
		dir := filepath.Dir(mark)
		if os.RemoveAll(dir) == nil {
			removed = append(removed, dir)
		}
	}
	return removed
}
