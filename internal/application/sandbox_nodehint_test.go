package application

import "testing"

// D352-53 (Claude Code 2.1.353, live): the outputs that get the Node
// proxy note in the sandbox, and those that do not.
func TestNodeProxyHint(t *testing.T) {
	yes := []string{
		"Error: getaddrinfo ENOTFOUND allowed.invalid\n",
		"Error: getaddrinfo EAI_AGAIN allowed.invalid",
		"TypeError: fetch failed",
		"x ENOTFOUND y",
		"Error: connect EPERM 93.184.216.34:443",
		"connect ENETUNREACH 10.0.0.1",
		`Error: "fetch failed"`,
		"curl: (7) CONNECT tunnel failed, response 403\nTypeError: fetch failed\n",
	}
	no := []string{
		"", "curl: (6) Could not resolve host: allowed.invalid", "ENOTFOUNDX", "line1\nENOTFOUND",
		"connect EPERM 127.0.0.1:80", "connect EPERM 0.0.0.0:1", "connect EPERM ::1:80",
		"fetch failed", "my fetch failed", "a: fetch failedx",
		// The output names the variable or the flag already.
		"Error: getaddrinfo ENOTFOUND h\nNODE_USE_ENV_PROXY", "TypeError: fetch failed\n--use-env-proxy",
	}
	for _, out := range yes {
		if got := nodeProxyHint("node x.js", out, false); got != SandboxNodeProxyHint {
			t.Errorf("%q: no note", out)
		}
		if got := nodeProxyHint("node x.js", out, true); got != "\n"+SandboxNodeProxyHint {
			t.Errorf("%q: failed command's note = %q", out, got)
		}
	}
	for _, out := range no {
		if got := nodeProxyHint("node x.js", out, true); got != "" {
			t.Errorf("%q: note %q", out, got)
		}
	}
	// The retry itself is not told to retry.
	if got := nodeProxyHint("NODE_USE_ENV_PROXY=1 node x.js", "TypeError: fetch failed", true); got != "" {
		t.Errorf("command with the variable: %q", got)
	}
	if got := nodeProxyHint("node --use-env-proxy x.js", "TypeError: fetch failed", true); got != "" {
		t.Errorf("command with the flag: %q", got)
	}
	const want = "If a Node.js program in this sandbox hit that network error: Node's built-in fetch, http and https skip the sandbox's proxy by default, so they cannot reach even allowed hosts. If the output shows that earlier steps took effect (a commit, a version bump, a database write), rerunning the command would do them twice: read the script first and repeat only the failed step. Otherwise, if the request is needed, rerun it in the sandbox with NODE_USE_ENV_PROXY=1 in front of the program (needs Node 22.21+ or 24.5+). Do not retry a host that the sandbox or the user refused. Leave the variable off other commands: it does not help database clients, and it can misroute requests to local servers."
	if SandboxNodeProxyHint != want {
		t.Error(SandboxNodeProxyHint)
	}
}
