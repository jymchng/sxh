package extmodule

// MCP skill version approval (OWN-045), as Claude Code 2.1.337 has it
// (`tWe`, `Gfa`, `Wfa`, `Zgc`):
//
//   - a skill an MCP server serves is approved per version: the hash of
//     the server's name, the SKILL.md address and the listed files
//     (mcp.SkillVersion);
//   - the permission prompt of a Skill call on it carries the version
//     and the server (tools.MCPSkill, through the Skill tool's
//     CallAbout); the permission check (internal/permissions
//     mcp_skill.go) allows only an allow rule Skill(<name>@<version>) or
//     a server-wide Skill(mcp__<server>__*);
//   - the version the check saw is kept with the call, and the load
//     refuses a skill whose served version is not that one.

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/bundledskills"
	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
)

// maxCheckedSkillVersions bounds the versions kept between a call's
// permission check and its load.
const maxCheckedSkillVersions = 512

// checkedSkills keeps, per call, the version of the MCP skill its
// permission check saw.
type checkedSkills struct {
	mu   sync.Mutex
	byID map[string]string
	ids  []string
}

func (c *checkedSkills) put(key, version string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byID == nil {
		c.byID = map[string]string{}
	}
	if _, ok := c.byID[key]; !ok {
		c.ids = append(c.ids, key)
	}
	c.byID[key] = version
	for len(c.ids) > maxCheckedSkillVersions {
		delete(c.byID, c.ids[0])
		c.ids = c.ids[1:]
	}
}

func (c *checkedSkills) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.byID[key]
	return v, ok
}

// mcpSkillEntry returns the listing entry of an MCP skill as its server
// serves it now.
func (m *Module) mcpSkillEntry(snap *snapshot, server, uri string) (mcp.SkillEntry, bool) {
	if m.pool == nil || snap == nil {
		return mcp.SkillEntry{}, false
	}
	st, ok := m.pool.State(snap.key, server)
	if !ok {
		return mcp.SkillEntry{}, false
	}
	for _, e := range st.Skills {
		if e.URI == uri {
			return e, true
		}
	}
	return mcp.SkillEntry{}, false
}

// mcpServerRulePrefix is Claude Code's `ko`: "mcp__<server>__" with the
// characters a tool name cannot hold replaced by "_".
func mcpServerRulePrefix(server string) string {
	return MCPToolPrefix + toolNameRE.ReplaceAllString(server, "_") + "__"
}

// mcpSkillServerRule is the server-wide rule Skill(mcp__<server>__*)
// that may allow a server's skills (Claude Code `Wfa`), "" when the
// server may not have one: its definition is not of the user, local,
// enterprise or managed scope (a project's or a plugin's server, or one
// added for the session), or another server's name gives the same rule.
func mcpSkillServerRule(snap *snapshot, server string) string {
	e, ok := snap.server(server)
	if !ok || e.cfg.Plugin != "" {
		return ""
	}
	switch e.cfg.Scope {
	case mcp.ScopeUser, mcp.ScopeLocal, mcp.ScopeEnterprise, mcp.ScopeManaged:
	default:
		return ""
	}
	prefix := mcpServerRulePrefix(server)
	for _, o := range snap.servers {
		if o.cfg.Name != server && mcpServerRulePrefix(o.cfg.Name) == prefix {
			return ""
		}
	}
	return prefix + "*"
}

// MCPSkillAbout implements builtin.MCPSkillAbouter: the prompt of a
// Skill call on a skill an MCP server serves. The version is kept with
// the call for the load's check.
func (l *skillLoader) MCPSkillAbout(ctx context.Context, name string) *tools.About {
	if l.snap == nil {
		return nil
	}
	if sk, _, ok := l.find(ctx, name); ok && sk.MCPServer == "" {
		// The skill's names, for the rules (permissions, skill_names.go).
		names := append([]string{sk.Name}, sk.Aliases...)
		if !skillAsks(sk) {
			return &tools.About{SkillNames: names, SkillCanonical: sk.Name, SkillForks: sk.Fork}
		}
		return &tools.About{Name: sk.Name, Description: skillShownDescription(sk), Skill: sk.Name, SkillNames: names, SkillCanonical: sk.Name, SkillForks: sk.Fork}
	}
	if l.m.pool == nil {
		return nil
	}
	sk, ok := l.m.withMCPSkills(l.snap).skill(name)
	if !ok || sk.MCPServer == "" {
		return nil
	}
	entry, ok := l.m.mcpSkillEntry(l.snap, sk.MCPServer, sk.MCPURI)
	if !ok {
		return nil
	}
	e, _ := l.snap.server(sk.MCPServer)
	ms := &tools.MCPSkill{
		Name: sk.Name, Server: sk.MCPServer, URI: entry.URI,
		Version: mcp.SkillVersion(sk.MCPServer, entry), Files: len(entry.Files),
		Description: entry.Description, ServerRule: mcpSkillServerRule(l.snap, sk.MCPServer),
		Source: relayServerSource(e.cfg),
	}
	if cc, ok := tools.CallFrom(ctx); ok && cc.CallID != "" {
		l.m.checkedSkills.put(cc.SessionID+"\x00"+cc.CallID, ms.Version)
	}
	return &tools.About{Name: sk.Name, Description: entry.Description, MCPSkill: ms}
}

// mcpSkillNotConfirmed is Claude Code's refusal (`Zgc`) of an MCP skill
// whose served version is not the one the call's check saw.
func mcpSkillNotConfirmed(name string) string {
	return fmt.Sprintf("The skill %q from an MCP server was not loaded, because sxh could not confirm that the version that the server serves now was approved. Use the %s tool once more. If the skill is refused again, stop and tell the user.", name, toolnames.Skill)
}

// checkMCPSkillVersion refuses, in a Skill call, an MCP skill whose
// version is not the one the call's permission check saw (Claude Code
// `Zgc`). A load outside a call (a line the user typed) is not checked
// here.
func (m *Module) checkMCPSkillVersion(ctx context.Context, sk string, server string, entry mcp.SkillEntry) error {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.CallID == "" {
		return nil
	}
	want, ok := m.checkedSkills.get(cc.SessionID + "\x00" + cc.CallID)
	if !ok || want != mcp.SkillVersion(server, entry) {
		return fmt.Errorf("%s", mcpSkillNotConfirmed(sk))
	}
	return nil
}

// mcpSkillTypedDenial is Claude Code's refusal (`Zgc`) of a line the
// user typed that names an MCP skill a deny rule covers: a deny rule on
// the Skill tool (the whole tool, the skill, or this version of it) or
// on the skill's server. "" when none applies.
func (m *Module) mcpSkillTypedDenial(ctx context.Context, sessionID, name, server, version string) string {
	if sessionID == "" {
		return ""
	}
	v, err := m.app.PermissionRules(ctx, sessionID, "")
	if err != nil || v == nil {
		return ""
	}
	serverTool, versioned := mcpServerRulePrefix(server), name+"@"+version
	byServer, byTool := false, false
	for _, r := range v.Rules {
		if r.NotInEffect || r.Effect != permissions.Deny {
			continue
		}
		switch {
		case r.ToolPattern == MCPToolPrefix+toolNameRE.ReplaceAllString(server, "_")+"__*" || r.ToolPattern == strings.TrimSuffix(serverTool, "__"):
			if r.ResourcePattern == "" || r.ResourcePattern == "*" {
				byServer = true
			}
		case r.ToolPattern == toolnames.Skill:
			p := r.ResourcePattern
			switch {
			case strings.HasPrefix(p, serverTool):
				byServer = true
			case p == "" || p == "*" || p == name || p == versioned || permissions.MatchGlob(p, name):
				byTool = true
			}
		}
	}
	switch {
	case byServer:
		return fmt.Sprintf("The skill \"/%s\" was not loaded, because a deny rule for its MCP server applies to it. For a skill from an MCP server, a deny rule also stops a line that the owner of the session types.", name)
	case byTool:
		return fmt.Sprintf("The skill \"/%s\" was not loaded, because a deny rule for the %s tool applies to it. For a skill from an MCP server, a deny rule also stops a line that the owner of the session types.", name, toolnames.Skill)
	}
	return ""
}

// skillsThatAsk are the bundled skills whose run the model must be
// allowed (Claude Code 2.1.354, live, xskill).
var skillsThatAsk = map[string]bool{
	"claude-api": true, "fewer-permission-prompts": true, "keybindings-help": true,
	"loop": true, codereview.SecurityName: true, "update-config": true,
}

// skillAsks reports whether the model's call of a skill asks: the skill
// says more about itself than text, model and place (permissions/skill.go).
func skillAsks(sk extensions.Skill) bool {
	if sk.Scope == extensions.ScopeBundled {
		return skillsThatAsk[sk.Name]
	}
	return len(sk.AllowedTools)+len(sk.DisallowedTools) > 0 || len(sk.Hooks) > 0 || sk.Shell != ""
}

// skillShownDescription is the description the prompt shows.
func skillShownDescription(sk extensions.Skill) string {
	if b, ok := bundledskills.Lookup(sk.Name); ok && sk.Scope == extensions.ScopeBundled {
		return b.Description
	}
	return sk.Description
}
