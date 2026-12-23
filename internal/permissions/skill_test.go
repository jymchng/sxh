package permissions

import (
	"strings"
	"testing"
)

// A Skill call on a skill with allowed-tools or hooks asks; a rule on the
// skill or the tool and bypassPermissions allow it, dontAsk refuses, auto
// mode has the classifier answer (Claude Code 2.1.354, live, zsk, zsku).
func TestSkillThatAsks(t *testing.T) {
	ask := func(mode Mode, rules ...PolicyRule) Verdict {
		qq := q(mode, SkillTool, []string{EffectClassRead}, "osk")
		qq.SkillAsks = "osk"
		return Evaluate(qq, RuleSet{Default: Ask, Settings: rules})
	}
	for _, c := range []struct {
		name  string
		mode  Mode
		rules []PolicyRule
		want  Effect
	}{
		{"default", ModeDefault, nil, Ask},
		{"acceptEdits", ModeAcceptEdits, nil, Ask},
		{"dontAsk", ModeDontAsk, nil, Deny},
		{"bypass", ModeBypass, nil, Allow},
		{"rule on the skill", ModeDefault, scoped(t, "local", "Skill(osk)", Allow), Allow},
		{"rule on the tool", ModeDontAsk, scoped(t, "user", "Skill", Allow), Allow},
		{"rule on another skill", ModeDefault, scoped(t, "local", "Skill(other)", Allow), Ask},
		{"deny rule", ModeBypass, scoped(t, "local", "Skill(osk)", Deny), Deny},
	} {
		if v := ask(c.mode, c.rules...); v.Effect != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, v.Effect, v.Reason, c.want)
		}
	}
	if v := ask(ModeAuto); !v.Classify {
		t.Errorf("auto mode does not classify: %+v", v)
	}
	qq := q(ModeDefault, SkillTool, []string{EffectClassRead}, "osk")
	qq.SkillAsks = "osk"
	if got := askMessage(qq, ask(ModeDefault)); got != "Execute skill: osk. The user can add the allow rule Skill(osk) to .sxh/settings.local.json to let it run without asking." {
		t.Errorf("nobody to ask: %q", got)
	}
	if v := ask(ModeDontAsk); v.Denial != DontAskDenied(SkillTool)+" Execute skill: osk. The user can add the allow rule Skill(osk) to .sxh/settings.local.json to let it run without asking." {
		t.Errorf("dontAsk mode's refusal: %q", v.Denial)
	}
	var local bool
	for _, o := range GrantOptionsWith(qq, RuleSet{Default: Ask}) {
		if o.Scope == ScopeLocal {
			local = strings.HasPrefix(o.Label, "Yes, and don't ask again for osk in ") && len(o.SettingsRules) == 1 && o.SettingsRules[0] == "Skill(osk)"
		}
	}
	if !local {
		t.Errorf("no option for the skill: %+v", GrantOptionsWith(qq, RuleSet{Default: Ask}))
	}
}
