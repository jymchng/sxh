package market

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/plugins"
)

// Plugin dependencies at install, enable, disable and prune (Claude
// Code 2.1.339; docs plugins/dependencies and plugins/install, "Plugins
// with dependencies"). Built from a best guess: the docs give the
// behaviour and the error texts; the install record's "autoInstalled"
// flag and the wording of the success and refusal lines are sxh's.

// DepsOf reads the dependencies declared by the plugin in dir.
func DepsOf(dir string) []plugins.Dependency {
	p := pluginManifest(dir)
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var man struct {
		Dependencies []plugins.Dependency `json:"dependencies"`
	}
	if json.Unmarshal(b, &man) != nil {
		return nil
	}
	return man.Dependencies
}

// noDependencyInstall: Claude Code installs no dependency while
// non-essential traffic is turned off.
func noDependencyInstall() bool {
	v, _ := envx.Lookup("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC")
	return v != "" && v != "0" && !strings.EqualFold(v, "false")
}

// depPlan is one dependency an install brings.
type depPlan struct {
	id string
	// rec is the new install record; existing marks a dependency that
	// was already installed at the scope.
	rec      Install
	existing bool
	version  string
	cleanup  func()
}

// need collects the version ranges a dependency is required with.
type need struct {
	raws []string
	by   []string
}

// allowsCross reports whether marketplace mk lets its plugins depend on
// plugins of marketplace other (allowCrossMarketplaceDependenciesOn in
// its marketplace.json).
func (m *Market) allowsCross(mk, other string) bool {
	if mk == "" || mk == other {
		return true
	}
	man, _, err := m.Catalog(mk)
	if err != nil {
		return false
	}
	for _, a := range man.AllowCrossMarketplaceDependenciesOn {
		if a == other || a == "*" {
			return true
		}
	}
	return false
}

// gitTagVersions lists the versions of a plugin's "<name>--v<version>"
// tags in a repository.
func (m *Market) gitTagVersions(ctx context.Context, url, name string) ([]plugins.Version, map[string]string) {
	tags, err := m.fetcher().Tags(ctx, url)
	if err != nil {
		return nil, nil
	}
	var out []plugins.Version
	byVer := map[string]string{}
	for _, t := range tags {
		rest, ok := strings.CutPrefix(t, name+"--v")
		if !ok {
			continue
		}
		v, err := plugins.ParseVersion(rest)
		if err != nil {
			continue
		}
		out = append(out, v)
		byVer[v.String()] = t
	}
	return out, byVer
}

// resolveDeps plans the dependencies of a plugin about to be installed
// at scope (root is its id, dir its files), transitively. It fetches and
// caches what is missing; nothing is recorded. unresolved lists the
// dependencies left out while non-essential traffic is off.
func (m *Market) resolveDeps(ctx context.Context, root, dir, scope string, installed map[string][]Install) (plan []depPlan, unresolved []string, err error) {
	type item struct{ id, dir string }
	queue := []item{{root, dir}}
	seen := map[string]bool{root: true}
	needs := map[string]*need{}
	index := map[string]int{}
	fail := func(e error) ([]depPlan, []string, error) {
		for _, p := range plan {
			if p.cleanup != nil {
				p.cleanup()
			}
		}
		return nil, nil, e
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		_, curMk := SplitID(cur.id)
		for _, d := range DepsOf(cur.dir) {
			did := d.ID(curMk)
			_, dmk := SplitID(did)
			if !m.allowsCross(curMk, dmk) {
				return fail(fmt.Errorf("Dependency %q (required by %s) is in marketplace %q, which is not in the allowlist", did, cur.id, dmk))
			}
			n := needs[did]
			if n == nil {
				n = &need{}
				needs[did] = n
			}
			if d.Version != "" {
				if _, err := plugins.ParseRange(d.Version); err != nil {
					return fail(fmt.Errorf("Plugin %q has an invalid version requirement among: %s", cur.id, d.Version))
				}
				n.raws = append(n.raws, d.Version)
				n.by = append(n.by, cur.id)
			}
			if seen[did] {
				continue
			}
			seen[did] = true
			if in, ok := m.installedAt(installed, did, scope); ok {
				index[did] = len(plan)
				plan = append(plan, depPlan{id: did, rec: in, existing: true, version: in.Version})
				queue = append(queue, item{did, m.readFrom(did, in)})
				continue
			}
			e, man, mk, k, err := m.find(did)
			// Claude Code 2.1.358 (live): a dependency of a local
			// marketplace (a folder or a file) is installed with
			// non-essential traffic off; nothing is fetched for it.
			if noDependencyInstall() && (err != nil || k.Source.Source != SourceDirectory && k.Source.Source != SourceFile) {
				unresolved = append(unresolved, did)
				continue
			}
			if err != nil {
				return fail(fmt.Errorf("Dependency %q (required by %s) not found. Is the %q marketplace added? Add the dependency's marketplace, then re-run install.", did, cur.id, dmk))
			}
			if err := m.CheckPolicy(k.Source); err != nil {
				return fail(err)
			}
			ref := ""
			if src, err := e.PluginSource(man); err == nil && len(n.raws) > 0 && src.Kind != PluginRelative && src.Kind != PluginNPM {
				var ranges []plugins.Range
				for _, r := range n.raws {
					rg, _ := plugins.ParseRange(r)
					ranges = append(ranges, rg)
				}
				versions, byVer := m.gitTagVersions(ctx, src.GitURL(), e.Name)
				best, ok := plugins.Highest(versions, ranges...)
				if !ok {
					return fail(fmt.Errorf("Dependency %q has no git tag satisfying %s", did, strings.Join(n.raws, " ")))
				}
				ref = byVer[best.String()]
			}
			f, err := m.fetchPluginAt(ctx, e, man, k, ref)
			if err != nil {
				if f.cleanup != nil {
					f.cleanup()
				}
				return fail(fmt.Errorf("Dependency %q (required by %s): %v", did, cur.id, err))
			}
			path, version, err := m.cache(f, e, mk)
			if f.cleanup != nil {
				f.cleanup()
			}
			if err != nil {
				return fail(err)
			}
			now := m.stamp()
			rec := Install{Scope: scope, InstallPath: path, Version: version, InstalledAt: now, LastUpdated: now, GitCommitSha: f.commit, AutoInstalled: true}
			if scope != ScopeUser {
				rec.ProjectPath = m.Project
			}
			index[did] = len(plan)
			plan = append(plan, depPlan{id: did, rec: rec, version: version, cleanup: func() { m.orphan(path) }})
			queue = append(queue, item{did, m.readFrom(did, rec)})
		}
	}
	// Every range a dependency is required with must hold together.
	ids := make([]string, 0, len(needs))
	for id := range needs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		n := needs[id]
		if len(n.raws) < 2 {
			continue
		}
		var ranges []plugins.Range
		for _, r := range n.raws {
			rg, _ := plugins.ParseRange(r)
			ranges = append(ranges, rg)
		}
		i, ok := index[id]
		if !ok {
			continue
		}
		v, err := plugins.ParseVersion(plan[i].version)
		if err != nil {
			continue
		}
		if _, ok := plugins.Highest([]plugins.Version{v}, ranges...); !ok {
			return fail(fmt.Errorf("Dependency %q has conflicting version requirements (no version satisfies all of: %s)", id, strings.Join(n.raws, ", ")))
		}
	}
	return plan, unresolved, nil
}

// installedAt returns the install of id at scope that counts in the
// project, when its files are there.
func (m *Market) installedAt(installed map[string][]Install, id, scope string) (Install, bool) {
	for _, in := range installed[id] {
		if in.Scope == scope && (scope == ScopeUser || m.applies(in)) {
			if _, err := os.Stat(in.InstallPath); err == nil {
				return in, true
			}
		}
	}
	return Install{}, false
}

// commitDeps records the planned dependencies and turns them on at
// scope. It returns the ids it installed or turned on.
func (m *Market) commitDeps(plan []depPlan, scope string, installed map[string][]Install) ([]string, error) {
	var ids []string
	for _, p := range plan {
		if p.existing {
			if m.Settings != nil {
				if v, set := m.enabledIn(scope, p.id); set && !v || !set && !m.Enabled(p.id) {
					if err := m.Settings.SetEntry(scope, KeyEnabledPlugins, p.id, true); err != nil {
						return ids, err
					}
					ids = append(ids, p.id)
				}
			}
			continue
		}
		var kept []Install
		for _, in := range installed[p.id] {
			if in.Scope == scope && (scope == ScopeUser || m.applies(in)) {
				continue
			}
			kept = append(kept, in)
		}
		installed[p.id] = append(kept, p.rec)
		ids = append(ids, p.id)
	}
	if err := m.saveInstalled(installed); err != nil {
		return ids, err
	}
	if m.Settings != nil {
		for _, p := range plan {
			if p.existing {
				continue
			}
			if err := m.Settings.SetEntry(scope, KeyEnabledPlugins, p.id, true); err != nil {
				return ids, err
			}
		}
	}
	return ids, nil
}

// dependents returns the enabled plugins of the project that declare id
// as a dependency, sorted.
func (m *Market) dependents(id string) []string {
	list, err := m.Active()
	if err != nil {
		return nil
	}
	var out []string
	states := m.DependencyStates()
	for _, p := range list {
		if p.ID == id {
			continue
		}
		// A plugin that does not load for its dependencies holds nothing
		// (Claude Code 2.1.358, live).
		if len(m.DependencyErrors(p, states)) > 0 {
			continue
		}
		_, mk := SplitID(p.ID)
		for _, d := range DepsOf(p.ReadFrom) {
			if d.ID(mk) == id {
				out = append(out, p.ID)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// installedOutOfRange is the failure for a direct dependency of the
// plugin in dir that was installed before, at a version its range
// leaves out.
func (m *Market) installedOutOfRange(id, dir, scope string, before map[string]Install) error {
	_, mk := SplitID(id)
	for _, d := range DepsOf(dir) {
		in, was := before[d.ID(mk)]
		if !was || d.Version == "" {
			continue
		}
		r, err := plugins.ParseRange(d.Version)
		if err != nil {
			continue
		}
		if v, err := plugins.ParseVersion(in.Version); err != nil || !r.Match(v) {
			return &Failure{Text: fmt.Sprintf("Dependency %q is installed at %s, which does not satisfy: %s. To look for a version in range, run `sxh plugin update %s`", d.ID(mk), in.Version, d.Version, d.ID(mk))}
		}
	}
	return nil
}

// NeededBy names the enabled plugins that declare the installed plugin
// spec as a dependency, without their marketplaces.
func (m *Market) NeededBy(spec string) []string {
	installed, err := m.Installed()
	if err != nil {
		return nil
	}
	id, ok := resolveInstalled(installed, spec)
	if !ok {
		return nil
	}
	var out []string
	for _, d := range m.dependents(id) {
		n, _ := SplitID(d)
		out = append(out, n)
	}
	return out
}

// DependencyStates returns what CheckDependencies needs to know of the
// installed plugins of the project: each id's version and whether it is
// on.
func (m *Market) DependencyStates() map[string]plugins.DepState {
	out := map[string]plugins.DepState{}
	list, err := m.List()
	if err != nil {
		return out
	}
	for _, p := range list {
		st := out[p.ID]
		st.Version = p.Version
		st.Enabled = st.Enabled || p.Enabled
		out[p.ID] = st
	}
	return out
}

// Pruned is one auto-installed dependency prune removes.
type Pruned struct {
	ID    string
	Scope string
}

// Prunable lists the auto-installed plugins at scope that no installed
// plugin of the project needs any more (transitively).
func (m *Market) Prunable(scope string) ([]Pruned, error) {
	installed, err := m.Installed()
	if err != nil {
		return nil, err
	}
	needed := map[string]bool{}
	var queue []string
	for _, id := range sortedIDs(installed) {
		for _, in := range installed[id] {
			if m.applies(in) && !in.AutoInstalled {
				queue = append(queue, id)
				needed[id] = true
				break
			}
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		_, mk := SplitID(id)
		for _, in := range installed[id] {
			if !m.applies(in) {
				continue
			}
			for _, d := range DepsOf(m.readFrom(id, in)) {
				did := d.ID(mk)
				if !needed[did] {
					needed[did] = true
					queue = append(queue, did)
				}
			}
		}
	}
	var out []Pruned
	for _, id := range sortedIDs(installed) {
		if needed[id] {
			continue
		}
		for _, in := range installed[id] {
			if in.AutoInstalled && in.Scope == scope && (scope == ScopeUser || m.applies(in)) {
				out = append(out, Pruned{ID: id, Scope: scope})
			}
		}
	}
	return out, nil
}

// MarkManual clears the auto-installed flag of an install (a plugin the
// user installs by name after it came as a dependency). It reports
// whether the flag was set.
func (m *Market) markManual(installed map[string][]Install, id, scope string) bool {
	for i, in := range installed[id] {
		if in.AutoInstalled && in.Scope == scope && (scope == ScopeUser || m.applies(in)) {
			installed[id][i].AutoInstalled = false
			return true
		}
	}
	return false
}

// orphanUnused marks a cached version no install record uses.
func (m *Market) orphanUnused(installed map[string][]Install, path string) {
	for _, ins := range installed {
		for _, in := range ins {
			if in.InstallPath == path {
				return
			}
		}
	}
	m.orphan(path)
}

// DependencyErrors returns the dependency errors of an enabled install
// (nil for a disabled one).
func (m *Market) DependencyErrors(p Listed, states map[string]plugins.DepState) []plugins.DepError {
	if !p.Enabled {
		return nil
	}
	// Claude Code 2.1.358 (live) reports the first dependency that is
	// not met, and no more.
	errs := plugins.CheckDependencies(p.ID, p.Marketplace, DepsOf(p.ReadFrom), states)
	if len(errs) > 1 {
		errs = errs[:1]
	}
	return errs
}
