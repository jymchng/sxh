package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/app"
)

// The exit line repeats the launch flags as Claude Code 2.1.358 does
// (live: `claude --permission-mode default --resume <id>`): as written,
// in order, without the prompt; a flag whose value would need quoting is
// left out whole, and so are the session's own flags and (sxh only) the
// system prompt texts.
func TestExitLineRepeatsLaunchFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--permission-mode", "default"}, "--permission-mode default "},
		{[]string{"--model", "sonnet", "--effort", "high", "--verbose", "--name", "x"}, "--model sonnet --effort high --verbose "},
		{[]string{"hello there", "--model=sonnet"}, "--model=sonnet "},
		{[]string{"--model", "sonnet", "--model", "haiku"}, "--model sonnet --model haiku "},
		{[]string{"-d", "api"}, "-d api "},
		{[]string{"--allowedTools", "Read", "Write"}, "--allowedTools Read Write "},
		{[]string{"--allowedTools", "Bash(git *)", "Read", "--verbose"}, "--verbose "},
		{[]string{"--settings", `{"env":{"TOKEN":"s3cret"}}`}, ""},
		{[]string{"--settings", "/tmp/s.json"}, "--settings /tmp/s.json "},
		{[]string{"--mcp-config", `{"mcpServers":{}}`}, ""},
		{[]string{"--setting-sources", "user,project"}, ""},
		{[]string{"--setting-sources", "user"}, "--setting-sources user "},
		{[]string{"--append-system-prompt", "simple"}, ""},
		{[]string{"--system-prompt", "be-short"}, ""},
		{[]string{"--model", "a;rm -rf x"}, ""},
		{[]string{"--model", "$(id)"}, ""},
		{[]string{"--model", "a`id`"}, ""},
		{[]string{"--model", "a b"}, ""},
		{[]string{"--model", "a'b"}, ""},
		{[]string{"--model", "~a"}, ""},
		{[]string{"--model", "é"}, ""},
		{[]string{"--model", ""}, ""},
		{[]string{"--session-id", "3f0c1a52-7a0e-4a44-9d0c-0c8a3f6f2b11"}, ""},
		{[]string{"-n", "two words", "--fork-session", "-c", "-w", "feat"}, ""},
		{[]string{"--dangerously-skip-permissions"}, "--dangerously-skip-permissions "},
	} {
		p, err := rootCommand().Parse(tc.args)
		if err != nil {
			t.Fatalf("%q: %v", tc.args, err)
		}
		if got := resumeFlags(p); got != tc.want {
			t.Errorf("%q: got %q want %q", tc.args, got, tc.want)
		}
	}

	p, err := rootCommand().Parse([]string{"--permission-mode", "default", "--name", "x"})
	if err != nil {
		t.Fatal(err)
	}
	defer func(v string) { launchResumeFlags = v }(launchResumeFlags)
	launchResumeFlags = resumeFlags(p)
	var b bytes.Buffer
	printExitLine(&b, app.ExitInfo{SessionID: "ses-1"})
	if !strings.Contains(b.String(), "\nsxh --permission-mode default --resume ses-1\n") {
		t.Fatalf("exit line %q", b.String())
	}
}
