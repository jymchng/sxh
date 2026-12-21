package permissions

import "strings"

// Sandbox auto-allow and variables (Claude Code 2.1.351 to 2.1.353,
// live 2026-12-20, -p with sandbox.autoAllowBashIfSandboxed):
//
//   - a command with a variable set in front of it (`X=1 ls`,
//     `FOO=bar node x.js`), or set through export, declare, typeset,
//     readonly, local or env (`export X=1`, `env X=1 ls`), is not
//     auto-allowed: it is checked like a command outside the sandbox
//     ("This command requires approval");
//   - the variables Claude Code holds harmless do not count (`LANG=C
//     ls`, `NODE_ENV=test ls` run);
//   - since 2.1.352 neither does `NODE_USE_ENV_PROXY=1`, alone in front
//     of a command (D352-53: what the sandbox's Node note tells the
//     model to retry with); `NODE_USE_ENV_PROXY=0 ls`,
//     `NODE_USE_ENV_PROXY=true ls`, `NODE_USE_ENV_PROXY=1 X=1 ls`,
//     `env NODE_USE_ENV_PROXY=1 ls` and `export NODE_USE_ENV_PROXY=1`
//     still ask;
//   - one assignment that is a command of its own (`X=1`, `X=1; ls`)
//     runs; several (`X=1 Y=2; ls`) ask.

// safeEnvVars are the variables Claude Code strips from the front of a
// command before it matches rules (its safe environment variables).
var safeEnvVars = map[string]bool{
	"GOEXPERIMENT": true, "GOOS": true, "GOARCH": true, "CGO_ENABLED": true, "GO111MODULE": true,
	"RUST_BACKTRACE": true, "RUST_LOG": true, "NODE_ENV": true,
	"PYTHONUNBUFFERED": true, "PYTHONDONTWRITEBYTECODE": true, "PYTEST_DISABLE_PLUGIN_AUTOLOAD": true, "PYTEST_DEBUG": true,
	"ANTHROPIC_API_KEY": true,
	"LANG":              true, "LANGUAGE": true, "LC_ALL": true, "LC_CTYPE": true, "LC_TIME": true, "CHARSET": true,
	"TERM": true, "COLORTERM": true, "NO_COLOR": true, "FORCE_COLOR": true, "TZ": true,
	"LS_COLORS": true, "LSCOLORS": true, "GREP_COLOR": true, "GREP_COLORS": true, "GCC_COLORS": true,
	"TIME_STYLE": true, "BLOCK_SIZE": true, "BLOCKSIZE": true,
}

// nodeProxyAssignment is the one assignment the sandbox auto-allow
// accepts in front of a command besides the safe variables.
const nodeProxyAssignment = "NODE_USE_ENV_PROXY=1"

// AutoAllowVariables reports whether the variables a shell command sets
// leave it to the sandbox auto-allow (see above). A command that sets
// none does.
func AutoAllowVariables(cmd string) bool {
	for _, seg := range parseShell(cmd).Segments {
		n := 0
		for n < len(seg) && envAssignRe.MatchString(seg[n]) {
			n++
		}
		assigns, rest := seg[:n], seg[n:]
		if len(rest) == 0 {
			// Assignments that are a command of their own.
			if len(assigns) > 1 {
				return false
			}
			continue
		}
		unsafe := 0
		for _, a := range assigns {
			name, _, _ := strings.Cut(a, "=")
			if !safeEnvVars[strings.TrimSuffix(name, "+")] {
				unsafe++
			}
		}
		if unsafe > 0 && !(len(assigns) == 1 && assigns[0] == nodeProxyAssignment) {
			return false
		}
		argv := stripWrappers(rest)
		if len(argv) == 0 {
			continue
		}
		switch argv[0] {
		case "export", "declare", "typeset", "readonly", "local", "env", "setenv":
			for _, a := range argv[1:] {
				if envAssignRe.MatchString(a) {
					return false
				}
			}
		}
	}
	return true
}
