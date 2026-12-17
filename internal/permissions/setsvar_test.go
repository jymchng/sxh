package permissions

import (
	"strings"
	"testing"
)

func TestSetsVariable(t *testing.T) {
	yes := []string{"FOO=1 make", "export PATH=/x; make", "X=1", "env A=b make", "make && declare -x Y=2", "readonly Z=1"}
	no := []string{"make", "echo a=b", "export PATH", "git commit -m 'x=y'", "env make"}
	for _, c := range yes {
		if !SetsVariable(c) {
			t.Errorf("SetsVariable(%q) = false", c)
		}
	}
	for _, c := range no {
		if SetsVariable(c) {
			t.Errorf("SetsVariable(%q) = true", c)
		}
	}
}

// D349-50: a variable-setting command that runs outside the sandbox
// asks, with its reason, even when a rule allows it; dontAsk refuses it.
func TestSandboxStartupFileAsks(t *testing.T) {
	call := SandboxCall{Escape: true, Reason: "sets a variable and runs outside the sandbox, and the shell reads /h/.zshenv for every command"}
	allow := defaultRules()
	allow.Settings = mustParse(t, "Bash", Allow)
	qq := q(ModeDefault, "Bash", shellFx, "export A=1; docker ps")
	v := adjustForSandbox(qq, allow, Evaluate(qq, allow), call)
	if v.Effect != Ask || v.Reason != call.Reason || v.Source != SourceSandbox {
		t.Fatalf("default mode: %+v", v)
	}
	dq := q(ModeDontAsk, "Bash", shellFx, "export A=1; docker ps")
	v = adjustForSandbox(dq, allow, Evaluate(dq, allow), call)
	if v.Effect != Deny || !strings.Contains(v.Reason, ".zshenv") {
		t.Fatalf("dontAsk: %+v", v)
	}
}
