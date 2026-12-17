package permissions

import (
	"strings"
	"testing"
)

// D347-57 (Claude Code 2.1.347, breaking): a Bash allow rule does not
// cover the program when xargs runs it; deny and ask rules still do.
func TestXargsNotCoveredByAllowRules(t *testing.T) {
	rm := mustParse(t, "Bash(rm *)", Allow)
	sed := mustParse(t, "Bash(sed *)", Allow)
	for _, cmd := range []string{"find . -name '*.tmp' | xargs rm", "xargs rm < list", "ls | xargs -0 -n 1 rm -f", "ls | nohup xargs rm", "ls | xargs timeout 5 rm"} {
		if anyMatch(rm, shellQuery(cmd)) {
			t.Errorf("Bash(rm *) allow covers %q", cmd)
		}
	}
	if anyMatch(sed, shellQuery("grep -l x . | xargs sed -i s/a/b/")) {
		t.Error("Bash(sed *) allow covers sed run by xargs")
	}
	// The program run directly, and a rule that names xargs, still allow.
	if !anyMatch(rm, shellQuery("rm a.tmp b.tmp")) || !anyMatch(rm, shellQuery("timeout 5 rm a")) {
		t.Error("Bash(rm *) must cover rm")
	}
	if !anyMatch(mustParse(t, "Bash(xargs rm *)", Allow), shellQuery("xargs rm -f")) {
		t.Error("Bash(xargs rm *) must cover xargs rm -f")
	}
	// A bare Bash allow rule covers everything.
	if !anyMatch(mustParse(t, "Bash", Allow), shellQuery("ls | xargs rm")) {
		t.Error("a bare Bash allow rule must cover xargs")
	}
	// Deny and ask rules see the program behind xargs.
	for _, effect := range []Effect{Deny, Ask} {
		if !anyMatch(mustParse(t, "Bash(rm *)", effect), shellQuery("find . | xargs rm -rf")) {
			t.Errorf("Bash(rm *) %s must match xargs rm", effect)
		}
	}
}

// D347-57 and D348-57: the command asks; dontAsk and -p (deny instead of
// prompting) tell the model Claude Code 2.1.348's text.
func TestXargsAllowedProgramText(t *testing.T) {
	rs := RuleSet{Default: Ask, Settings: settingsRules(t, nil, nil, []string{"Bash(rm *)", "Bash(find *)"})}
	const want = "Permission rules already allow rm, but not through xargs. Run rm itself instead, with each file's path written out (no wildcards, braces or $(...))."
	cmd := "find . -name '*.tmp' | xargs rm"
	v := Evaluate(q(ModeDefault, "Bash", shellFx, cmd), rs)
	if v.Effect != Ask || v.XargsHint != want {
		t.Fatalf("default mode: %+v", v)
	}
	if got := askMessage(q(ModeDefault, "Bash", shellFx, cmd), v); got != want {
		t.Errorf("-p refusal = %q", got)
	}
	if v := Evaluate(q(ModeDontAsk, "Bash", shellFx, cmd), rs); v.Effect != Deny || v.Reason != want {
		t.Errorf("dontAsk: %+v", v)
	}
	// rm run directly is allowed.
	if v := Evaluate(q(ModeDontAsk, "Bash", shellFx, "rm a.tmp b.tmp"), rs); v.Effect != Allow {
		t.Errorf("rm direct: %+v", v)
	}
	// No rule allows the program: the usual refusal.
	if v := Evaluate(q(ModeDontAsk, "Bash", shellFx, "ls | xargs shred"), rs); v.Effect != Deny || v.Reason != dontAskReason || v.XargsHint != "" {
		t.Errorf("no rule: %+v", v)
	}
	// A read-only program behind xargs needs no rule.
	if v := Evaluate(q(ModeDontAsk, "Bash", shellFx, "find . -name x | xargs grep foo"), rs); v.Effect != Allow {
		t.Errorf("read-only xargs: %+v", v)
	}
}

// D349-05 (Claude Code 2.1.349): the body of a here-document is data:
// deny and ask rules do not match the commands it mentions, at any
// length.
func TestHeredocBodyNotMatched(t *testing.T) {
	deny := mustParse(t, "Bash(rm -rf *)", Deny)
	ask := mustParse(t, "Bash(curl *)", Ask)
	long := strings.Repeat("filler line about the change\n", 500) // over 10,000 characters
	for _, cmd := range []string{
		"git commit -F - <<'EOF'\nFix: stop calling rm -rf build\nEOF",
		"git commit -F - <<\"EOF\"\nrm -rf x\ncurl http://x\nEOF\n",
		"git commit -F - <<EOF\nrm -rf x\nEOF",
		"cat <<-'EOF' > /dev/null\n\trm -rf x\n\tEOF",
		"git commit -F - <<'EOF'\n" + long + "rm -rf x\ncurl http://x\nEOF",
		"cat <<'A' <<'B'\nrm -rf a\nA\ncurl http://b\nB",
		"cat <<'EOF' # note\nrm -rf x\nEOF",
	} {
		if anyMatch(deny, shellQuery(cmd)) || anyMatch(ask, shellQuery(cmd)) {
			t.Errorf("rule matched the here-document body of %q", cmd[:min(len(cmd), 60)])
		}
	}
	// A command after the body is a command.
	for _, cmd := range []string{
		"cat <<'EOF'\nhello\nEOF\nrm -rf x",
		"cat <<'EOF' && rm -rf x\nhello\nEOF",
		"rm -rf x <<'EOF'\nhello\nEOF",
	} {
		if !anyMatch(deny, shellQuery(cmd)) {
			t.Errorf("deny rule missed %q", cmd)
		}
	}
	// An unterminated body stays unreadable; the delimiter is no argument.
	if p := parseShell("cat <<'EOF'\nrm -rf x"); !p.Opaque || len(p.Segments) != 1 {
		t.Errorf("unterminated: %+v", p)
	}
	if p := parseShell("cat <<'EOF'\nx\nEOF"); len(p.Segments) != 1 || strings.Join(p.Segments[0], " ") != "cat" {
		t.Errorf("segments: %+v", p.Segments)
	}
	// A here-string is no here-document.
	if p := parseShell("grep x <<< 'rm -rf y'"); !p.Opaque {
		t.Errorf("here-string: %+v", p)
	}
}
