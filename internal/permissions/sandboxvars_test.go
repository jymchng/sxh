package permissions

import "testing"

// D352-53 and the 2.1.351 behaviour beside it (live, 2026-12-20): which
// variable-setting commands the sandbox auto-allow accepts.
func TestAutoAllowVariables(t *testing.T) {
	yes := []string{
		"ls", "NODE_USE_ENV_PROXY=1 ls", "NODE_USE_ENV_PROXY=1 node -e 'console.log(1)'",
		"LANG=C ls", "NODE_ENV=test ls", "X=1", "X=1; ls", "NODE_USE_ENV_PROXY=1; ls", "env ls", "export PATH",
	}
	no := []string{
		"X=1 ls", "FOO=bar node -e 'console.log(2)'", "NODE_USE_ENV_PROXY=1 X=1 ls", "NODE_USE_ENV_PROXY=0 ls",
		"NODE_USE_ENV_PROXY=true ls", "export NODE_USE_ENV_PROXY=1; ls", "env NODE_USE_ENV_PROXY=1 ls",
		"export X=1", "X=1 Y=2; ls", "timeout 5 env X=1 ls", "NODE_USE_ENV_PROXY=1 node x.js && X=2 ls",
		"LANG=C X=1 ls",
	}
	for _, c := range yes {
		if !AutoAllowVariables(c) {
			t.Errorf("AutoAllowVariables(%q) = false", c)
		}
	}
	for _, c := range no {
		if AutoAllowVariables(c) {
			t.Errorf("AutoAllowVariables(%q) = true", c)
		}
	}
}

// The sandbox auto-allow leaves a command that sets a variable to the
// usual checks, and accepts NODE_USE_ENV_PROXY=1 in front of one.
func TestSandboxAutoAllowAndVariables(t *testing.T) {
	call := SandboxCall{Sandboxed: true, AutoAllow: true}
	rs := defaultRules()
	for cmd, want := range map[string]Effect{
		"touch a.txt":                        Allow,
		"NODE_USE_ENV_PROXY=1 node build.js": Allow,
		"X=1 node build.js":                  Ask,
		"env X=1 node build.js":              Ask,
		"export X=1":                         Ask,
		"NODE_USE_ENV_PROXY=0 node build.js": Ask,
	} {
		qq := q(ModeDefault, "Bash", shellFx, cmd)
		v := adjustForSandbox(qq, rs, Evaluate(qq, rs), call)
		if v.Effect != want {
			t.Errorf("%q: %+v, want %s", cmd, v, want)
		}
		if want == Allow && (v.Source != SourceSandbox || v.Reason != sandboxAllowReason) {
			t.Errorf("%q: allowed by %+v", cmd, v)
		}
	}
}
