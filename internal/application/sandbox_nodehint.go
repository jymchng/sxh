package application

import (
	"regexp"
	"strings"
)

// SandboxNodeProxyHint is what the model reads below the output of a
// sandboxed command that shows Node's network error (Claude Code
// 2.1.352, D352-53; live on 2.1.353, Linux): Node's built-in fetch,
// http and https do not use the sandbox's proxy unless
// NODE_USE_ENV_PROXY=1 is set, which the sandbox auto-allow accepts in
// front of a command (permissions.AutoAllowVariables).
const SandboxNodeProxyHint = "If a Node.js program in this sandbox hit that network error: Node's built-in fetch, http and https skip the sandbox's proxy by default, so they cannot reach even allowed hosts. If the output shows that earlier steps took effect (a commit, a version bump, a database write), rerunning the command would do them twice: read the script first and repeat only the failed step. Otherwise, if the request is needed, rerun it in the sandbox with NODE_USE_ENV_PROXY=1 in front of the program (needs Node 22.21+ or 24.5+). Do not retry a host that the sandbox or the user refused. Leave the variable off other commands: it does not help database clients, and it can misroute requests to local servers."

// The signs of Node's network error in a command's output, as Claude
// Code 2.1.353 reads them (bundle regular expressions
// `(^| )(ENOTFOUND|EAI_AGAIN)( |$)|connect (ENETUNREACH|EPERM) (?!127\.|0\.)\d`
// and `(^|: "?)fetch failed\b`, checked live: "x ENOTFOUND y",
// "connect ENETUNREACH 10.0.0.1", "TypeError: fetch failed" and
// `Error: "fetch failed"` get the note; "ENOTFOUNDX", an ENOTFOUND that
// starts a later line, "connect EPERM 127.0.0.1:80", "connect EPERM
// 0.0.0.0:1", "connect EPERM ::1:80", a bare "fetch failed" and "my
// fetch failed" do not).
var (
	nodeLookupRe  = regexp.MustCompile(`(^| )(ENOTFOUND|EAI_AGAIN)( |$)`)
	nodeConnectRe = regexp.MustCompile(`connect (?:ENETUNREACH|EPERM) (\d\S*)`)
	nodeFetchRe   = regexp.MustCompile(`: "?fetch failed\b`)
)

// nodeNetworkError reports whether a command's output shows Node's
// network error.
func nodeNetworkError(output string) bool {
	output = strings.TrimRight(output, "\n")
	if nodeLookupRe.MatchString(output) || nodeFetchRe.MatchString(output) {
		return true
	}
	for _, m := range nodeConnectRe.FindAllStringSubmatch(output, -1) {
		// Not this machine: a local server is not behind the proxy.
		if !strings.HasPrefix(m[1], "127.") && !strings.HasPrefix(m[1], "0.") {
			return true
		}
	}
	return false
}

// nodeProxyHint returns the note of a sandboxed command's output that
// shows Node's network error ("" otherwise). Nothing is said when the
// command or its output names NODE_USE_ENV_PROXY or --use-env-proxy
// already (the retry the note asks for). A failed command's note
// follows a blank line, as in Claude Code's result ("Exit code 1\n
// <output>\n\n<note>"; a command that succeeded: "<output>\n<note>").
func nodeProxyHint(command, output string, failed bool) string {
	for _, s := range []string{command, output} {
		if strings.Contains(s, "NODE_USE_ENV_PROXY") || strings.Contains(s, "--use-env-proxy") {
			return ""
		}
	}
	if !nodeNetworkError(output) {
		return ""
	}
	if failed {
		return "\n" + SandboxNodeProxyHint
	}
	return SandboxNodeProxyHint
}
