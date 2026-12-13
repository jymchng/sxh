package permissions

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// testVersion is a version as mcp.SkillVersion gives it.
var testVersion = "sha256:" + strings.Repeat("0123456789abcdef", 4)

func skillQuery(mode Mode) Query {
	qq := q(mode, SkillTool, []string{EffectClassRead}, "docs:greet")
	qq.MCPSkill = &tools.MCPSkill{Name: "docs:greet", Server: "docs", Version: testVersion, Files: 2, ServerRule: "mcp__docs__*"}
	return qq
}

func scoped(t *testing.T, scope, text string, effect Effect) []PolicyRule {
	t.Helper()
	rules := mustParse(t, text, effect)
	for i := range rules {
		rules[i].Source, rules[i].Scope = SourceSettings, scope
	}
	return rules
}

// OWN-045: a Skill call on an MCP server's skill is allowed only by
// Skill(<name>@<version>) from the user or managed settings or the
// session, or by the server-wide Skill(mcp__<server>__*); a rule on the
// whole tool or on the skill without a version asks.
func TestMCPSkillVersionRules(t *testing.T) {
	versioned := "Skill(docs:greet@" + testVersion + ")"
	cases := []struct {
		name  string
		rules []PolicyRule
		want  Effect
	}{
		{"no rule", nil, Ask},
		{"whole tool", scoped(t, "user", "Skill", Allow), Ask},
		{"skill without version", scoped(t, "user", "Skill(docs:greet)", Allow), Ask},
		{"versioned, user", scoped(t, "user", versioned, Allow), Allow},
		{"versioned, managed", scoped(t, managedScope, versioned, Allow), Allow},
		{"versioned, project", scoped(t, "project", versioned, Allow), Ask},
		{"versioned, local", scoped(t, "local", versioned, Allow), Ask},
		{"other version", scoped(t, "user", "Skill(docs:greet@sha256:"+strings.Repeat("f", 64)+")", Allow), Ask},
		{"server-wide, user", scoped(t, "user", "Skill(mcp__docs__*)", Allow), Allow},
		{"server-wide, project", scoped(t, "project", "Skill(mcp__docs__*)", Allow), Ask},
		{"versioned deny", scoped(t, "project", versioned, Deny), Deny},
		{"server deny", scoped(t, "project", "mcp__docs", Deny), Deny},
		{"skill deny", scoped(t, "project", "Skill(docs:greet)", Deny), Deny},
		{"versioned allow, ask rule on the skill", append(scoped(t, "user", versioned, Allow), scoped(t, "project", "Skill(docs:greet)", Ask)...), Ask},
		{"versioned allow, server ask rule", append(scoped(t, "user", versioned, Allow), scoped(t, "project", "mcp__docs", Ask)...), Ask},
	}
	for _, c := range cases {
		rs := RuleSet{Default: Ask, Settings: c.rules}
		if v := Evaluate(skillQuery(ModeDefault), rs); v.Effect != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, v.Effect, v.Reason, c.want)
		}
	}
	// A session rule on this version allows (Claude Code's source
	// "session").
	sess := RuleSet{Default: Ask, Session: []PolicyRule{{ID: "g1", Source: SourceSession, ToolPattern: SkillTool, ResourcePattern: "docs:greet@" + testVersion, Effect: Allow}}}
	if v := Evaluate(skillQuery(ModeDefault), sess); v.Effect != Allow {
		t.Errorf("session rule: %+v", v)
	}
	// The server-wide rule needs a server that may have one.
	qq := skillQuery(ModeDefault)
	qq.MCPSkill.ServerRule = ""
	if v := Evaluate(qq, RuleSet{Default: Ask, Settings: scoped(t, "user", "Skill(mcp__docs__*)", Allow)}); v.Effect != Ask {
		t.Errorf("server-wide rule on a server without one: %+v", v)
	}
	// A skill that is not an MCP server's keeps the usual rules.
	plain := q(ModeDefault, SkillTool, []string{EffectClassRead}, "docs:greet")
	if v := Evaluate(plain, RuleSet{Default: Ask, Settings: scoped(t, "user", "Skill", Allow)}); v.Effect != Allow {
		t.Errorf("plain skill: %+v", v)
	}
}

// OWN-045: plan mode always asks (bypass-started plan mode allows),
// bypassPermissions allows, dontAsk refuses, auto mode has the
// classifier answer.
func TestMCPSkillModes(t *testing.T) {
	allow := RuleSet{Default: Ask, Settings: scoped(t, "user", "Skill(docs:greet@"+testVersion+")", Allow)}
	if v := Evaluate(skillQuery(ModePlan), allow); v.Effect != Ask || v.Reason != "Cannot call docs:greet while in plan mode." {
		t.Errorf("plan mode: %+v", v)
	}
	pb := skillQuery(ModePlan)
	pb.BypassStarted = true
	if v := Evaluate(pb, RuleSet{Default: Ask}); v.Effect != Allow {
		t.Errorf("bypass-started plan mode: %+v", v)
	}
	if v := Evaluate(skillQuery(ModeBypass), RuleSet{Default: Ask}); v.Effect != Allow {
		t.Errorf("bypass: %+v", v)
	}
	if v := Evaluate(skillQuery(ModeDontAsk), RuleSet{Default: Ask}); v.Effect != Deny {
		t.Errorf("dontAsk: %+v", v)
	}
	if v := Evaluate(skillQuery(ModeAuto), RuleSet{Default: Ask}); v.Effect != Ask || !v.Classify {
		t.Errorf("auto: %+v", v)
	}
	// An ask rule asks in bypassPermissions too.
	ask := RuleSet{Default: Ask, Settings: scoped(t, "project", "Skill", Ask)}
	if v := Evaluate(skillQuery(ModeBypass), ask); v.Effect != Ask {
		t.Errorf("bypass with an ask rule: %+v", v)
	}
}

// OWN-045: the prompt's texts, "Skill changed." when a saved rule names
// another version, and the answers.
func TestMCPSkillPromptTexts(t *testing.T) {
	v := Evaluate(skillQuery(ModeDefault), RuleSet{Default: Ask})
	want := `Load skill "docs:greet". It can direct sxh to run code. Its provider can change it at any time. Version sha256:01234567…, from the MCP server "docs".`
	if v.Reason != want {
		t.Errorf("reason = %q", v.Reason)
	}
	other := RuleSet{Default: Ask, Settings: scoped(t, "user", "Skill(docs:greet@sha256:"+strings.Repeat("f", 64)+")", Allow)}
	qq := skillQuery(ModeDefault)
	v = Evaluate(qq, other)
	if v.Reason != "Skill changed. "+want || !qq.MCPSkill.Changed {
		t.Errorf("changed: %q %v", v.Reason, qq.MCPSkill.Changed)
	}
	if got := askMessage(skillQuery(ModeDefault), v); got != want+" This skill needs approval before it loads. A person can approve it in an interactive sxh session, where the permission dialog names the skill and its MCP server. Do not try to approve it yourself." {
		t.Errorf("no-prompt message = %q", got)
	}
	opts := GrantOptionsWith(skillQuery(ModeDefault), RuleSet{Default: Ask})
	if len(opts) != 2 || opts[0].Label != "Allow once" || opts[1].Scope != ScopeUser ||
		opts[1].Label != "Allow this version of docs:greet (saved in your user settings)" ||
		len(opts[1].SettingsRules) != 1 || opts[1].SettingsRules[0] != "Skill(docs:greet@"+testVersion+")" {
		t.Errorf("options = %+v", opts)
	}
	// The saved rule parses and allows this version.
	if v := Evaluate(skillQuery(ModeDefault), RuleSet{Default: Ask, Settings: scoped(t, "user", opts[1].SettingsRules[0], Allow)}); v.Effect != Allow {
		t.Errorf("saved rule: %+v", v)
	}
	// An ask rule leaves the version answer out.
	if opts := GrantOptionsWith(skillQuery(ModeDefault), RuleSet{Default: Ask, Settings: scoped(t, "user", "Skill", Ask)}); len(opts) != 1 {
		t.Errorf("options with an ask rule = %+v", opts)
	}
	// A name the prompt cannot show.
	bad := skillQuery(ModeDefault)
	bad.MCPSkill.Server = "do‮cs"
	if got := MCPSkillNeedsApproval(bad.MCPSkill); !strings.Contains(got, "from an MCP server whose name cannot be shown.") || strings.Contains(got, "and its MCP server") {
		t.Errorf("unshown name: %q", got)
	}
}
