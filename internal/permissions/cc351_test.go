package permissions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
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
	// A wildcard as xargs's program could run anything.
	if ReadOnlyShellCommand("ls | xargs ca*") || !ReadOnlyShellCommand("ls | xargs cat") {
		t.Error("xargs with a wildcard program must not be read-only")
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

// OWN-139 (Claude Code 2.1.358, live; before, the texts of 2.1.348): an rm
// of the working directory, the start directory or a parent, and one of
// the disk, a top-level folder or the home folder, name the folder and
// say what it is. No allow rule lifts them.
func TestCriticalRemovalTexts(t *testing.T) {
	const approval = " This requires explicit approval and cannot be auto-allowed by permission rules."
	wd := func(p string) string {
		return "Dangerous rm operation detected: '" + p + "'\n\nThis command would remove a workspace directory (the working directory, an additional working directory, or one of their parent directories)." + approval
	}
	crit := func(p string) string {
		return "Dangerous rm operation detected: '" + p + "'\n\nThis command would remove a critical system directory." + approval
	}
	follow := func(p string) string {
		return "Dangerous rm operation detected: '" + p + "'\n\nsxh can't follow the directory changes in this command, so it can't tell what that target would remove." + approval +
			"\n\nTo let the check see what would be removed, name the folder's whole path in the rm command, keep any wildcard, and leave out the cd."
	}
	for cmd, want := range map[string]string{
		"rm -rf .":                wd("/work/proj/sub"),
		"rm -rf ..":               wd("/work/proj"),
		"rm -rf *":                wd("/work/proj/sub/*"),
		"rm -rf /work/proj":       wd("/work/proj"),
		"rm -rf /work/proj/sub":   wd("/work/proj/sub"), // the shell's directory
		"rm -rf /work":            crit("/work"),
		"rm -rf /":                crit("/"),
		"rm -rf /usr":             crit("/usr"),
		"sudo rm -rf /etc/":       crit("/etc/"),
		"rm -rf ~":                crit("/home/u"),
		"rm -rf $HOME":            crit("/home/u"),
		"rm -rf /home/u":          crit("/home/u"),
		"rm -rf ../../proj/":      wd("/work/proj"),
		"rm -rf ../*":             "Dangerous rm operation detected: '/work/proj/*'\n\nThis command's removal target cannot be statically resolved to a directory." + approval,
		"cd x && rm -rf ..":       follow(".."),
		"cd x && rm -rf ../n/*":   follow("../n/*"),
		"rm -rf /work/proj/sub/x": "",
		"rm -rf /home/u/notes":    "",
		"rm -rf build":            "",
		"echo rm -rf /":           "",
		"rm -- -rf":               "",
	} {
		query := q(ModeDefault, "Bash", shellFx, cmd)
		query.Cwd = "/work/proj/sub"
		if got := criticalFloor(query); got != want {
			t.Errorf("%q: floor %q, want %q", cmd, got, want)
		}
	}
	// The home folder above the workspace is still the home folder
	// (Claude Code 2.1.351 and 2.1.352, live: "Dangerous rm operation
	// on critical path: <home>/" for a project at ~/proj).
	home := q(ModeDefault, "Bash", shellFx, "rm -rf ~")
	home.WorkspaceRoot = "/home/u/proj"
	if got := criticalFloor(home); got != crit("/home/u") {
		t.Errorf("home above the workspace: %q", got)
	}
	// An allow rule naming the command exactly does not lift it, in any
	// mode; bypass asks too; dontAsk refuses.
	rs := RuleSet{Default: Ask, Settings: settingsRules(t, nil, nil, []string{"Bash(rm -rf .)", "Bash(rm *)"})}
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeBypass} {
		if v := Evaluate(q(mode, "Bash", shellFx, "rm -rf ."), rs); v.Effect != Ask || v.Reason != wd("/work/proj") {
			t.Errorf("%s: %+v", mode, v)
		}
	}
	if v := Evaluate(q(ModeDontAsk, "Bash", shellFx, "rm -rf ."), rs); v.Effect != Deny || !strings.Contains(v.Reason, wd("/work/proj")) {
		t.Errorf("dontAsk: %+v", v)
	}
}

// D347-04: the file tools do not write into the rm guard's folder.
func TestRmGuardFolderProtected(t *testing.T) {
	st := NewDaemonState([]string{"/data/sxh/rm-guard"}, nil)
	if why := st.Reason("/data/sxh/rm-guard/rm", "/work", "/home/u"); !strings.Contains(why, "a script there can run in place of rm") {
		t.Errorf("reason: %q", why)
	}
}

// D349-53 (Claude Code 2.1.349): git status, diff and log ask first,
// except in auto mode, when only a folder inside the repository is
// trusted; a trusted top folder, or one in the working directories, lets
// them run as read-only commands.
func TestGitReadsAskBelowUntrustedTop(t *testing.T) {
	top := t.TempDir()
	sub := filepath.Join(top, "pkg", "sub")
	if err := os.MkdirAll(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	trusted := map[string]bool{}
	s := &Service{trustedDir: func(_ context.Context, dir string) bool { return trusted[dir] }}
	rs := defaultRules()
	eval := func(mode Mode, cmd, root string, dirs ...string) Verdict {
		query := q(mode, "Bash", shellFx, cmd)
		query.WorkspaceRoot, query.WorkingDirs = root, dirs
		query.GitTopUntrusted = s.untrustedGitTop(context.Background(), query)
		return Evaluate(query, rs)
	}
	for _, cmd := range []string{"git status", "git diff --stat", "git log --oneline -3", "git status && ls"} {
		if v := eval(ModeDefault, cmd, sub); v.Effect != Ask {
			t.Errorf("%q below an untrusted top: %+v", cmd, v)
		}
		if v := eval(ModeAuto, cmd, sub); v.Effect != Allow {
			t.Errorf("%q in auto mode: %+v", cmd, v)
		}
		if v := eval(ModeDefault, cmd, top); v.Effect != Allow {
			t.Errorf("%q at the top: %+v", cmd, v)
		}
		if v := eval(ModeDefault, cmd, sub, sub, top); v.Effect != Allow {
			t.Errorf("%q with the top a working directory: %+v", cmd, v)
		}
	}
	// Other read-only git commands are not concerned.
	if v := eval(ModeDefault, "git branch --show-current", sub); v.Effect != Allow {
		t.Errorf("git branch: %+v", v)
	}
	if v := eval(ModeDontAsk, "git status", sub); v.Effect != Deny {
		t.Errorf("dontAsk: %+v", v)
	}
	trusted[top] = true
	if v := eval(ModeDefault, "git status", sub); v.Effect != Allow {
		t.Errorf("trusted top: %+v", v)
	}
}

// dontAsk mode's refusal in Claude Code 2.1.351's words (live,
// 2026-12-20: parity harness sandbox/dis-dontask).
func TestDontAskDeniedText(t *testing.T) {
	got := (&Service{}).modelDenial(context.Background(), tools.CheckRequest{Tool: "Bash"}, dontAskReason)
	text, bare := tools.CutBare(got)
	if !bare || !strings.HasPrefix(text, "Permission to use Bash has been denied because sxh is running in don't ask mode. IMPORTANT: You *may* attempt to accomplish this action using other tools") ||
		!strings.HasSuffix(text, "STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed.") {
		t.Fatalf("refusal: %q", got)
	}
	// With the floor's reason too.
	if got := (&Service{}).modelDenial(context.Background(), tools.CheckRequest{Tool: "Write"}, dontAskReason+" (outside the workspace)"); !strings.Contains(got, "Permission to use Write has been denied because sxh is running in don't ask mode.") {
		t.Fatalf("refusal with a floor: %q", got)
	}
}
