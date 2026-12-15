package permissions

import (
	"testing"
)

// Claude Code offers, for an edit in the project's .claude folder or in
// ~/.claude, "Yes, and allow Claude to edit files in this project's
// .claude folder for this session" (a session rule Edit(/.claude/**)).
// sxh's folders are .sxh and ~/.sxh.
func TestSettingsFolderSessionAnswer(t *testing.T) {
	const root, home = "/w/proj", "/home/u"
	edit := func(tool, path string) Query {
		return Query{Tool: tool, Resource: path, Effects: []string{EffectClassWrite}, Mode: ModeAcceptEdits, WorkspaceRoot: root, Home: home}
	}
	labelOf := func(q Query) (string, *RuleSpec) {
		for _, o := range GrantOptions(q) {
			if o.Scope == ScopeSession {
				return o.Label, o.Rule
			}
		}
		return "", nil
	}

	q := edit("Edit", root+"/.sxh/skills/x/SKILL.md")
	if v := Evaluate(q, RuleSet{}); v.Effect != Ask || v.Floor == "" {
		t.Fatalf("an edit in .sxh must ask in acceptEdits: %+v", v)
	}
	label, rule := labelOf(q)
	if label != "Yes, and allow sxh to edit files in this project's .sxh folder for this session" || rule == nil {
		t.Fatalf("project answer = %q %+v", label, rule)
	}
	if label, _ := labelOf(edit("Write", home+"/.sxh/agents/a.md")); label != "Yes, and allow sxh to edit files in its ~/.sxh folder for this session" {
		t.Fatalf("home answer = %q", label)
	}
	// Other protected paths keep Yes and No only.
	for _, p := range []string{root + "/.git/config", root + "/.bashrc", root + "/sub/.sxh/x"} {
		if label, _ := labelOf(edit("Edit", p)); label != "" {
			t.Errorf("%s: unexpected session answer %q", p, label)
		}
	}

	rs := RuleSet{Session: []PolicyRule{{ID: "g1", Source: SourceSession, Effect: Allow, ToolPattern: rule.ToolPattern, ResourcePattern: rule.ResourcePattern}}}
	for _, tc := range []struct {
		q    Query
		want Effect
	}{
		{q, Allow},
		{edit("Write", root+"/.sxh/settings.json"), Allow}, // every edit tool
		{edit("Edit", ".sxh/commands/c.md"), Allow},        // a relative spelling
		{edit("Edit", root+"/.git/config"), Ask},
		{edit("Edit", home+"/.sxh/settings.json"), Ask}, // the other folder
		{edit("Edit", root+"/.sxh/../.git/config"), Ask},
	} {
		if v := Evaluate(tc.q, rs); v.Effect != tc.want {
			t.Errorf("%s %s: %s (%s), want %s", tc.q.Tool, tc.q.Resource, v.Effect, v.Reason, tc.want)
		}
	}
	// Plan mode asks (Claude Code 2.1.346: the session's edit rules do
	// not apply in plan mode, and its safety check asks before the
	// plan-mode refusal); an ask rule still asks.
	plan := q
	plan.Mode = ModePlan
	if v := Evaluate(plan, rs); v.Effect != Ask || v.Source != SourceProtected {
		t.Errorf("plan mode: %+v", v)
	}
	ask := rs
	ask.Settings = []PolicyRule{{Source: SourceSettings, Effect: Ask, ToolPattern: "Edit"}}
	if v := Evaluate(q, ask); v.Effect != Ask {
		t.Errorf("ask rule: %+v", v)
	}
}
