// Package mcpsettings reads the MCP keys of the settings files
// (docs/config.md) with Claude Code's rules: the approvals of .mcp.json
// servers (enabledMcpjsonServers, disabledMcpjsonServers,
// enableAllProjectMcpServers), the organization's policy
// (allowedMcpServers, deniedMcpServers, allowManagedMcpServersOnly) and
// the servers it provides (managedMcpServers).
//
// The policy keys are read from the files' own JSON, so they apply
// whether or not the settings registry knows them.
package mcpsettings

import (
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/settings"
)

// Settings keys.
const (
	KeyEnableAll       = "enableAllProjectMcpServers"
	KeySkipDangerous   = "skipDangerousModePermissionPrompt"
	KeyEnabled         = "enabledMcpjsonServers"
	KeyDisabled        = "disabledMcpjsonServers"
	KeyAllowed         = "allowedMcpServers"
	KeyDenied          = "deniedMcpServers"
	KeyManagedServers  = "managedMcpServers"
	KeyManagedOnly     = "allowManagedMcpServersOnly"
	KeyStrictPlugin    = "strictPluginOnlyCustomization"
	KeyNoDirectSkills  = "disableDirectMcpSkills"
	ManagedSourceLabel = "managed settings (managedMcpServers)"
)

// Values are the MCP keys of a settings snapshot.
type Values struct {
	// Enabled and Disabled are the merged approval lists; EnableAll is
	// true when any loaded source approves every project server.
	Enabled, Disabled []string
	EnableAll         bool
	// LocalHas says that the local settings file carries one of the
	// three approval keys (reset-project-choices clears them there).
	LocalHas bool
	// Policy is the allow and deny lists.
	Policy mcp.Policy
	// Managed are the servers of managedMcpServers.
	Managed []mcp.Definition
	// Diagnostics report entries that were not used.
	Diagnostics []mcp.Diagnostic
	// SkipDangerous is skipDangerousModePermissionPrompt of the user or
	// managed settings: with it, a bypassPermissions session uses the
	// pending .mcp.json servers without asking, as in Claude Code.
	SkipDangerous bool
	// Locked is strictPluginOnlyCustomization of the managed settings
	// locking MCP (true, or a list naming "mcp"): only plugins and the
	// organization provide servers; the user, project and local scopes
	// are left out and "mcp add" refuses.
	Locked bool
	// DirectSkillsOff is disableDirectMcpSkills true in the managed
	// settings: no skill of an MCP server is listed, loaded or read.
	// In a user, project or local file the key has no effect. sxh has
	// no plans, so the skills are on unless the managed settings say
	// so (generally available in Claude Code 2.1.353).
	DirectSkillsOff bool
}

// lockedValue reads strictPluginOnlyCustomization as Claude Code does:
// true locks every surface, a list the surfaces it names.
func lockedValue(v any) (locked, valid bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case []string:
		for _, s := range x {
			if s == "mcp" {
				return true, true
			}
		}
		return false, true
	case []any:
		ok := true
		for _, s := range x {
			str, isStr := s.(string)
			ok = ok && isStr
			if str == "mcp" {
				return true, true
			}
		}
		return !ok, ok
	case json.RawMessage:
		var anyV any
		if json.Unmarshal(x, &anyV) != nil {
			return true, false
		}
		return lockedValue(anyV)
	}
	return true, false
}

// mcpLocked is the managed scope's strictPluginOnlyCustomization, read
// through the settings registry. A value of the wrong shape locks, as in
// Claude Code ("treating it as true ... until it is fixed").
func mcpLocked(snap *settings.Snapshot, managedDoc mcp.Object) bool {
	if e := snap.Entry(KeyStrictPlugin); e != nil && e.Set {
		if val, ok := e.ByScope[settings.ScopeManaged]; ok {
			locked, _ := lockedValue(val)
			return locked
		}
	}
	// The registry treats a wrong shape as unset; Claude Code locks.
	if raw, ok := managedDoc.Get(KeyStrictPlugin); ok {
		locked, _ := lockedValue(raw)
		return locked
	}
	return false
}

// Approval classifies a .mcp.json server: rejected when
// disabledMcpjsonServers names it, approved when enabledMcpjsonServers
// names it or enableAllProjectMcpServers is set, else pending.
func (v Values) Approval(name string) string {
	for _, n := range v.Disabled {
		if n == name {
			return mcp.Rejected
		}
	}
	if v.EnableAll {
		return mcp.Approved
	}
	for _, n := range v.Enabled {
		if n == name {
			return mcp.Approved
		}
	}
	return mcp.Pending
}

func add(list []string, items ...string) []string {
	for _, it := range items {
		dup := false
		for _, have := range list {
			if have == it {
				dup = true
				break
			}
		}
		if !dup {
			list = append(list, it)
		}
	}
	return list
}

// Read extracts the MCP keys of a snapshot (nil: no settings). Files
// that did not load (an untrusted workspace's project and local files,
// files with syntax errors) contribute nothing.
func Read(snap *settings.Snapshot) Values {
	var v Values
	if snap == nil {
		return v
	}
	managedOnly := false
	var managedDoc mcp.Object
	type src struct {
		scope settings.Scope
		path  string
		doc   mcp.Object
	}
	var files []src
	// Files are highest precedence first; lists accumulate lowest first.
	for i := len(snap.Files) - 1; i >= 0; i-- {
		f := snap.Files[i]
		if f.File == nil || !f.Loaded || !f.Exists || f.SyntaxError {
			continue
		}
		doc, err := mcp.ParseObject(f.Data())
		if err != nil {
			continue
		}
		files = append(files, src{f.Scope, f.Path, doc})
		if f.Scope == settings.ScopeManaged {
			managedDoc = doc
			if raw, ok := doc.Get(KeyManagedOnly); ok {
				_ = json.Unmarshal(raw, &managedOnly)
			}
			if raw, ok := doc.Get(KeyNoDirectSkills); ok {
				_ = json.Unmarshal(raw, &v.DirectSkillsOff)
			}
		}
	}
	v.Locked = mcpLocked(snap, managedDoc)
	for _, f := range files {
		var list []string
		if raw, ok := f.doc.Get(KeyEnabled); ok && json.Unmarshal(raw, &list) == nil {
			v.Enabled = add(v.Enabled, list...)
		}
		list = nil
		if raw, ok := f.doc.Get(KeyDisabled); ok && json.Unmarshal(raw, &list) == nil {
			v.Disabled = add(v.Disabled, list...)
		}
		var all bool
		if raw, ok := f.doc.Get(KeyEnableAll); ok && json.Unmarshal(raw, &all) == nil && all {
			v.EnableAll = true
		}
		if f.scope == settings.ScopeUser || f.scope == settings.ScopeManaged {
			var skip bool
			if raw, ok := f.doc.Get(KeySkipDangerous); ok && json.Unmarshal(raw, &skip) == nil && skip {
				v.SkipDangerous = true
			}
		}
		if f.scope == settings.ScopeLocal && (f.doc.Has(KeyEnabled) || f.doc.Has(KeyDisabled) || f.doc.Has(KeyEnableAll)) {
			v.LocalHas = true
		}
		entries := func(key string) ([]mcp.PolicyEntry, bool) {
			raw, ok := f.doc.Get(key)
			if !ok {
				return nil, false
			}
			var items []json.RawMessage
			if json.Unmarshal(raw, &items) != nil {
				v.Diagnostics = append(v.Diagnostics, mcp.Diagnostic{File: f.path, Path: key, Message: "expected array"})
				return nil, false
			}
			var out []mcp.PolicyEntry
			for i, it := range items {
				var e mcp.PolicyEntry
				if json.Unmarshal(it, &e) != nil || !e.Valid() {
					v.Diagnostics = append(v.Diagnostics, mcp.Diagnostic{File: f.path, Path: fmt.Sprintf("%s.%d", key, i),
						Message: `Entry must have exactly one of "serverName", "serverCommand", or "serverUrl"`})
					continue
				}
				out = append(out, e)
			}
			return out, true
		}
		if list, ok := entries(KeyDenied); ok {
			v.Policy.Denied = append(v.Policy.Denied, list...)
		}
		if !managedOnly || f.scope == settings.ScopeManaged {
			if list, ok := entries(KeyAllowed); ok {
				v.Policy.Allowed = append(v.Policy.Allowed, list...)
				v.Policy.AllowedSet = true
			}
		}
		if f.scope == settings.ScopeManaged {
			if raw, ok := f.doc.Get(KeyManagedServers); ok {
				servers, err := mcp.ParseObject(raw)
				if err != nil {
					v.Diagnostics = append(v.Diagnostics, mcp.Diagnostic{Scope: mcp.ScopeManaged, File: f.path, Path: KeyManagedServers, Message: "expected record"})
					continue
				}
				defs, diags := mcp.ParseServerMap(servers, mcp.ScopeManaged, f.path)
				v.Diagnostics = append(v.Diagnostics, diags...)
				for _, d := range defs {
					// Only remote servers, and nothing that reads the
					// environment: the organization names the address.
					if d.Entry.Type != "http" && d.Entry.Type != "sse" {
						v.Diagnostics = append(v.Diagnostics, mcp.Diagnostic{Scope: mcp.ScopeManaged, File: f.path, Path: KeyManagedServers + "." + d.Name, Server: d.Name,
							Message: `Skipped — managedMcpServers accepts only "http" and "sse" servers`})
						continue
					}
					if mcp.HasEnvRef(d.Entry.Server) {
						v.Diagnostics = append(v.Diagnostics, mcp.Diagnostic{Scope: mcp.ScopeManaged, File: f.path, Path: KeyManagedServers + "." + d.Name, Server: d.Name,
							Message: "Skipped — managedMcpServers entries cannot use ${VAR} references"})
						continue
					}
					v.Managed = append(v.Managed, d)
				}
			}
		}
	}
	return v
}

// ForCLI reads the settings of a project without a daemon: the user and
// managed files, plus the project and local files when trusted.
func ForCLI(project string, trusted bool, home string) Values {
	st := settings.NewStore(settings.ResolvePaths(), nil, home)
	return Read(st.Snapshot(project, trusted))
}
