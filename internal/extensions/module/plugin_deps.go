package extmodule

import (
	"sort"

	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// StatusUnsatisfied is the status of an enabled plugin that does not
// load because a dependency is missing, off, or at a version outside the
// range it asks for (Claude Code's dependency-unsatisfied and
// dependency-version-unsatisfied load errors).
const StatusUnsatisfied = "unsatisfied"

// depNode is one plugin the dependency check sees.
type depNode struct {
	id, marketplace, version string
	enabled                  bool
	deps                     []plugins.Dependency
}

// checkPluginDeps returns the dependency errors of the enabled plugins,
// by id. A plugin that does not load counts as off for the plugins that
// need it, until nothing changes.
func checkPluginDeps(nodes []depNode) map[string][]plugins.DepError {
	out := map[string][]plugins.DepError{}
	on := map[string]bool{}
	for _, n := range nodes {
		on[n.id] = on[n.id] || n.enabled
	}
	for changed := true; changed; {
		changed = false
		avail := map[string]plugins.DepState{}
		for _, n := range nodes {
			st := avail[n.id]
			if st.Version == "" {
				st.Version = n.version
			}
			st.Enabled = st.Enabled || on[n.id] && n.enabled
			avail[n.id] = st
		}
		for _, n := range nodes {
			if !n.enabled || !on[n.id] || len(n.deps) == 0 {
				continue
			}
			if errs := plugins.CheckDependencies(n.id, n.marketplace, n.deps, avail); len(errs) > 0 {
				out[n.id] = errs
				on[n.id] = false
				changed = true
			}
		}
	}
	return out
}

// dropUnsatisfied takes the plugins whose dependencies are unmet out of
// the enabled list of a snapshot being built, marks their entries and
// reports each error.
func dropUnsatisfied(snap *snapshot, enabled []*plugins.Plugin, problem func(path, msg string)) []*plugins.Plugin {
	var nodes []depNode
	for _, e := range snap.plugins {
		nodes = append(nodes, depNode{id: e.p.ID(), marketplace: e.p.Marketplace, version: e.p.Version, enabled: e.status == "enabled", deps: e.p.Manifest.Dependencies})
	}
	bad := checkPluginDeps(nodes)
	if len(bad) == 0 {
		return enabled
	}
	kept := enabled[:0:0]
	for _, p := range enabled {
		if _, ok := bad[p.ID()]; !ok {
			kept = append(kept, p)
		}
	}
	for i := range snap.plugins {
		e := &snap.plugins[i]
		errs, ok := bad[e.p.ID()]
		if !ok || e.status != "enabled" {
			continue
		}
		e.status = StatusUnsatisfied
		for _, de := range errs {
			problem(e.p.Dir, de.Message)
			snap.pluginErrors++
		}
	}
	return kept
}

// listDependencyErrors marks the plugin.list rows whose dependencies are
// unmet: status unsatisfied, dependency_errors and problems.
func listDependencyErrors(rows []dto.PluginInfo) {
	var nodes []depNode
	idOf := func(r dto.PluginInfo) string {
		if r.ID != "" {
			return r.ID
		}
		return r.Name
	}
	for _, r := range rows {
		var deps []plugins.Dependency
		for _, d := range r.Dependencies {
			deps = append(deps, plugins.Dependency{Name: d.Name, Version: d.Version, Marketplace: d.Marketplace})
		}
		nodes = append(nodes, depNode{id: idOf(r), marketplace: r.Marketplace, version: r.Version, enabled: r.Status == "enabled", deps: deps})
	}
	bad := checkPluginDeps(nodes)
	for i := range rows {
		errs, ok := bad[idOf(rows[i])]
		if !ok || rows[i].Status != "enabled" {
			continue
		}
		rows[i].Status = StatusUnsatisfied
		for _, e := range errs {
			rows[i].DependencyErrors = append(rows[i].DependencyErrors, dto.PluginDependencyError{Type: e.Type, Dependency: e.Dependency, Message: e.Message})
			rows[i].Problems = append(rows[i].Problems, e.Message)
		}
	}
}

// dependencyList is the plugin.list form of a plugin's dependencies.
func dependencyList(p *plugins.Plugin) []dto.PluginDependency {
	var out []dto.PluginDependency
	for _, d := range p.Manifest.Dependencies {
		out = append(out, dto.PluginDependency{ID: d.ID(p.Marketplace), Name: d.Name, Version: d.Version, Marketplace: d.Marketplace})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
