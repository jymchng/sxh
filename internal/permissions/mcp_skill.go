package permissions

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/tools"
)

// MCP skill version approval (OWN-045), as Claude Code 2.1.337 checks a
// Skill call on a skill an MCP server serves (`Gfa`, `Wfa`, `G$a`):
//
//   - only an allow rule Skill(<name>@<version>) from the user settings,
//     the managed settings or the session, or a server-wide rule
//     Skill(mcp__<server>__*) from the user or managed settings (when the
//     server may have one: tools.MCPSkill.ServerRule), allows it; a rule
//     on the whole Skill tool, or on the skill without a version, does
//     not;
//   - plan mode and an ask rule (on the skill, the whole tool or the
//     server) always ask; bypassPermissions allows, dontAsk refuses, auto
//     mode has its classifier answer;
//   - a deny rule on this version, or on the server, refuses it;
//   - "Allow this version" writes Skill(<name>@<version>) to the user
//     settings.
//
// The organization's limit on a claude.ai connector (`VKt`) has no sxh
// counterpart: sxh has no claude.ai connectors.

// SkillTool is the skill tool's name.
const SkillTool = "Skill"

// Texts of Claude Code 2.1.337 ("Claude" reads "sxh").
const (
	// MCPSkillChanged starts the prompt when a saved rule names another
	// version of the skill.
	MCPSkillChanged = "Skill changed."
	// mcpSkillProvider is `j$a`.
	mcpSkillProvider = "Its provider can change it at any time."
)

// mcpSkillVersionRe is a versioned skill rule's tail (`o`).
var mcpSkillVersionRe = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// mcpToolNameRe are the characters a tool name cannot hold.
var mcpToolNameRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// MCPSkillRule is the rule an approval of this version saves (`Ctt`).
func MCPSkillRule(ms *tools.MCPSkill) string { return ms.Name + "@" + ms.Version }

// mcpServerToolPrefix is "mcp__<server>__" (`ko`).
func mcpServerToolPrefix(server string) string {
	return "mcp__" + mcpToolNameRe.ReplaceAllString(server, "_") + "__"
}

// MCPSkillShortVersion is the version as the prompt shows it: its first
// 15 characters and "…" (`WQo`).
func MCPSkillShortVersion(v string) string {
	r := []rune(v)
	if len(r) > 15 {
		r = r[:15]
	}
	return string(r) + "…"
}

// mcpServerShown is the server as a prompt names it (`ffi`): `the MCP
// server "<name>"`, or "an MCP server whose name cannot be shown" when
// the name holds characters a prompt does not show.
func mcpServerShown(server string) string {
	if !mcpServerNameShown(server) {
		return "an MCP server whose name cannot be shown"
	}
	return `the MCP server "` + server + `"`
}

// mcpServerNameShown reports whether a prompt may show a server's name.
func mcpServerNameShown(server string) bool {
	if strings.TrimSpace(server) == "" {
		return false
	}
	for _, r := range server {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '"' {
			return false
		}
	}
	return true
}

// MCPSkillFacts is `a`: "Its provider can change it at any time.
// Version <short>, from the MCP server "<server>"."
func MCPSkillFacts(ms *tools.MCPSkill) string {
	return mcpSkillProvider + " Version " + MCPSkillShortVersion(ms.Version) + ", from " + mcpServerShown(ms.Server) + "."
}

func changedPrefix(changed bool) string {
	if changed {
		return MCPSkillChanged + " "
	}
	return ""
}

// MCPSkillSummary is the prompt's text (`G$a`): `Load skill "<name>". It
// can direct sxh to run code. …`, after "Skill changed." when a saved
// rule names another version.
func MCPSkillSummary(ms *tools.MCPSkill, changed bool) string {
	return changedPrefix(changed) + `Load skill "` + ms.Name + `". It can direct sxh to run code. ` + MCPSkillFacts(ms)
}

// MCPSkillRelayDescription is the description of a relayed prompt
// (`uos`): "This skill can direct sxh to run code. …".
func MCPSkillRelayDescription(ms *tools.MCPSkill) string {
	return changedPrefix(ms.Changed) + "This skill can direct sxh to run code. " + MCPSkillFacts(ms)
}

// MCPSkillPlanReason is the reason in plan mode (`Pmt`).
func MCPSkillPlanReason(name string) string { return "Cannot call " + name + " while in plan mode." }

// MCPSkillNeedsApproval is what the model is told when nobody can be
// asked (`Gfa`'s message).
func MCPSkillNeedsApproval(ms *tools.MCPSkill) string {
	where := " and its MCP server"
	if !mcpServerNameShown(ms.Server) {
		where = ""
	}
	return MCPSkillSummary(ms, false) + " This skill needs approval before it loads. A person can approve it in an interactive sxh session, where the permission dialog names the skill" + where + ". Do not try to approve it yourself."
}

// MCPSkillAllowLabel is the answer that saves the version's rule
// (`VRn`: "Allow this version of <name> (saved in your user settings)").
func MCPSkillAllowLabel(name string) string {
	return "Allow this version of " + name + " (saved in your user settings)"
}

// mcpSkillCall reports whether q is a Skill call on an MCP server's
// skill.
func mcpSkillCall(q Query) bool { return q.MCPSkill != nil && q.Tool == SkillTool }

// versionSources are the sources whose Skill(<name>@<version>) allows
// (`E`: userSettings, policySettings, session).
func versionSource(r PolicyRule) bool {
	switch r.Source {
	case SourceSession:
		return true
	case SourceSettings:
		return r.Scope == "user" || r.Scope == managedScope
	}
	return false
}

// serverSource: the sources of a server-wide rule (`M`).
func serverSource(r PolicyRule) bool {
	return r.Source == SourceSettings && (r.Scope == "user" || r.Scope == managedScope)
}

// mcpServerRuleCovers reports whether a deny or ask rule names the
// skill's server: mcp__<server> (or mcp__<server>__*) on the whole
// server, or Skill(mcp__<server>__…).
func mcpServerRuleCovers(r PolicyRule, ms *tools.MCPSkill) bool {
	prefix := mcpServerToolPrefix(ms.Server)
	raw := "mcp__" + ms.Server + "__"
	whole := r.ResourcePattern == "" || r.ResourcePattern == "*"
	switch {
	case r.ToolPattern == prefix+"*" || r.ToolPattern == raw+"*" || r.ToolPattern == strings.TrimSuffix(prefix, "__") || r.ToolPattern == strings.TrimSuffix(raw, "__"):
		return whole
	case r.ToolPattern == SkillTool:
		return strings.HasPrefix(r.ResourcePattern, prefix) || strings.HasPrefix(r.ResourcePattern, raw)
	}
	return false
}

// mcpSkillRuleCovers reports whether a deny or ask rule covers the skill
// beyond what the generic match finds: this version of it, or its
// server.
func mcpSkillRuleCovers(r PolicyRule, ms *tools.MCPSkill) bool {
	if r.NotInEffect {
		return false
	}
	if r.ToolPattern == SkillTool && r.ResourcePattern == MCPSkillRule(ms) {
		return true
	}
	return mcpServerRuleCovers(r, ms)
}

// mcpSkillAskRule returns the ask rule on the skill: a settings ask rule
// the generic match finds (the skill or the whole tool), one on this
// version, or one on its server.
func mcpSkillAskRule(q Query, rs RuleSet) *PolicyRule {
	if r := firstMatch(rs.Settings, q, Ask); r != nil {
		return r
	}
	for i := range rs.Settings {
		if r := rs.Settings[i]; r.Effect == Ask && mcpSkillRuleCovers(r, q.MCPSkill) {
			return &rs.Settings[i]
		}
	}
	return nil
}

// mcpSkillAllowRule returns the rule that allows this version: a
// versioned rule, else the server-wide rule. changed reports a versioned
// rule of the same skill for another version.
func mcpSkillAllowRule(q Query, rs RuleSet) (allow *PolicyRule, changed bool) {
	ms := q.MCPSkill
	want := MCPSkillRule(ms)
	layers := [][]PolicyRule{rs.Session, rs.Settings}
	for _, layer := range layers {
		for i := range layer {
			r := layer[i]
			if r.NotInEffect || r.Effect != Allow || r.ToolPattern != SkillTool || !versionSource(r) {
				continue
			}
			if r.ResourcePattern == want {
				return &layer[i], false
			}
		}
	}
	if ms.ServerRule != "" {
		for i := range rs.Settings {
			r := rs.Settings[i]
			if !r.NotInEffect && r.Effect == Allow && r.ToolPattern == SkillTool && serverSource(r) && r.ResourcePattern == ms.ServerRule {
				return &rs.Settings[i], false
			}
		}
	}
	for _, layer := range layers {
		for _, r := range layer {
			if !r.NotInEffect && r.Effect == Allow && r.ToolPattern == SkillTool && versionSource(r) &&
				strings.HasPrefix(r.ResourcePattern, ms.Name+"@sha256:") && mcpSkillVersionRe.MatchString(r.ResourcePattern) {
				changed = true
			}
		}
	}
	return nil, changed
}

// evaluateMCPSkill decides a Skill call on an MCP server's skill once
// the generic deny rules have not refused it. finish applies dontAsk.
func evaluateMCPSkill(q Query, rs RuleSet, set, finish func(Effect, Source, string, string) Verdict) Verdict {
	ms := q.MCPSkill
	for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace, rs.Settings, rs.Config} {
		for i := range layer {
			if r := layer[i]; r.Effect == Deny && mcpSkillRuleCovers(r, ms) {
				return set(Deny, r.Source, r.ID, "denied by "+ruleLabel(&layer[i]))
			}
		}
	}
	ask := mcpSkillAskRule(q, rs)
	plan := q.Mode == ModePlan
	allow, changed := mcpSkillAllowRule(q, rs)
	ms.Changed = allow == nil && changed
	if allow != nil && ask == nil && !plan {
		return set(Allow, allow.Source, allow.ID, "allowed by "+ruleLabel(allow))
	}
	if ask != nil {
		v := finish(Ask, ask.Source, ask.ID, askRuleReason(ask, q.Mode))
		v.UserAsk = v.Effect == Ask
		return v
	}
	switch {
	case q.Mode == ModeBypass:
		return finish(Allow, SourceMode, "", bypassReason)
	case plan && q.BypassStarted:
		return finish(Allow, SourceMode, "", planBypassReason)
	}
	reason := MCPSkillSummary(ms, ms.Changed)
	if plan {
		reason = MCPSkillPlanReason(ms.Name)
	}
	v := finish(Ask, SourceDefault, "", reason)
	if v.Effect == Ask && (q.Mode == ModeAuto || (plan && q.PlanAuto)) {
		v.Classify = true
	}
	return v
}

// mcpSkillGrantOptions are the answers of an MCP skill's prompt: "Allow
// once" and, unless an ask rule asked or the server's name cannot be
// shown, "Allow this version of <name> (saved in your user settings)".
func mcpSkillGrantOptions(q Query, rs RuleSet) []GrantOption {
	out := []GrantOption{{Scope: ScopeOnce, Label: "Allow once"}}
	if q.ManagedRulesOnly || mcpSkillAskRule(q, rs) != nil || !mcpServerNameShown(q.MCPSkill.Server) {
		return out
	}
	return append(out, GrantOption{Scope: ScopeUser, SettingsRules: []string{SkillTool + "(" + MCPSkillRule(q.MCPSkill) + ")"},
		Label: MCPSkillAllowLabel(q.MCPSkill.Name)})
}
