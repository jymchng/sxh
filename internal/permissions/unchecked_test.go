package permissions

import (
	"strings"
	"testing"
)

const uc = " in this command can't be checked before it runs"

// The reasons of Claude Code 2.1.358 (live, 2026-12-31): one row for
// each command, "" where it gives none of them.
func TestUncheckedCommand(t *testing.T) {
	nested, quoted, variable := "A nested command"+uc, "Quoted text"+uc, "A variable"+uc
	runs := func(n string) string {
		return "'" + n + "' can run other commands, which can't be checked before it runs"
	}
	starts := func(n string) string { return "What '" + n + "' starts can't be checked before it runs" }
	target := func(n string) string { return n + targetSuffix }
	for _, c := range [][2]string{
		{"touch a\u00a0b", spaceReason}, {"ls '\u00a0'", spaceReason}, {"ls \u200b", spaceReason}, {"ls \u2029", spaceReason}, {"touch a\ufeffb $X", spaceReason},
		{"touch a\u200db", ""}, {"touch a\u2060b", ""}, {"touch a\u200eb", ""}, {"ls \u180e", ""}, {"ls \u2800", ""},
		{"touch =x", equalsReason}, {"echo =x", equalsReason}, {"touch '=x'", ""}, {"echo a = b", ""},
		{"touch $FOO", variable}, {`touch "$FOO"`, variable}, {"touch ${FOO}", braceVariableReason}, {"A=1; touch $A", ""}, {"touch $HOME/x", ""}, {"echo $?", variable},
		{"touch $X $(date)", variable}, {"touch $(date) $X", nested}, {`touch "$(date)" $X`, quoted}, {"touch $X; (touch y)", variable}, {"(touch y); touch $X", variable},
		{"touch $'a' $X", "Text with escape codes" + uc}, {`touch $"a"`, plainReason}, {"touch 'a\n# b' $X", variable}, {"eval $X", variable}, {"eval $(echo a)", nested},
		{"echo `date`", nested}, {"touch x && echo $(date)", nested}, {"echo a > $(echo x)", nested}, {`echo a > "$(echo x)"`, quoted}, {`echo x > "d/$(echo x)"`, redirectSubstReason},
		{`echo "$(touch x)"`, quoted}, {`touch "a$(echo x)"`, quoted}, {"touch \"`echo x`\"", quoted}, {`echo "now $(date)"`, ""}, {`echo "a/$(date)"`, ""}, {`touch "$((1+1))"`, quoted},
		{`mkdir "d/$(echo x)"`, target("mkdir")}, {"touch $((1+1))", target("touch")}, {"touch a$((1+1))", target("touch")}, {`touch "d/$((1+1))"`, target("touch")}, {`touch "d/$(x)"`, target("touch")}, {`touch "d/$(date; ls)"`, plainReason},
		{"echo $((1+1))", ""}, {"echo $((X+1))", "Arithmetic expansion references variable or non-literal: X"}, {"echo $[1+1]", "Arithmetic expansion references variable or non-literal: $["},
		{"touch <(echo a)", "A command used as a file" + uc}, {"tee >(cat)", "A command used as a file" + uc},
		{"touch {a,b} $X", braceListReason}, {"touch $X {a,b}", variable}, {"ls; touch {1..3}", braceRangeReason}, {"echo {a}", ""}, {"echo '{a,b}'", ""},
		{"cat > h <<EOF\na $X\nEOF", heredocReason}, {"cat > h <<-EOF\n\ta\n\tEOF", heredocReason}, {"cat > h <<\"EOF\"\na\nEOF", ""}, {"cat > h <<\\EOF\na\nEOF", ""}, {"cat <<'EOF'\n$X `x`\nEOF", ""},
		{"touch $X <<EOF\na\nEOF", variable}, {"cat <<'EOF' > h\na\nEOF", "A file redirect" + uc}, {"cat <<EOF > $X\na\nEOF", "A file redirect" + uc}, {"cat <<'EOF' 2>&1\na\nEOF", "A file redirect" + uc},
		{"cat <<'EOF' | grep a\na\nEOF", "A pipeline" + uc}, {"cat <<'EOF' && touch y\na\nEOF", heredocTailReason}, {"cat <<EOF; touch $X\na\nEOF", heredocTailReason},
		{"cat <<'A' <<'B'\na\nA\nb\nB", "Parser did not consume trailing input"}, {"cat <<'EOF'\na\nEOF\ntouch y", ""}, {"cat > h <<'EOF'\na\nEOF\ncat > i <<EOF\na\nEOF", heredocReason}, {"touch x <<< a", ""}, {"cat <<< $X", variable},
		{"touch x <> y", "Unrecognized redirect shape"}, {"touch x {fd}>y", "Redirect uses {fd} fd-variable assignment — modifies shell variable as side effect"}, {"touch x >& $X", variable}, {"touch x 2>&1", ""}, {"touch x &> log", ""}, {"echo a >| x", ""}, {"touch x 3<&0", ""},
		{"A=(1 2); touch x", "A list of values" + uc}, {"A[0]=1; touch x", plainReason}, {"A+=1; touch x", ""}, {"A=$X; touch y", variable}, {"A=$(date) touch x", ""}, {"A=$(date); touch $A", variable}, {`A="$(date)" touch x`, quoted}, {"A=$'x'; touch x", "Text with escape codes" + uc}, {"X=1 Y=2", "Variable assignments" + uc},
		{"for i in 1 2; do touch $i; done", variable}, {"while read l; do ls; done", ""}, {"while read l; do touch $l; done < a.txt", "A while or until loop" + uc}, {"while read l; do touch $l; done", variable}, {"while true; do ls; done < a.txt", "A while or until loop" + uc}, {"for i in a; do ls; done > x", "A for or select loop" + uc}, {"if true; then ls; fi > x", "An if statement" + uc},
		{"f() { touch x; }; f", "A function definition" + uc}, {"case a in a) touch x;; esac", "A case statement" + uc}, {"select i in a; do touch y; done", "select statement reads stdin into $REPLY; cannot statically model"}, {"for ((i=0;i<2;i++)); do touch y; done", "A counting for loop" + uc}, {"((x++)); touch y", "A group in braces or double parentheses" + uc}, {"{ touch x; }", "A group in braces or double parentheses" + uc},
		{"(touch x)", groupReason}, {"(touch y); { touch x; }", "A group in braces or double parentheses" + uc}, {"(touch y) > z", "A group in parentheses" + uc}, {"echo a | (cat)", groupReason}, {"(eval x)", runs("eval")}, {"(touch y); eval x", runs("eval")},
		{"eval touch x", runs("eval")}, {"command eval x", runs("eval")}, {"nohup eval x", runs("eval")}, {"env eval x", runs("eval")}, {"'eval' x", runs("eval")}, {"X=1 eval x", runs("eval")}, {"/usr/bin/eval x", ""}, {"echo eval", ""}, {"ls; . x", runs(".")}, {"hash", runs("hash")}, {"alias", runs("alias")}, {"exec > log", runs("exec")},
		{"shopt -s extglob", "Zsh builtin 'shopt' can bypass security checks"}, {"watch ls", starts("watch")}, {"setsid", ""}, {"flock x ls", starts("flock")}, {"jobs -x ls", starts("jobs -x")}, {"jobs", ""}, {"print -P x", "What 'print -P' expands can't be checked before it runs"},
		{"find . -exec touch x \\;", findActionText("-exec")}, {"find . -name *.x", findGlobReason}, {"find . -name '*.x'", ""}, {"find * -name x", findGlobReason},
		{"awk 'BEGIN{system(\"ls\")}'", "awk program contains system() which executes arbitrary commands"}, {"awk -f x.awk a", "awk has an option that can't be checked before it runs"}, {"awk '{print | \"cat\"}' a", `awk program contains a command pipe (| "cmd" or | getline) which executes arbitrary commands`}, {"awk *.x", awkGlobReason}, {"awk '{print $1}' a", ""},
		{"jq --rawfile a b .", jqFlagsReason}, {"jq 'system(1)'", "jq command contains system() function which executes arbitrary commands"}, {"jq -r .a b", ""},
		{"cat /proc/self/environ", procReason}, {"echo 'a\n# b'", quotedHashReason}, {"touch \"a\n # b\"", quotedHashReason}, {"touch x # a 'q\ntouch y", ""},
		{"ls &&", ParseErrorText}, {"| ls", ParseErrorText}, {"; ls", ParseErrorText}, {"then ls", ParseErrorText}, {"done", ParseErrorText}, {"if ls; then ls", ParseErrorText},
		{"touch a \\\n b", ""}, {"! touch x", ""}, {"[[ $X ]] && touch y", variable}, {"echo a!b # c", ""}, {"git commit -m \"$(cat <<'EOF'\na (b\nEOF\n)\"", ""},
	} {
		if got := uncheckedCommand(c[0]).text; got != c[1] {
			t.Errorf("%q:\n  %q\nwant\n  %q", c[0], got, c[1])
		}
	}
}

// What Claude Code 2.1.358 runs without asking although it is more than
// a list of commands (live, -p), and what it asks about.
func TestReadOnlyCompound358(t *testing.T) {
	for cmd, want := range map[string]bool{
		"if ls; then ls; fi": true, "if ls; then ls; elif ls; then ls; fi": true, "for i in a b; do ls; done": true, "for i in $(ls); do ls; done": true, "for i in *; do ls; done": true, "for i; do ls; done": true, "while false; do ls; done": true, "until true; do ls; done | cat": true,
		"if true; then\n  ls\nfi": true, "for i in a; do for j in b; do ls; done; done": true, "while [ -f x ]; do sleep 1; done": true, "[ -f a ] && ls": true, "[[ -f a.txt ]] && ls": true, "! ls": true, `echo "now $(date)"`: true, "cat <<'EOF'\n$X\nEOF": true, "A=`date`": true,
		"if ls; then rm x; fi": false, "for i in $(rm x); do ls; done": false, "for i in a; do echo $i; done": false, `echo "now $(rm x)"`: false, `echo "$(date)"`: false, "A=$(rm x)": false, "PATH=$(echo x); ls": false, "if ls; then ls > x; fi": false, `cat "d/$(date)"`: false,
		"[[ 'a[$(x)]' -eq 0 ]]": false, "[[ a[1] -eq 0 ]]": false, "[[ -v x ]]": false, "[ -v 'a[$(x)]' ]": false, "for i in a; do cd sub; done": false, "(ls)": false, "{ ls; }": false, "while read l; do ls; done": false,
		"ls \u00a0": false, "echo ~root": false, "ls ~/x": true, "ls &&": false, "stdbuf -o0 ls": false, "timeout 5 ls": true, "echo 'if x'": true, "if ls; then ls; fi | tee x": false, "f() { ls; }; f": false, "for i in a; do ls; done; rm x": false,
	} {
		if got := ReadOnlyShellCommand(cmd); got != want {
			t.Errorf("%q: %v (flat %q, %q)", cmd, got, flatShell(cmd), uncheckedCommand(cmd).text)
		}
	}
}

// The reasons that need the folders, and the answers offered.
func TestUncheckedAnswers(t *testing.T) {
	for cmd, want := range map[string]struct{ text, option string }{
		"cd sub && git status":         {cdGitReason, ""},
		"git status && cd sub":         {cdGitReason, ""},
		"popd; git status":             {cdGitReason, ""},
		"cd sub && xargs git status":   {cdGitReason, ""},
		"cd sub && git status && rm *": {cdGitReason, ""},
		"(cd sub && git status)":       {groupReason, ""},
		"cd . && git commit -m x":      {"", "git commit *"},
		"cd sub && hg status":          {"", "hg status *"},
		"touch *.x":                    {wildcardText, "allow access to"},
		"touch *.x '$y'":               {wildcardText, "allow access to"},
		"touch '$y' ~root/x":           {pathReason, "allow access to"},
		"touch ~root/x '$y'":           {tildeUserReason, ""},
		"cat sub/../a.txt":             {climbText, ""},
		"git diff sub/../a.txt":        {climbText, ""},
		"cat sub/../../x":              {"", ""},
		"echo '$x'":                    {"", ""},
		"echo a > *.x":                 {pathReason, "allow access to"},
		"touch $X":                     {VariableReason, ""},
		"touch '$HOME/x'":              {pathReason, "allow access to"},
		`touch "$HOME/x"`:              {"", ""},
		`mkdir "d/$(echo x)"`:          {"mkdir" + targetSuffix, "mkdir *"},
		"if true; then touch x; fi":    {"", "allow access to"},
		"eval touch x":                 {"'eval' can run other commands, which can't be checked before it runs", ""},
	} {
		query := q(ModeDefault, "Bash", shellFx, cmd)
		if got := uncheckedReason(query).text; got != want.text {
			t.Errorf("%q: %q, want %q", cmd, got, want.text)
		}
		options := ""
		for _, o := range GrantOptions(query)[1:] {
			if o.ThenMode == "" {
				options += o.Label
			}
		}
		if want.option == "" && want.text != "" && want.text != climbText && options != "" || !strings.Contains(options, want.option) {
			t.Errorf("%q offers %q, want %q", cmd, options, want.option)
		}
	}
}
