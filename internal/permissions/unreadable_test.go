package permissions

import (
	"strings"
	"testing"
)

// The commands Claude Code 2.1.358 lets run under an allow rule for
// Bash (live, 2026-12-29, one command a step): none of them is a
// removal that cannot be checked, and none is unreadable.
var runsInClaudeCode = []string{
	"rm -rf build", `rm "$f"`, "rm $f", `rm "$(echo x)"`, "rm -rf ${X}", "rm *.nosuch", "rm -rf nosuchdir/*",
	"find . -name '*.nosuch' -delete", "find . -name '*.nosuch' | xargs rm", `find . -name '*.nosuch' -exec rm {} \;`,
	`f=x.nosuch; rm "$f"`, `for f in *.nosuch; do rm "$f"; done`, "rmdir $(echo x)", `rm -- "$(echo x)"`,
	"echo $(echo x)", "rm x.nosuch $(echo y)", "unlink $(echo x)", "mv $(echo x) y", `rm -rf "sub2/$(echo x)"`,
	"rm -rf $((1+1))", "xargs rm < list.txt", `rm -rf "$(pwd)/nosuchdir"`, "rm -rf $PWD/nosuchdir", "rm -rf sub2/$X",
	"ls $(echo sub)", "rm -f a.tmp", "rm -f $(echo x)", "rm $(echo x)", "rm -rf $(echo x)/sub", "rm -rf sub2/$(echo x)",
	"rm -rf x$(echo y)", "rm -d $(echo x)", "echo y | xargs rm -rf", "rm --force $(echo x)", "rm -i $(echo x)",
	"rm -rf nosuchdir/$X", `rm -rf "nosuchdir/$X"`, "rmdir -p $(echo x)", "X=$(echo x); rm -rf nosuchdir/$X",
	"echo $(date)", "echo ${X}", "ls sub", `echo hi \\`,
}

// Commands that are whole, however odd they look: the reader must not
// take them for unreadable.
var wholeCommands = []string{
	"echo it\\'s", `echo "a 'b" 'c "d'`, "echo $'it\\'s'", "echo a # don't", "echo $# ${#x} a#b",
	"cat <<'EOF'\nit's \"open $(\nEOF", "cat <<-EOF\n\tit's\n\tEOF\necho done", "cat <<EOF | wc -l\n${X\nEOF",
	"git commit -m \"$(cat <<'EOF'\nIt's done (really).\n\nCo-Authored-By: x\nEOF\n)\"",
	`echo "${x:-it's}"`, `echo ${x%\}} ${y//\'/}`, "echo $((1 + (2 * 3)))", "echo `echo \\`date\\``",
	"case $x in a) echo 1;; *) echo 2;; esac", `x=$(case $y in a) echo "q";; esac)`,
	"[[ $x =~ ^(a|b)$ ]] && echo y", "diff <(ls a) <(ls b)", "echo a >&2; echo b &>/dev/null; echo c 2>&1 | cat",
	"echo hi \\\necho there", "f() { echo fn; }; f", "echo \"a\\\"b\" 'c' \"$(echo \"d\")\"", "awk '{print $1}' f | sort -u",
	`sed -e 's/"/\\"/g' f`, "echo \"$(echo ')')\"", "cat <<< 'here string'", "echo {1..3} ~ *.txt",
}

func TestCommandsThatAreWhole(t *testing.T) {
	for _, list := range [][]string{runsInClaudeCode, wholeCommands} {
		for _, c := range list {
			if f := shellFault(c); f != faultNone {
				t.Errorf("%q: fault %d, want none", c, f)
			}
			if arg, kind := uncheckedRemoval(c); kind != "" {
				t.Errorf("%q: unchecked removal %q (%q)", c, kind, arg)
			}
		}
	}
}

// Claude Code 2.1.358, live (one command a step, -p with
// --allowedTools Bash): what it does not run, with its text.
func TestUncheckedRemovals(t *testing.T) {
	for cmd, want := range map[string]string{
		"rm -rf sub2 $(echo x)":              removalSubst,
		"rm -rf `echo x`":                    removalSubst,
		"rm -f x.nosuch && rm -rf $(echo x)": removalSubst,
		"sudo rm -rf $(echo x)":              removalSubst,
		"rm -r $(echo x)":                    removalSubst,
		`rm -rf "$(echo x)"`:                 removalSubst,
		"rm -R $(echo x)":                    removalSubst,
		"rm --recursive $(echo x)":           removalSubst,
		"rm -fr `echo x`":                    removalSubst,
		"rm -rf -- $(echo x)":                removalSubst,
		"rm -rf $(echo x) y":                 removalSubst,
		"rm -rf \"`echo x`\"":                removalSubst,
		"env rm -rf $(echo x)":               removalSubst,
		"command rm -rf $(echo x)":           removalSubst,
		`\rm -rf $(echo x)`:                  removalSubst,
		"/bin/rm -rf $(echo x)":              removalSubst,
		"(rm -rf $(echo x))":                 removalSubst,
		"bash -c 'rm -rf $(echo x)'":         removalSubst,
		"rm -rf $(echo x) 2>/dev/null":       removalSubst,
		"cd sub && rm -rf $(echo x)":         removalSubst,
		"rm -rf ${X:-$(echo x)}":             removalSubst,
		"rm -v -r $(echo x)":                 removalSubst,
		"rm -rv $(echo x)":                   removalSubst,
		"rm -rf $(echo x) || true":           removalSubst,
		"if true; then rm -rf $(echo x); fi": removalSubst,
		"echo $(date":                        removalUnread,
		"ls $(date +%Y":                      removalUnread,
		"echo ${X":                           removalUnread,
		"echo $((1+":                         removalUnread,
		"rm -rf sub $(date":                  removalUnreadRm,
		"rm -rf sub ${X":                     removalUnreadRm,
		`echo ok; rm -rf sub "$(date`:        removalUnreadRm,
	} {
		if _, kind := uncheckedRemoval(cmd); kind != want {
			t.Errorf("%q: %q, want %q", cmd, kind, want)
		}
		query := q(ModeDefault, "Bash", shellFx, cmd)
		if got := criticalFloor(query); got != (removal{kind: want}).text() || got == "" {
			t.Errorf("%q: floor %q", cmd, got)
		}
	}
	for kind, start := range map[string]string{
		removalSubst:    "Dangerous rm operation detected: the target is the output of a command substitution (`$(...)` or backticks) and cannot be checked before the command runs. This requires explicit approval and cannot be auto-allowed by permission rules.\n\nRun the substitution on its own first,",
		removalUnread:   "sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. This requires explicit approval. A command that deletes nothing can be sent again",
		removalUnreadRm: "This command could not be checked for dangerous rm operations: the shell may read it differently than it was parsed. This requires explicit approval.",
	} {
		if !strings.HasPrefix((removal{kind: kind}).text(), start) {
			t.Errorf("%s: text %q", kind, (removal{kind: kind}).text())
		}
	}
	// The prompt's warning line (the decision_reason of can_use_tool).
	for cmd, want := range map[string]string{
		"rm -rf $(echo x)":  "Dangerous rm operation on statically-unresolvable target: command substitution output",
		"echo $(date":       "sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. Read the command, and don't go ahead if you can't tell what it does.",
		"rm -rf sub $(date": "Dangerous rm operation not ruled out — the shell may read this command differently than it was parsed",
	} {
		if got := RemovalWarning(cmd, "/work/proj", "", "/home/u"); got != want {
			t.Errorf("%q: warning %q", cmd, got)
		}
	}
}

func TestShellFaults(t *testing.T) {
	for cmd, want := range map[string]int{
		`echo "unterminated`: faultParse,
		`echo "a" "b`:        faultParse,
		`echo "it's`:         faultParse,
		"echo `date":         faultParse,
		`echo hi \`:          faultParse,
		`cat notes.txt \`:    faultParse,
		`echo "$(date)`:      faultParse,
		"echo 'x":            faultSingle,
		"echo 'unterminated": faultSingle,
		"echo $(echo 'x":     faultSubst,
		`echo "${X`:          faultSubst,
		`echo hi \\`:         faultNone,
		"echo hi":            faultNone,
	} {
		if got := shellFault(cmd); got != want {
			t.Errorf("%q: fault %d, want %d", cmd, got, want)
		}
	}
}

func unreadableRuleSets(t *testing.T, cmd string) map[string]RuleSet {
	t.Helper()
	rule := func(text string, e Effect) []PolicyRule {
		rs, err := ParseRule(text, e, RuleContext{WorkspaceRoot: "/work/proj", Home: "/home/u"})
		if err != nil {
			t.Fatalf("rule %q: %v", text, err)
		}
		return rs
	}
	sets := map[string]RuleSet{
		"no rule":       {},
		"Bash":          {Settings: rule("Bash", Allow)},
		"Bash session":  {Session: rule("Bash", Allow)},
		"prefix rules":  {Settings: append(append(rule("Bash(rm:*)", Allow), rule("Bash(echo:*)", Allow)...), rule("Bash(cat:*)", Allow)...)},
		"ask Bash":      {Settings: rule("Bash", Ask)},
		"deny rm":       {Settings: append(rule("Bash(rm:*)", Deny), rule("Bash", Allow)...)},
		"find rule":     {Settings: append(rule("Bash(find:*)", Allow), rule("Bash(ls:*)", Allow)...)},
		"default allow": {Default: Allow},
		"default deny":  {Default: Deny},
	}
	if exact, err := ParseRule("Bash("+cmd+")", Allow, RuleContext{WorkspaceRoot: "/work/proj", Home: "/home/u"}); err == nil {
		sets["exact rule"] = RuleSet{Settings: exact}
	}
	return sets
}

// What Claude Code asks about with an allow rule for Bash, or with
// "Parse error" without one.
var guardedCommands = []string{
	"rm -rf $(echo x)", "rm -rf sub2 `echo x`", "sudo rm -r \"$(echo x)\"", "bash -c 'rm -rf $(echo x)'",
	"echo $(date", "echo ${X", "echo $((1+", "rm -rf sub $(date", `echo ok; rm -rf sub "$(date`,
	`echo "unterminated`, "echo `date", `echo hi \`, `cat notes.txt \`, "echo 'x",
	"find . -name '*.nosuch' -delete", `find . -name '*.nosuch' -exec cat {} \;`, "find . -fprint out", "ls | xargs -I{} echo {}",
}

// With these checks no verdict is more permissive than without them, in
// any mode and under any rule; and the verdict of a command they do not
// concern is the same.
func TestUnreadableNeverAllowsMore(t *testing.T) {
	rank := map[Effect]int{Allow: 0, Ask: 1, Deny: 2}
	modes := []Mode{ModeDefault, ModeAcceptEdits, ModeDontAsk, ModePlan, ModeAuto, ModeBypass}
	both := func(query Query, rs RuleSet) (before, after Verdict) {
		withoutUnreadable = true
		before = Evaluate(query, rs)
		withoutUnreadable = false
		return before, Evaluate(query, rs)
	}
	for _, mode := range modes {
		for _, cmd := range guardedCommands {
			for name, rs := range unreadableRuleSets(t, cmd) {
				before, after := both(q(mode, "Bash", shellFx, cmd), rs)
				if rank[after.Effect] < rank[before.Effect] {
					t.Errorf("%s, %s, %q: %s before, %s now", mode, name, cmd, before.Effect, after.Effect)
				}
			}
		}
		for _, list := range [][]string{runsInClaudeCode, wholeCommands} {
			for _, cmd := range list {
				for name, rs := range unreadableRuleSets(t, cmd) {
					before, after := both(q(mode, "Bash", shellFx, cmd), rs)
					if findAction(cmd) != "" {
						// A find that deletes runs under a rule on the
						// whole tool only: stricter under the others.
						if rank[after.Effect] < rank[before.Effect] {
							t.Errorf("%s, %s, %q: %s before, %s now", mode, name, cmd, before.Effect, after.Effect)
						}
						continue
					}
					if after.Effect != before.Effect || after.Reason != before.Reason || after.Floor != before.Floor {
						t.Errorf("%s, %s, %q: %s (%q) before, %s (%q) now", mode, name, cmd, before.Effect, before.Reason, after.Effect, after.Reason)
					}
				}
			}
		}
	}
}

// Claude Code 2.1.358 (live): what each mode and rule does with the
// guarded commands.
func TestUnreadableVerdicts(t *testing.T) {
	type c struct {
		mode   Mode
		rules  string
		cmd    string
		effect Effect
		reason string
	}
	for _, c := range []c{
		// No rule lifts a removal that cannot be checked, not even one
		// that names the command; dontAsk refuses it.
		{ModeDefault, "Bash", "rm -rf $(echo x)", Ask, removalSubstText},
		{ModeDefault, "exact rule", "rm -rf $(echo x)", Ask, removalSubstText},
		{ModeDefault, "prefix rules", "rm -rf $(echo x)", Ask, removalSubstText},
		{ModeDefault, "no rule", "rm -rf $(echo x)", Ask, removalSubstText},
		{ModeAcceptEdits, "Bash", "rm -rf $(echo x)", Ask, removalSubstText},
		{ModeAcceptEdits, "no rule", "rm -rf $(echo x)", Ask, removalSubstText},
		{ModeDontAsk, "Bash", "rm -rf $(echo x)", Deny, ""},
		{ModeDefault, "Bash", "echo $(date", Ask, removalUnreadText},
		{ModeDefault, "no rule", "echo ${X", Ask, removalUnreadText},
		{ModeAcceptEdits, "Bash", "echo $((1+", Ask, removalUnreadText},
		{ModeDontAsk, "Bash", "echo $(date", Deny, ""},
		{ModeDefault, "Bash", "rm -rf sub $(date", Ask, removalUnreadRmText},
		{ModeDefault, "prefix rules", "rm -rf sub $(date", Ask, removalUnreadRmText},
		// "Parse error": only a rule on the whole tool lets it run.
		{ModeDefault, "no rule", `echo "unterminated`, Ask, ParseErrorText},
		{ModeDefault, "no rule", "echo `date", Ask, ParseErrorText},
		{ModeDefault, "no rule", `echo hi \`, Ask, ParseErrorText},
		{ModeDefault, "no rule", `cat notes.txt \`, Ask, ParseErrorText},
		{ModeDefault, "prefix rules", `echo hi \`, Ask, ParseErrorText},
		{ModeDefault, "prefix rules", `cat notes.txt \`, Ask, ParseErrorText},
		{ModeDefault, "prefix rules", `echo "unterminated`, Ask, ParseErrorText},
		{ModeAcceptEdits, "no rule", `echo hi \`, Ask, ParseErrorText},
		{ModeDontAsk, "no rule", `echo hi \`, Deny, ""},
		{ModeDefault, "Bash", `echo hi \`, Allow, ""},
		{ModeDefault, "Bash", `echo "unterminated`, Allow, ""},
		{ModeAcceptEdits, "Bash", "echo `date", Allow, ""},
		{ModeDontAsk, "Bash", `cat notes.txt \`, Allow, ""},
		// Ordinary removals are not held up.
		{ModeDefault, "Bash", "rm -rf build", Allow, ""},
		{ModeDefault, "Bash", `rm "$f"`, Allow, ""},
		{ModeDefault, "Bash", "rm $(echo x)", Allow, ""},
		{ModeDefault, "Bash", `rm -rf "sub2/$(echo x)"`, Allow, ""},
		{ModeDefault, "Bash", "find . -name '*.nosuch' -delete", Allow, ""},
		{ModeAcceptEdits, "no rule", "rm -rf build", Allow, ""},
		{ModeDefault, "no rule", `echo hi \\`, Allow, ""},
	} {
		v := Evaluate(q(c.mode, "Bash", shellFx, c.cmd), unreadableRuleSets(t, c.cmd)[c.rules])
		if v.Effect != c.effect || (c.reason != "" && v.Reason != c.reason) {
			t.Errorf("%s, %s, %q: %s (%q), want %s (%q)", c.mode, c.rules, c.cmd, v.Effect, v.Reason, c.effect, c.reason)
		}
	}
}

// Claude Code 2.1.358 (live, -p): a find that runs commands or writes
// files asks under any rule but one on the whole tool, with its text.
func TestFindActionsNeedTheWholeTool(t *testing.T) {
	for cmd, act := range map[string]string{
		"find . -name '*.nosuch' -delete":            "-delete",
		`find . -name '*.nosuch' -exec cat {} \;`:    "-exec",
		"find . -name '*.nosuch' -exec cat {} +":     "-exec",
		`find . -name '*.nosuch' -execdir cat {} \;`: "-execdir",
		`find . -name '*.nosuch' -ok rm {} \;`:       "-ok",
		`find . -name '*.nosuch' -okdir cat {} \;`:   "-okdir",
		"find . -name '*.nosuch' -fprint out":        "-fprint",
		"find . -name '*.nosuch' -fprintf out x":     "-fprintf",
		"find . -name '*.nosuch' -fls out":           "-fls",
		"find . -name '*.nosuch' -fprint0 out":       "-fprint0",
		"cd sub && find . -delete":                   "-delete",
		"find . -name '*.nosuch'":                    "",
		"find . -name '*.nosuch' -print0":            "",
		"find . -newer notes.txt -ls":                "",
		"echo find -delete":                          "",
	} {
		if got := findAction(cmd); got != act {
			t.Errorf("%q: action %q, want %q", cmd, got, act)
		}
		if act == "" {
			continue
		}
		want := "find with '" + act + "' can run commands or change or delete files, so a general rule for find doesn't cover it"
		for _, rules := range []string{"find rule", "exact rule", "no rule"} {
			for _, mode := range []Mode{ModeDefault, ModeAcceptEdits} {
				sets := unreadableRuleSets(t, cmd)
				sets["find rule"] = RuleSet{Settings: mustRules(t, "Bash(find:*)", "Bash(cd:*)")}
				query := q(mode, "Bash", shellFx, cmd)
				query.PrintMode = true
				v := Evaluate(query, sets[rules])
				if v.Effect != Ask || askMessage(query, v) != want {
					t.Errorf("%s, %s, %q: %s, %q", mode, rules, cmd, v.Effect, askMessage(query, v))
				}
			}
		}
		if v := Evaluate(q(ModeDefault, "Bash", shellFx, cmd), unreadableRuleSets(t, cmd)["Bash"]); v.Effect != Allow {
			t.Errorf("Bash rule, %q: %s", cmd, v.Effect)
		}
	}
	// A find without such an action stays under its rule.
	if v := Evaluate(q(ModeDefault, "Bash", shellFx, "find . -name '*.go' -newer go.mod"), RuleSet{Settings: mustRules(t, "Bash(find:*)")}); v.Effect != Allow {
		t.Errorf("plain find under Bash(find:*): %s", v.Effect)
	}
}

func mustRules(t *testing.T, texts ...string) []PolicyRule {
	t.Helper()
	var out []PolicyRule
	for _, text := range texts {
		rs, err := ParseRule(text, Allow, RuleContext{WorkspaceRoot: "/work/proj", Home: "/home/u"})
		if err != nil {
			t.Fatalf("rule %q: %v", text, err)
		}
		out = append(out, rs...)
	}
	return out
}

// Claude Code 2.1.358 -p (live, parity run oddguard and one command a
// step): what the model is told of a command with a substitution that
// is asked about.
func TestSubstitutionTexts(t *testing.T) {
	for cmd, want := range map[string]string{
		"echo $(date +%Y)":                   nestedReason,
		"ls $(echo sub)":                     nestedReason,
		"echo `date +%Y`":                    nestedReason,
		"rm $(echo x)":                       nestedReason,
		"rm -f $(echo x)":                    nestedReason,
		"rmdir $(echo x)":                    nestedReason,
		"rm sub2/$(echo x)":                  nestedReason,
		"touch $(echo x.nosuch)":             nestedReason,
		`rm "$(echo x)"`:                     quotedReason,
		`touch "$(echo x)"`:                  quotedReason,
		`mv "$(echo x)" y.nosuch`:            quotedReason,
		`echo "$(date +%Y)"`:                 quotedReason,
		`rm -rf "sub2/$(echo x)"`:            "rm" + targetSuffix,
		`rm -rf "$(echo x)/y"`:               "rm" + targetSuffix,
		`mkdir "nosuchdir/$(echo x)"`:        "mkdir" + targetSuffix,
		`cp notes.txt "nosuchdir/$(echo x)"`: "cp" + targetSuffix,
		`echo x > "nosuchdir/$(echo x)"`:     redirectSubstReason,
		`rm "$f"`:                            "A variable in this command can't be checked before it runs",
		`echo "unterminated`:                 ParseErrorText,
	} {
		query := q(ModeDefault, "Bash", shellFx, cmd)
		query.PrintMode = true
		v := Evaluate(query, RuleSet{})
		if got := askMessage(query, v); v.Effect != Ask || got != want {
			t.Errorf("%q: %s, %q, want %q", cmd, v.Effect, got, want)
		}
	}
	if !strings.HasSuffix("rm"+targetSuffix, "rm target contains command-substitution or untracked-variable output — the path is runtime-determined and cannot be validated") {
		t.Error(targetSuffix)
	}
}

// Claude Code 2.1.358 (live): `ls | xargs -I{} echo {}` asks about its
// xargs; with the word apart it runs as the read-only command it is.
func TestXargsReplaceWordApart(t *testing.T) {
	if ReadOnlyShellCommand("ls | xargs -I{} echo {}") {
		t.Error("xargs -I{} is taken for read-only")
	}
	if !ReadOnlyShellCommand("ls | xargs -I {} echo {}") || !ReadOnlyShellCommand("echo y | xargs echo") {
		t.Error("xargs -I {} or plain xargs echo is not read-only any more")
	}
}

// The hint about xargs is given under the daemon's own configuration
// too (its rule "Bash" asks: the default was not reached, and the hint
// was never given), and after the part that needs approval (Claude Code
// 2.1.358 -p, live, parity run oddguard/prefix).
func TestXargsHintUnderTheConfigRule(t *testing.T) {
	config, err := ParseRule("Bash", Ask, RuleContext{WorkspaceRoot: "/work/proj", Home: "/home/u"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range config {
		config[i].Source = SourceConfig
	}
	rs := RuleSet{Session: mustRules(t, "Bash(echo:*)"), Config: config}
	query := q(ModeDefault, "Bash", shellFx, "ls | xargs -I{} echo {}")
	query.PrintMode = true
	v := Evaluate(query, rs)
	const want = "This Bash command contains multiple operations. The following part requires approval: xargs -I{} echo {}\n\nPermission rules already allow echo, but not through xargs. Run echo itself instead, with each file's path written out (no wildcards, braces or $(...))."
	if got := askMessage(query, v); v.Effect != Ask || got != want {
		t.Errorf("%s, %q", v.Effect, got)
	}
}

// A shift in ((…)) is no here-document: the lines after it are commands,
// and a removal among them is seen. The lines of a real here-document
// are text.
func TestRemovalAfterAShift(t *testing.T) {
	for cmd, want := range map[string]string{
		"((x<<2))\nrm -rf $(echo x)":           removalSubst,
		"((x<<2)); echo $x\nrm -rf `echo x`":   removalSubst,
		"cat <<EOF\nrm -rf $(echo x)\nEOF":     "",
		"cat <<EOF\nrm -rf $(echo x)\nEOF\nls": "",
		"cat <<EOF\nhi\nEOF\nrm -rf $(echo x)": removalSubst,
	} {
		if _, kind := uncheckedRemoval(cmd); kind != want {
			t.Errorf("%q: %q, want %q", cmd, kind, want)
		}
	}
}

// Claude Code 2.1.358 (live, prompt screens, parity run
// oddguard/prompt-*): a question no rule for the command would lift
// offers no such rule. "Parse error" and a find that runs commands or
// deletes have "Yes", the switch to auto mode and "No"; a removal that
// cannot be checked has "Yes" and "No" alone. Ordinary commands keep
// their rule answer.
func TestNoRuleAnswerThatWouldNotLiftTheQuestion(t *testing.T) {
	shellFx := []string{"shell"}
	for _, c := range []struct {
		cmd        string
		rule, auto bool
	}{
		{`echo "unterminated`, false, true},
		{"echo hi \\", false, true},
		{`echo 'x`, false, true},
		{`find . -name '*.nosuch' -delete`, false, true},
		{`find . -exec cat {} \;`, false, true},
		{`rm -rf $(echo x)`, false, false},
		{`echo $(date`, false, false},
		{`rm -rf sub $(date`, false, false},
		{`ls | xargs -I{} echo {}`, true, true},
		{`find . -name '*.go'`, true, true},
		{`npm test`, true, true},
	} {
		for _, mode := range []Mode{ModeDefault, ModeAcceptEdits} {
			qq := q(mode, "Bash", shellFx, c.cmd)
			qq.Cwd, qq.AutoAvailable = "/work/proj", true
			rule, auto := false, false
			for _, o := range GrantOptionsWith(qq, RuleSet{Default: Ask}) {
				switch {
				case o.Scope != ScopeOnce:
					rule = true
				case o.ThenMode == string(ModeAuto):
					auto = true
				case o.ThenMode != "":
					t.Errorf("%s in %s: offers the switch to %s", c.cmd, mode, o.ThenMode)
				}
			}
			if rule != c.rule || auto != c.auto {
				t.Errorf("%s in %s: rule answer %v, auto answer %v; want %v, %v", c.cmd, mode, rule, auto, c.rule, c.auto)
			}
		}
	}
}

// The prompt of a find that runs commands or deletes gives Claude
// Code's reason (2.1.358, live, prompt screen).
func TestFindActionPromptReason(t *testing.T) {
	qq := q(ModeDefault, "Bash", []string{"shell"}, `find . -name '*.nosuch' -delete`)
	qq.Cwd = "/work/proj"
	rs := RuleSet{Default: Ask}
	d := promptDetail("a1", qq, Evaluate(qq, rs), rs, nil)
	want := "find with '-delete' can run commands or change or delete files, so a general rule for find doesn't cover it"
	if d.Reason != want {
		t.Errorf("reason %q, want %q", d.Reason, want)
	}
}

// Claude Code 2.1.358 (live: permission_decision reason_type "rule" for
// `rm -rf build`, `mkdir d1` and `echo a > o.txt` in acceptEdits with
// --allowedTools Bash, "subcommandResults" without the rule or with a
// rule on the command): what acceptEdits lets run is put down to a rule
// that allows it when there is one (in auto mode: not a rule on the
// whole tool, which auto mode does not see). Nothing else changes: the
// same commands run, and what asks still asks.
func TestAcceptEditsNamesTheWholeToolRule(t *testing.T) {
	shellFx := []string{"shell"}
	whole := RuleSet{Default: Ask, Settings: mustRules(t, "Bash")}
	prefix := RuleSet{Default: Ask, Settings: mustRules(t, "Bash(rm:*)")}
	for _, cmd := range []string{"rm -rf build", "mkdir d1", "echo a > o.txt"} {
		qq := q(ModeAcceptEdits, "Bash", shellFx, cmd)
		qq.Cwd = "/work/proj"
		none := Evaluate(qq, RuleSet{Default: Ask})
		if none.Effect != Allow || none.Source != SourceMode {
			t.Fatalf("%s without a rule: %+v", cmd, none)
		}
		v := Evaluate(qq, whole)
		if v.Effect != Allow || v.Source == SourceMode || !strings.Contains(v.Reason, "settings rule Bash") {
			t.Errorf("%s under Bash: %+v", cmd, v)
		}
		if v := Evaluate(qq, prefix); v.Effect != Allow || (cmd == "rm -rf build") != strings.Contains(v.Reason, "settings rule Bash(rm:*)") {
			t.Errorf("%s under Bash(rm:*): %+v", cmd, v)
		}
		// Auto mode: the rule on the whole tool is not seen, the rule
		// on the command is.
		qa := qq
		qa.Mode = ModeAuto
		if v := Evaluate(qa, whole); v.Effect != Allow || v.Source != SourceMode {
			t.Errorf("%s under Bash in auto mode: %+v", cmd, v)
		}
		if v := Evaluate(qa, prefix); v.Effect != Allow || (cmd == "rm -rf build") != strings.Contains(v.Reason, "settings rule Bash(rm:*)") {
			t.Errorf("%s under Bash(rm:*) in auto mode: %+v", cmd, v)
		}
	}
	// A floor is not lifted by the rule's name.
	for _, cmd := range []string{"rm -rf $(echo x)", "rm -rf /", "echo $(date"} {
		qq := q(ModeAcceptEdits, "Bash", shellFx, cmd)
		qq.Cwd = "/work/proj"
		if v := Evaluate(qq, whole); v.Effect == Allow {
			t.Errorf("%s under Bash in acceptEdits: allowed (%+v)", cmd, v)
		}
	}
}

// Claude Code 2.1.358 (live, reason types of a probe under exact rules):
// a rule that is the command itself is named for a read-only command in
// auto mode, and for the command before a redirection that acceptEdits
// lets write. The verdicts are the mode's: nothing more runs.
func TestExactRuleIsNamed(t *testing.T) {
	shellFx := []string{"shell"}
	exact := RuleSet{Default: Ask, Settings: mustRules(t, "Bash(echo a)")}
	for _, c := range []struct {
		mode  Mode
		cmd   string
		named bool
	}{
		{ModeAuto, "echo a", true},
		{ModeAuto, "echo b", false},
		{ModeAuto, "echo a > o.txt", false},
		{ModeAcceptEdits, "echo a", true},
		{ModeAcceptEdits, "echo a > o.txt", true},
		{ModeAcceptEdits, "echo b > o.txt", false},
	} {
		qq := q(c.mode, "Bash", shellFx, c.cmd)
		qq.Cwd = "/work/proj"
		without, with := Evaluate(qq, RuleSet{Default: Ask}), Evaluate(qq, exact)
		if without.Effect != Allow || with.Effect != Allow {
			t.Errorf("%s in %s: %v without the rule, %v with it", c.cmd, c.mode, without.Effect, with.Effect)
		}
		if got := strings.Contains(with.Reason, "settings rule Bash(echo a)"); got != c.named {
			t.Errorf("%s in %s: reason %q", c.cmd, c.mode, with.Reason)
		}
	}
}
