package permissions

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// A skill's two names (its folder's and its frontmatter's) and the
// rules: a deny or ask rule on either covers a call by either, in every
// form of the rule; an allow rule counts on the folder's name or the
// name the call gave, never on a frontmatter name the call did not
// give. Claude Code 2.1.358 does the same for deny and allow (live,
// capture cc-2.1.358/extensions-runtime, case sk4).
func TestSkillRulesAndTheTwoNames(t *testing.T) {
	// dp is the folder, deploy-prod the frontmatter name.
	call := func(typed string, asks bool, rules ...PolicyRule) Verdict {
		qq := q(ModeDefault, SkillTool, []string{EffectClassRead}, typed)
		qq.SkillNames, qq.SkillCanonical = []string{"dp", "deploy-prod"}, "dp"
		if asks {
			qq.SkillAsks = "dp"
		}
		return Evaluate(qq, RuleSet{Default: Ask, Settings: rules})
	}
	for _, effect := range []Effect{Deny, Ask} {
		for _, rule := range []string{
			"Skill(deploy-prod)", "Skill(dp)", "Skill(deploy-prod *)", "Skill(dp *)", "Skill(deploy-prod:*)", "Skill(dp:*)",
			"Skill(skill:deploy-prod)", "Skill(skill:dp)", "Skill(/deploy-prod)", "Skill(/dp)",
		} {
			for _, typed := range []string{"dp", "deploy-prod", "/dp", " /deploy-prod "} {
				// Under an allow rule on the whole tool, so that only the
				// rule under test can stop the call.
				rules := append(scoped(t, "user", "Skill", Allow), scoped(t, "local", rule, effect)...)
				v := call(typed, false, rules...)
				if v.Effect != effect {
					t.Errorf("%s %s, called as %q: %s (%s)", effect, rule, typed, v.Effect, v.Reason)
				}
				if effect != Deny {
					continue
				}
				// What the model is told (Claude Code 2.1.358, live,
				// case sk4): one text, but for the rule
				// `Skill(skill:<name>)` and a call by that very name.
				want := tools.Bare(SkillDeniedByRule)
				if name := strings.TrimPrefix(strings.TrimSpace(typed), "/"); rule == "Skill(skill:"+name+")" {
					want = "Permission to use Skill with skill:" + name + " has been denied."
				}
				if got := (&Service{}).modelDenial(context.Background(), tools.CheckRequest{Tool: "Skill", Resource: typed}, v.Reason); got != want {
					t.Errorf("deny %s, called as %q: the model is told %q, want %q", rule, typed, got, want)
				}
			}
		}
	}
	// Allow rules, on a skill that asks.
	for _, c := range []struct {
		rule, typed string
		want        Effect
	}{
		{"Skill(dp)", "dp", Allow},
		{"Skill(dp)", "deploy-prod", Allow}, // the folder's name covers both
		{"Skill(deploy-prod)", "deploy-prod", Allow},
		{"Skill(deploy-prod)", "dp", Ask}, // the frontmatter name lends nothing
		{"Skill(other)", "dp", Ask},
	} {
		if v := call(c.typed, true, scoped(t, "local", c.rule, Allow)...); v.Effect != c.want {
			t.Errorf("allow %s, called as %q: %s (%s), want %s", c.rule, c.typed, v.Effect, v.Reason, c.want)
		}
	}

	// Two skills: folder a with the frontmatter name b, and folder b.
	a := func(rules ...PolicyRule) Verdict {
		qq := q(ModeDefault, SkillTool, []string{EffectClassRead}, "a")
		qq.SkillNames, qq.SkillCanonical, qq.SkillAsks = []string{"a", "b"}, "a", "a"
		return Evaluate(qq, RuleSet{Default: Ask, Settings: rules})
	}
	b := func(rules ...PolicyRule) Verdict {
		qq := q(ModeDefault, SkillTool, []string{EffectClassRead}, "b")
		qq.SkillNames, qq.SkillCanonical, qq.SkillAsks = []string{"b"}, "b", "b"
		return Evaluate(qq, RuleSet{Default: Ask, Settings: rules})
	}
	if v := a(scoped(t, "local", "Skill(b)", Allow)...); v.Effect != Ask {
		t.Errorf("skill a ran on skill b's allow rule: %s (%s)", v.Effect, v.Reason)
	}
	if v := b(scoped(t, "local", "Skill(b)", Allow)...); v.Effect != Allow {
		t.Errorf("allow Skill(b), skill b: %s", v.Effect)
	}
	if v := b(scoped(t, "local", "Skill(a)", Allow)...); v.Effect != Ask {
		t.Errorf("allow Skill(a), skill b: %s", v.Effect)
	}
	if v := a(scoped(t, "local", "Skill(b)", Deny)...); v.Effect != Deny {
		t.Errorf("deny Skill(b), skill a (named b): %s", v.Effect)
	}
	if v := b(scoped(t, "local", "Skill(a)", Deny)...); v.Effect != Ask {
		t.Errorf("deny Skill(a), skill b: %s", v.Effect)
	}

	// What is asked names the skill as called; the rule offered names
	// the folder.
	qq := q(ModeDefault, SkillTool, []string{EffectClassRead}, "deploy-prod")
	qq.SkillNames, qq.SkillCanonical, qq.SkillAsks = []string{"dp", "deploy-prod"}, "dp", "dp"
	v := Evaluate(qq, RuleSet{Default: Ask})
	if got := askMessage(qq, v); got != "Execute skill: deploy-prod. The user can add the allow rule Skill(dp) to .sxh/settings.local.json to let it run without asking." {
		t.Errorf("nobody to ask: %q", got)
	}
}
