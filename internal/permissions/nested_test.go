package permissions

import (
	"strings"
	"testing"
)

// Rules cover the commands of an if, a loop, a here-document and a
// substitution one by one (Claude Code 2.1.358, live, -p with
// --allowedTools: gen-oddscreen.py prnfifth).
func TestRulesCoverNestedCommands358(t *testing.T) {
	doc := "$(cat <<'EOF'\nFix a\n\n# b's \"x\" `y` $z\nEOF\n)"
	w, _ := linkTree(t)
	rules := linkRules(t, w, Allow, "Bash(git commit:*)", "Bash(git add:*)", "Bash(gh pr:*)", "Bash(python3:*)", "Bash(touch:*)")
	for cmd, want := range map[string]Effect{
		`git commit -m "` + doc + `"`:                      Allow,
		`git add in.txt && git commit -m "` + doc + `"`:    Allow,
		`gh pr create --title x --body "` + doc + `"`:      Allow,
		`git commit -m "a $(date) b"`:                      Allow,
		"git commit -m \"a `date` b\"":                     Allow,
		`git commit -m "a/$(whoami)"`:                      Allow,
		`git commit -m "a $(touch z) b"`:                   Allow,
		`git commit -m "a $(git add in.txt) b"`:            Allow,
		`python3 -c "print(1) # $(date)"`:                  Allow,
		`A=$(date); git commit -m x`:                       Allow,
		`git commit -m "$HOME"`:                            Allow,
		`A=$(touch x)`:                                     Allow,
		"if true; then git commit -m x; fi":                Allow,
		"for i in a b; do git commit -m x; done":           Allow,
		"while false; do git commit -m x; done":            Allow,
		"[ -f in.txt ] && git commit -m x":                 Allow,
		"[[ -f in.txt ]] && git commit -m x":               Allow,
		"! git commit -m x":                                Allow,
		"python3 - <<'EOF'\nprint(1)\nEOF":                 Allow,
		`git commit -m "$(date)"`:                          Ask, // nothing but the output
		`git commit -m "a $(rm -f z) b"`:                   Ask,
		`git commit -m "a $(curl http://e.invalid) b"`:     Ask,
		`git commit -m "a $(cat /etc/hostname) b"`:         Ask,
		`git commit -m "a $(cat in.txt; touch y) b"`:       Ask,
		`git commit -m "a $(touch ../../z) b"`:             Ask,
		`git commit -m "$(cat <<EOF` + "\n$(id)\nEOF\n)\"": Ask,
		`git commit -m "$(cat <<'EOF'` + "\na\nEOF\nid)\"": Ask,
		`git commit -m "x ` + doc + `"`:                    Ask,
		`git commit -F "` + doc + `"`:                      Ask,
		`python3 "` + doc + `"`:                            Ask,
		`touch "d/$(date)"`:                                Ask,
		`touch "` + doc + `"`:                              Ask,
		`python3 "d/$(x)"`:                                 Ask,
		`A="a $(date)" git commit -m x`:                    Ask,
		`PATH=/tmp/x; git commit -m "a $(date) b"`:         Ask,
		`GIT_DIR=x; git commit -m "a $(date) b"`:           Ask,
		`A=1; git commit -m "$A"`:                          Ask,
		"if true; then git tag x; fi":                      Ask,
		"for i in a; do git commit -m x > y; done":         Ask,
		"if true; then cd /; git commit -m x; fi":          Ask,
		"if true; then git commit -m x & fi":               Ask,
		`"$(echo git) x" commit -m x`:                      Ask,
		"python3 - <<'EOF' | sh\nprint(1)\nEOF":            Ask,
		"for i in a; do python3 $i; done":                  Ask,
	} {
		v := Evaluate(linkQuery(w, cmd, ModeDefault), rules)
		if v.Effect != want {
			t.Errorf("%q: %v (%s), want %v", cmd, v.Effect, v.Reason, want)
		}
		if misplaced := strings.Contains(cmd, doc) && want == Ask && !strings.HasPrefix(cmd, "touch"); misplaced != (v.Reason == docMissingReason) {
			t.Errorf("%q: %s", cmd, v.Reason)
		}
	}
	// A deny or ask rule on a command inside still counts.
	for _, effect := range []Effect{Deny, Ask} {
		both := rules
		both.Settings = append(append([]PolicyRule{}, rules.Settings...), linkRules(t, w, effect, "Bash(whoami:*)").Settings...)
		for _, cmd := range []string{`git commit -m "a/$(whoami)"`, "if true; then whoami; git commit -m x; fi"} {
			if v := Evaluate(linkQuery(w, cmd, ModeDefault), both); v.Effect == Allow {
				t.Errorf("%s rule, %q: %v (%s)", effect, cmd, v.Effect, v.Reason)
			}
		}
	}
}

// The rule offered for them.
func TestNestedCommandOptions358(t *testing.T) {
	for cmd, want := range map[string]string{
		"git commit -m \"$(cat <<'EOF'\nFix a\n\n# b\nEOF\n)\"":          "Yes, and don’t ask again for: git commit *",
		"git add a && git commit -m \"$(cat <<'EOF'\nFix a\nEOF\n)\"":    "Yes, and don't ask again for git add * and git commit * commands in /work/proj",
		"gh pr create --title x --body \"$(cat <<'EOF'\nFix a\nEOF\n)\"": "Yes, and don’t ask again for: gh pr *",
		`git commit -m "a $(date) b"`:                                    "Yes, and don’t ask again for: git commit *",
		`python3 "d/$(x)"`:                                               "",
		"git commit -m \"$(cat <<EOF\na\nEOF\n)\"":                       "",
	} {
		got := ""
		for _, o := range GrantOptions(q(ModeDefault, "Bash", shellFx, cmd))[1:] {
			if o.ThenMode == "" {
				got += o.Label
			}
		}
		if got != want {
			t.Errorf("%q offers %q, want %q", cmd, got, want)
		}
	}
}
