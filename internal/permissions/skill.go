package permissions

import "regexp"

// A Skill call loads a skill without asking when the skill is only text:
// what it says about itself is its name, description, model, effort,
// where it runs (Claude Code's skillHasOnlySafeProperties, 2.1.337
// `Ozs`). A skill that brings more, allowed-tools, disallowed-tools or
// hooks, asks: `Use skill "<name>"?` (2.1.354, live, zsk). A rule
// Skill(<name>) or Skill allows it, bypassPermissions too, dontAsk
// refuses, auto mode has its classifier answer.

// skillReason is what is asked; the model is told it when nobody can be
// asked.
func skillReason(name string) string { return "Execute skill: " + name }

// skillRuleName is a name an allow rule can hold.
var skillRuleName = regexp.MustCompile(`^[\w.-]+(?::[\w.-]+)*$`)

// skillNoPrompt is the refusal of a skill that asks when nobody can be
// asked.
func skillNoPrompt(q Query) string {
	msg := skillReason(q.SkillAsks)
	if skillRuleName.MatchString(q.SkillAsks) && !q.NoLocalRules && !q.ManagedRulesOnly {
		msg += ". The user can add the allow rule " + SkillTool + "(" + q.SkillAsks + ") to .sxh/settings.local.json to let it run without asking."
	}
	return msg
}

// evaluateSkill decides a Skill call that asks, once the deny and ask
// rules, bypassPermissions and the plan mode started from it have not.
func evaluateSkill(q Query, rs RuleSet, finish func(Effect, Source, string, string) Verdict) Verdict {
	allow := func(r PolicyRule) bool { return r.Effect == Allow && !r.NotInEffect && r.ToolPattern == SkillTool }
	if r := bestMatch(rs.All(), q, allow); r != nil {
		return finish(Allow, r.Source, r.ID, "allowed by "+ruleLabel(r))
	}
	v := finish(Ask, SourceDefault, "", skillReason(q.SkillAsks))
	if v.Effect == Ask && (q.Mode == ModeAuto || (q.Mode == ModePlan && q.PlanAuto)) {
		v.Classify = true
	}
	if v.Effect == Deny && v.Reason == dontAskReason {
		v.Denial = DontAskDenied(SkillTool) + " " + skillNoPrompt(q) // 2.1.354, live, zskd
	}
	return v
}
