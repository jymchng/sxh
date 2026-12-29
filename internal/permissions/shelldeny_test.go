package permissions

import (
	"strings"
	"testing"
)

// A Read deny rule refuses the shell commands that name the file, in
// every mode and whatever the allow rules (capture cc-2.1.354/paths).
func TestReadDenyBindsShell(t *testing.T) {
	w, out := linkTree(t)
	rs := linkRules(t, w, Deny, "Read(secret/**)")
	rs.Settings = append(rs.Settings, linkRules(t, w, Allow, "Bash").Settings...)
	denied := []string{
		"cat secret/s", "head -1 secret/s", "tail secret/s", "grep x secret/s", "sed -n 1p secret/s", "sort -k 1 secret/s", "wc -l secret/s",
		"awk '{print}' secret/s", "jq . secret/s", "base64 secret/s", "diff in.txt secret/s", "ls secret", "find secret", "stat secret/s",
		"cp secret/s x", "mv secret/s x", "sed -i s/a/b/ secret/s", "head < secret/s", "tr a b < secret/s", "wc --files0-from=secret/s", "grep -f secret/s in.txt", "grep -fsecret/s in.txt", "awk -f secret/s in.txt", "grep --exclude-from=secret/s x in.txt",
		"cat ./secret/s", "cat sub/../secret/s", "cat " + w + "/secret/s", "cat 'secret/s'", "cat secret/*", "cat {in.txt,secret/s}", "cat secret/{x,s}", "cat Secret/s", "cat sl", "cat sdl/s", "cat " + out + "/back/secret/s",
		"cat $PWD/secret/s", "F=secret/s; cat $F", "cd secret && cat s", "(cat secret/s)", "timeout 5 cat secret/s", "nohup cat secret/s", "A=1 cat secret/s", "env A=1 cat secret/s", "! cat secret/s",
		"cat in.txt; cat secret/s", "ls && cat secret/s", "cat secret/s | grep x", "if true; then cat secret/s; fi", "echo a\ncat secret/s",
		"git diff --no-index /dev/null secret/s", "git diff secret/s", "git -C secret diff --no-index in.txt s", "git grep x secret/s",
	}
	for _, cmd := range denied {
		for _, mode := range Modes() {
			v := Evaluate(linkQuery(w, cmd, mode), rs)
			if v.Effect != Deny || v.RuleID != "Read(secret/**)" || v.Denial == "" {
				t.Errorf("%s %q: %+v", mode, cmd, v)
			}
		}
	}
	for _, cmd := range []string{
		"cat in.txt", "grep secret/s in.txt", "grep -e secret/s in.txt", "sed -e secret/s in.txt", "grep --include=secret/s -r x sub", "touch secret/n", "echo x > secret/n", "rm secret/s", "mkdir secret/d", "cp in.txt secret/n",
		"find . -name secret", "git grep secret/s", "git status", "echo secret/s", "python3 secret/s", "ls",
	} {
		if v := Evaluate(linkQuery(w, cmd, ModeDefault), rs); v.Effect != Allow {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
}

func TestEditDenyBindsShell(t *testing.T) {
	w, _ := linkTree(t)
	rs := linkRules(t, w, Deny, "Edit(secret/**)")
	rs.Settings = append(rs.Settings, linkRules(t, w, Allow, "Bash").Settings...)
	for _, cmd := range []string{
		"touch secret/n", "cp in.txt secret/n", "mv secret/s x", "mv in.txt secret/n", "rm secret/s", "rm -r secret", "rmdir secret/deep", "mkdir secret/d",
		"echo x > secret/s", "echo x >> secret/s", "tee secret/s", "sed -i s/a/b/ secret/s", "touch sl", "rm sl", "touch sdl/n", "cd secret && touch n", "timeout 5 rm secret/s",
	} {
		if v := Evaluate(linkQuery(w, cmd, ModeBypass), rs); v.Effect != Deny || v.RuleID != "Edit(secret/**)" {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
	for _, cmd := range []string{"cat secret/s", "cp secret/s x", "touch in.txt", "ls secret"} {
		if v := Evaluate(linkQuery(w, cmd, ModeBypass), rs); v.Effect != Allow {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
}

// Rules that do not bind the shell: an ask rule, one without a path,
// one on Write.
func TestFileRulesThatLeaveShellAlone(t *testing.T) {
	w, _ := linkTree(t)
	for _, c := range []struct {
		effect Effect
		rule   string
	}{{Ask, "Read(secret/**)"}, {Deny, "Read"}, {Deny, "Read(*)"}, {Deny, "Edit"}, {Deny, "Write(secret/**)"}} {
		rs := linkRules(t, w, c.effect, c.rule)
		rs.Settings = append(rs.Settings, linkRules(t, w, Allow, "Bash").Settings...)
		for _, cmd := range []string{"cat secret/s", "touch secret/n"} {
			if v := Evaluate(linkQuery(w, cmd, ModeDefault), rs); v.Effect != Allow {
				t.Errorf("%s %s, %q: %+v", c.effect, c.rule, cmd, v)
			}
		}
	}
}

func TestDenyTexts(t *testing.T) {
	w, out := linkTree(t)
	rs := linkRules(t, w, Deny, "Read(secret/**)")
	for i := range rs.Settings {
		rs.Settings[i].Scope = "flag"
	}
	for cmd, want := range map[string]string{
		"cat secret/s":                   "Permission to use Bash with command cat secret/s has been denied.",
		"cat in.txt; cat secret/s | tac": "Permission to use Bash with command cat in.txt; cat secret/s has been denied.",
		"cd secret && cat s":             "cat from '" + w + "/secret/s' was blocked by a deny rule.",
		"cat $PWD/secret/s": "Permission to use Bash with command cat $PWD/secret/s has been denied. A Read deny rule from the options given to this session " +
			"matches this command once the working directory is written out as a full path.",
	} {
		if v := Evaluate(linkQuery(w, cmd, ModeDefault), rs); v.Denial != want {
			t.Errorf("%q: %q", cmd, v.Denial)
		}
	}
	for _, c := range []struct{ tool, path, want string }{
		{"Read", "/secret/s", "<tool_use_error>File is in a directory that is denied by your permission settings.</tool_use_error>"},
		{"Read", "/sl", "Permission to read " + w + "/sl has been denied."},
		{"Edit", "/secret/s", "<tool_use_error>File is covered by a Read deny rule in your permission settings and cannot be edited.</tool_use_error>"},
		{"Write", "/sdl/n", "<tool_use_error>File is covered by a Read deny rule in your permission settings and cannot be written.</tool_use_error>"},
	} {
		if v := Evaluate(linkFileQuery(w, out, c.tool, w+c.path, ModeBypass), rs); v.Effect != Deny || v.Denial != c.want {
			t.Errorf("%s %s: %+v", c.tool, c.path, v)
		}
	}
	if v := Evaluate(linkFileQuery(w, out, "Write", w+"/in.txt", ModeAcceptEdits), rs); v.Effect != Allow {
		t.Errorf("other file: %+v", v)
	}
}

// OWN-122: a deny rule on Read as a whole covers a Write and an Edit of
// any file, in Claude Code 2.1.358's words (live, parity run
// oddsettings/deny-read).
func TestBareReadDenyCoversEdits(t *testing.T) {
	w, out := linkTree(t)
	rs := linkRules(t, w, Deny, "Read")
	for _, c := range []struct{ tool, want string }{
		{"Edit", "<tool_use_error>File is covered by a Read deny rule in your permission settings and cannot be edited.</tool_use_error>"},
		{"Write", "<tool_use_error>File is covered by a Read deny rule in your permission settings and cannot be written.</tool_use_error>"},
	} {
		for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeBypass} {
			if v := Evaluate(linkFileQuery(w, out, c.tool, w+"/in.txt", mode), rs); v.Effect != Deny || v.Denial != c.want {
				t.Errorf("%s in %s: %+v", c.tool, mode, v)
			}
		}
	}
	// Without the rule the edit is the mode's to decide.
	if v := Evaluate(linkFileQuery(w, out, "Write", w+"/in.txt", ModeAcceptEdits), linkRules(t, w, Deny, "Read(secret/**)")); v.Effect != Allow {
		t.Errorf("no bare rule: %+v", v)
	}
}

// Every command the shell checks knows binds a deny rule: a new verb in
// the lists is covered without a change here.
func TestDenyCoversEveryKnownVerb(t *testing.T) {
	w, _ := linkTree(t)
	rs := linkRules(t, w, Deny, "Read(secret/**)", "Edit(secret/**)")
	for verb := range shellReadVerbs {
		cmd := verb + " secret/s"
		if patternFirst[verb] {
			cmd = verb + " x secret/s"
		}
		if v := Evaluate(linkQuery(w, cmd, ModeBypass), rs); v.Effect != Deny && verb != "tr" {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
	if v := Evaluate(linkQuery(w, strings.Repeat("ls; ", 30)+"cat secret/s", ModeBypass), rs); v.Effect != Deny {
		t.Errorf("long list: %+v", v)
	}
}
