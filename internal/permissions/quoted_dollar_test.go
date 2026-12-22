package permissions

import "testing"

// Quoted "$" and backquotes (Claude Code 2.1.354, D354-78, live: captures
// cc-2.1.354/quoted-dollar): text for echo, a question for other commands.
func TestQuotedDollar(t *testing.T) {
	w, _ := linkTree(t)
	for cmd, want := range map[string]Effect{
		"echo 'a$$(b'": Allow, "echo '$(ls)'": Allow, "echo '`ls`'": Allow, `echo \$\$\(`: Allow, `echo "\$x"`: Allow,
		"echo 'a|b;c&d <e> {f}'": Allow, "echo 'a$$(b' | cat": Allow, "grep '(a|b)' in.txt": Allow, "grep 'a;b' in.txt": Allow,
		`echo "$$("`: Ask, `echo "$$(ls)"`: Ask, "echo $$": Ask, `echo "a$$(b)c"`: Ask, "echo $$(ls)": Ask,
		`echo "$$(touch x)"`: Ask, `echo '$(' "$(ls)"`: Ask, "echo `ls`": Ask,
		"grep '$$(' in.txt": Ask, "grep 'a$' in.txt": Ask, "cat 'a$$(b'": Ask, "git log --grep '$$('": Ask,
		"find . -name '$x'": Ask, "echo 'a$$(b' > g": Ask,
	} {
		if v := Evaluate(linkQuery(w, cmd, ModeDefault), defaultRules()); v.Effect != want {
			t.Errorf("%s: %+v", cmd, v)
		}
	}
	if v := Evaluate(linkQuery(w, "grep 'a$' in.txt", ModeDefault), linkRules(t, w, Allow, "Bash(grep *)")); v.Effect != Allow {
		t.Errorf("with a rule: %+v", v)
	}
	if v := Evaluate(linkQuery(w, "grep 'a$' in.txt", ModePlan), defaultRules()); v.Effect == Deny {
		t.Errorf("plan mode refuses a search: %+v", v)
	}
}
