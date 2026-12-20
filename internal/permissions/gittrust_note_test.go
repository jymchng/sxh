package permissions

import (
	"encoding/json"
	"strings"
	"testing"
)

// D352-09 (Claude Code 2.1.352, live): the prompt of a git status below
// an untrusted repository top says how to trust it, and offers "Yes",
// the switch to auto mode and "No" only.
func TestGitTopUntrustedPromptNote(t *testing.T) {
	query := q(ModeDefault, "Bash", shellFx, "git status")
	query.GitTopUntrusted, query.AutoAvailable = "/home/u", true
	rs := defaultRules()
	v := Evaluate(query, rs)
	if v.Effect != Ask {
		t.Fatalf("verdict: %+v", v)
	}
	d := promptDetail("apr_1", query, v, rs, nil)
	const want = `The git repository this project is in isn't trusted. Its settings can make git run programs. If you trust it, run sxh --permission-mode manual in this project and accept the trust dialog, or name it with --add-dir at the start, which also loads its skills and commands. Its folder: "/home/u"`
	if d.Reason != want {
		t.Errorf("reason:\n got %q\nwant %q", d.Reason, want)
	}
	var opts []GrantOption
	if err := json.Unmarshal(d.GrantOptions, &opts); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, o := range opts {
		labels = append(labels, o.Label)
	}
	if got := strings.Join(labels, " | "); got != "Yes | "+AutoModeOptionLabel {
		t.Errorf("options: %s", got)
	}
	// A command that is not concerned keeps its own prompt.
	other := q(ModeDefault, "Bash", shellFx, "git push")
	other.GitTopUntrusted = "/home/u"
	if d := promptDetail("apr_2", other, Evaluate(other, rs), rs, nil); strings.Contains(d.Reason, "isn't trusted") {
		t.Errorf("git push reason: %q", d.Reason)
	}
}
