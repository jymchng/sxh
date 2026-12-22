package permissions

import (
	"strings"
	"testing"
)

// The notes, word for word (Claude Code 2.1.354, live: captures
// cc-2.1.354/rule-notes).
func TestRuleNote(t *testing.T) {
	early := " has a wildcard before the rest of the command, so it also matches any options inserted at that position and approves them without a prompt. "
	exact := "Replace that * with the exact value you mean, or only use * after the subcommand."
	git := "For git, options such as -c and --exec-path can run arbitrary commands. Replace that * with the exact value you mean, or only use * after the subcommand (for example Bash(git status *))."
	mixed := " mixes * with the trailing :* prefix syntax, so it is matched as a literal prefix (the * is not expanded) and "
	edit := func(r, spec string) string {
		return r + " is not matched by file permission checks \u2014 only Edit(path) rules are. Use Edit(" + spec + ") instead (Edit rules cover all file-editing tools)."
	}
	drive := func(r, c string) string {
		return r + " reads " + c + " as a parameter name, not a drive. For a Windows path, put the parameter name first, as in (path:C:...). If " + c + " is the parameter, add a space after the colon to clear this warning."
	}
	for _, c := range []struct {
		effect     Effect
		rule, want string
	}{
		{Allow, "Write(src/**)", edit("Write(src/**)", "src/**")},
		{Deny, "Write(src/**)", edit("Write(src/**)", "src/**")},
		{Ask, "NotebookEdit(src/**)", edit("NotebookEdit(src/**)", "src/**")},
		{Allow, "MultiEdit(a)", edit("MultiEdit(a)", "a")},
		{Deny, "Write(C:/x)", edit("Write(C:/x)", "C:/x")},
		{Allow, "Glob(b)", "Glob(b) is not matched by file permission checks \u2014 only Read(path) rules are. Use Read(b) instead (Read rules cover all file-reading tools)."},
		{Deny, "mcp__fs__read(C:/Users/x)", drive("mcp__fs__read(C:/Users/x)", "C")},
		{Ask, "mcp__fs__read(d:/x)", drive("mcp__fs__read(d:/x)", "d")},
		{Allow, "Bash(git * push)", "Bash(git * push)" + early + git},
		{Allow, "Bash(git -C * status)", "Bash(git -C * status)" + early + git},
		{Allow, "Bash(git a* push)", "Bash(git a* push)" + early + git},
		{Allow, "Bash(git * * x)", "Bash(git * * x)" + early + git},
		{Allow, "Bash(git * -x y)", "Bash(git * -x y)" + early + git},
		{Allow, "Bash(git -c a*b * x)", "Bash(git -c a*b * x)" + early + git},
		{Allow, "Bash(npm run* x)", "Bash(npm run* x)" + early + exact},
		{Allow, "Bash(npm * run)", "Bash(npm * run)" + early + exact},
		{Allow, "Bash(/usr/bin/git * push)", "Bash(/usr/bin/git * push)" + early + exact},
		{Allow, "Bash(git * push:*)", "Bash(git * push:*)" + mixed + "will likely never match. Replace that * with the exact value you mean."},
		{Allow, "Bash(ls *:*)", "Bash(ls *:*)" + mixed + "matches only commands containing a literal * at that position. Replace that * with the exact value you mean."},
		{Deny, "Bash(git * push:*)", "Bash(git * push:*)" + mixed + "will likely never match. Use Bash(git * push*) for wildcard matching."},
		{Deny, "Bash(ls *:*)", "Bash(ls *:*)" + mixed + "matches only commands containing a literal * at that position. Use Bash(ls *) for wildcard matching."},
	} {
		if got := RuleNote(c.rule, c.effect); got != c.want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.effect, c.rule, got, c.want)
		}
	}
	for _, r := range []string{"Write", "Write(*)", "Write(a:b)", "Write(file_path:x)", "Write(src/:*)", "Edit(src/**)", "Edit(C:/x)", "Grep(b)", "Glob(a:b)",
		"mcp__fs__read(C:/x)", "Bash", "Bash(*)", "Bash(ls:*)", "Bash(git *)", "Bash(git push * main)", "Bash(* --version)", "Bash(git* push)", "Bash(git *push)",
		"Bash(FOO=1 git * push)", "Bash(git -C /x * push)", "Bash(git * *)", "Bash(git -c * *)", "Bash(git* * x)", "Bash(*/git * x)", "Bash(git push a* x)", "Bash(git -C x a* y)", "Bash(git * -x)", `Bash(git \* push)`, `Bash(ls \*:*)`, "PowerShell(git * push)", "Bash(ls", ""} {
		if got := RuleNote(r, Allow); got != "" {
			t.Errorf("allow %s: %s", r, got)
		}
	}
	for _, r := range []string{"mcp__fs__read(C: /x)", "mcp__fs__read(path:C:/x)", "mcp__fs__read(CC:/x)", "mcp__fs__read(1:/x)", "mcp__fs__read(C:x)", "mcp__fs__*(C:/x)", "mcp__fs(C:/x)", "Agent(C:/x)", "Bash(git * push)"} {
		if got := RuleNote(r, Deny); got != "" {
			t.Errorf("deny %s: %s", r, got)
		}
	}
}

func TestRuleNotesOfAChange(t *testing.T) {
	const p = "/w/.sxh/settings.json"
	text := `{"permissions":{"allow":["Write(a)","Write(a)","Glob(b)"],"ask":["Write(a)"],"deny":["Write(c)"]}}`
	got := RuleNotes(p, nil, []byte(text))
	if !strings.HasPrefix(got, "\n\nNotes on permission rules in this file:\n- Write(c) is") || strings.Count(got, "\n- ") != 3 || strings.Index(got, "Write(a)") > strings.Index(got, "Glob(b)") {
		t.Errorf("a new file: %s", got)
	}
	if got := RuleNotes(p, []byte(text), []byte(text)); got != "" {
		t.Errorf("nothing new: %s", got)
	}
	if got := RuleNotes(p, []byte(`{"permissions":{"allow":["Write(a)"]}}`), []byte(text)); strings.Count(got, "\n- ") != 3 {
		t.Errorf("a new ask rule of the same text: %s", got)
	}
	if got := RuleNotes("/w/sub/.sxh/settings.local.json", []byte("{"), []byte(text)); got == "" {
		t.Error("the local file: no notes")
	}
	for _, c := range [][2]string{{"/w/settings.json", text}, {"/w/.sxh/x.json", text}, {p, "{"}, {p, `{"permissions":{"allow":["Write(z)",5]}}`}, {p, `{"model":"x"}`}} {
		if got := RuleNotes(c[0], nil, []byte(c[1])); got != "" {
			t.Errorf("%s: %s", c[0], got)
		}
	}
}

// "*" in an allow rule's ":*" prefix is no wildcard; deny and ask rules
// keep the wider reading.
func TestPrefixRuleWithStar(t *testing.T) {
	q := func(cmd string) Query {
		return Query{Tool: "Bash", Resource: cmd, Effects: []string{EffectClassShell}, WorkspaceRoot: "/work/proj"}
	}
	allow := mustParse(t, "Bash(git * status:*)", Allow)
	for cmd, want := range map[string]bool{"git -c core.pager=x status": false, "git -C . status -s": false, "git * status": true, "git * status -s": true} {
		if got := anyMatch(allow, q(cmd)); got != want {
			t.Errorf("allow, %s: %v", cmd, got)
		}
	}
	if !anyMatch(mustParse(t, "Bash(git * status:*)", Deny), q("git -C . status -s")) {
		t.Error("the deny rule became narrower")
	}
	if !anyMatch(mustParse(t, "Bash(npm run:*)", Allow), q("npm run test")) {
		t.Error("a plain prefix")
	}
}
