package permissions

import (
	"strings"
	"testing"
)

// TestStripWrappersAsClaudeCode covers the wrapper set of Claude Code
// 2.1.339 (timeout, time, nice, nohup, stdbuf, command, builtin, noglob,
// xargs) in the option forms its wrapper patterns accept.
func TestStripWrappersAsClaudeCode(t *testing.T) {
	cases := map[string]string{
		"timeout 5 ls -l":                              "ls -l",
		"timeout --foreground -k 1 -s KILL 5s ls":      "ls",
		"timeout --signal=TERM --kill-after 2 1.5m ls": "ls",
		"timeout -sKILL -- 5 ls":                       "ls",
		"timeout --bogus 5 ls":                         "timeout --bogus 5 ls",
		"timeout ls":                                   "timeout ls",
		"time ls":                                      "ls",
		"time -- ls":                                   "ls",
		"nohup -- ls":                                  "ls",
		"nice ls":                                      "ls",
		"nice -n 3 ls":                                 "ls",
		"nice -n -5 ls":                                "ls",
		"nice -10 -- ls":                               "ls",
		"stdbuf -oL ls":                                "ls",
		"stdbuf -i0 -o0 -eL -- grep x":                 "grep x",
		"stdbuf ls":                                    "stdbuf ls",
		"stdbuf --output=L ls":                         "stdbuf --output=L ls",
		"command ls":                                   "ls",
		"command -p -- ls":                             "ls",
		"command -pp ls":                               "ls",
		"command -v ls":                                "command -v ls",
		"builtin echo hi":                              "echo hi",
		"builtin -- echo hi":                           "echo hi",
		"builtin -p":                                   "builtin -p",
		"noglob ls *":                                  "ls *",
		"noglob -x":                                    "noglob -x",
		"xargs grep foo":                               "grep foo",
		"xargs -0 -n 1 -I {} cat {}":                   "cat {}",
		"xargs -0rt -P4 -d , wc -l":                    "wc -l",
		"xargs -n x cat":                               "xargs -n x cat",
		"xargs -i cat":                                 "xargs -i cat",
		"xargs --max-args=1 cat":                       "xargs --max-args=1 cat",
		"xargs -0":                                     "xargs -0",
		"nohup timeout 3 stdbuf -oL command xargs rm -rf": "rm -rf",
	}
	for in, want := range cases {
		if got := strings.Join(stripWrappers(strings.Fields(in)), " "); got != want {
			t.Errorf("stripWrappers(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestWrappedCommandsMatchRules: a deny rule on the wrapped command still
// applies, and a read-only command behind a wrapper needs no prompt.
func TestWrappedCommandsMatchRules(t *testing.T) {
	for _, cmd := range []string{"timeout 5 cat a", "command ls", "builtin pwd", "noglob ls", "find . -name x | xargs cat"} {
		if !ReadOnlyShellCommand(cmd) {
			t.Errorf("%q should be read-only", cmd)
		}
	}
	for _, cmd := range []string{"find . | xargs rm", "stdbuf -oL rm a", "command rm a", "stdbuf -oL cat a"} {
		if ReadOnlyShellCommand(cmd) {
			t.Errorf("%q must not be read-only", cmd)
		}
	}
}
