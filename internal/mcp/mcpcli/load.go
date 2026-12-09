package mcpcli

import (
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcpsettings"
)

// view is the server set of the project, as Claude Code's commands see
// it: every scope merged, the .mcp.json servers that wait for approval
// and those rejected kept apart.
type view struct {
	store    *mcp.Store
	trusted  bool
	settings mcpsettings.Values
	// servers are in listing order (plugin, user, project, local,
	// managed; enterprise alone when managed-mcp.json exists).
	servers  []mcp.Resolved
	pending  map[string]bool
	rejected map[string]bool
	// rejectedStatus is the status text of a rejected server.
	rejectedStatus string
	off            map[string]bool
	// blocked are the servers the managed policy refuses
	// (allowedMcpServers, deniedMcpServers).
	blocked []mcp.Resolved
	// locked says that strictPluginOnlyCustomization locks MCP: the
	// user, project and local scopes are left out.
	locked bool
	// enterprise says that managed-mcp.json has exclusive control.
	enterprise bool
	// diagnostics are the problems of the files read.
	diagnostics []mcp.Diagnostic
	// defs are the definitions of each file scope (user, project,
	// local, enterprise), before the scopes are merged.
	defs map[string][]mcp.Definition
}

func (v *view) find(name string) (mcp.Resolved, bool) {
	for _, s := range v.servers {
		if s.Name == name {
			return s, true
		}
	}
	return mcp.Resolved{}, false
}

// usable lists the names that are neither pending nor rejected.
func (v *view) usable() []string {
	var out []string
	for _, s := range v.servers {
		if !v.pending[s.Name] && !v.rejected[s.Name] {
			out = append(out, s.Name)
		}
	}
	return out
}

// load reads the scopes of the project.
func (e *Env) load() *view {
	st := e.store()
	choices := st.Choices()
	v := &view{store: st, trusted: choices.Trusted, pending: map[string]bool{}, rejected: map[string]bool{}, off: map[string]bool{}, rejectedStatus: e.statusRejected()}
	if e.Settings != nil {
		v.settings = e.Settings(st.Project, v.trusted)
	}
	in := mcp.Inputs{Policy: v.settings.Policy, Managed: v.settings.Managed, Off: map[string]bool{}, Files: map[string]string{
		mcp.ScopeUser: st.GlobalPath(), mcp.ScopeLocal: st.DescribeFile(mcp.ScopeLocal), mcp.ScopeProject: mcp.ProjectFilePath(st.Project),
		mcp.ScopeEnterprise: st.EnterprisePath(), mcp.ScopeManaged: mcpsettings.ManagedSourceLabel,
	}}
	var d []mcp.Diagnostic
	in.User, d = st.User()
	v.diagnostics = append(v.diagnostics, d...)
	in.Local, d = st.Local()
	v.diagnostics = append(v.diagnostics, d...)
	in.Project, d = st.ProjectScope()
	v.diagnostics = append(v.diagnostics, d...)
	in.Enterprise, d, in.EnterprisePresent = st.Enterprise()
	v.diagnostics = append(v.diagnostics, d...)
	v.diagnostics = append(v.diagnostics, v.settings.Diagnostics...)
	v.enterprise = in.EnterprisePresent
	v.locked = v.settings.Locked
	v.defs = map[string][]mcp.Definition{mcp.ScopeUser: in.User, mcp.ScopeLocal: in.Local, mcp.ScopeProject: in.Project, mcp.ScopeEnterprise: in.Enterprise, mcp.ScopeManaged: v.settings.Managed}
	if v.locked {
		in.User, in.Local, in.Project = nil, nil, nil
	}
	if e.Plugins != nil {
		in.Plugin = e.Plugins(st.Project, v.trusted)
	}
	for _, n := range choices.Off {
		in.Off[n] = true
		v.off[n] = true
	}
	in.Approval = func(name string) string {
		a := v.settings.Approval(name)
		// The project's keys of the global file (the place of older
		// Claude Code versions, which it still reads).
		if a != mcp.Rejected && contains(choices.Disabled, name) {
			a = mcp.Rejected
		}
		if a == mcp.Pending && (choices.EnableAll || contains(choices.Enabled, name)) {
			a = mcp.Approved
		}
		return a
	}
	res := mcp.Resolve(in)
	for _, s := range res.Servers {
		switch s.State {
		case mcp.StatePending:
			v.pending[s.Name] = true
		case mcp.StateRejected:
			v.rejected[s.Name] = true
		}
	}
	v.servers = res.Servers
	v.blocked = res.BlockedServers
	return v
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
