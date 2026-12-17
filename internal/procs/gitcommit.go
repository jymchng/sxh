package procs

import (
	"errors"
	"regexp"
)

// gitCommitOrPush matches a git commit or push anywhere in a command,
// after git's own options (-C dir, -c key=value, --no-pager, ...).
var gitCommitOrPush = regexp.MustCompile(`(?:^|[\s;&|(` + "`" + `])git(?:\s+(?:-[Cc]\s+\S+|--?[A-Za-z][\w-]*(?:=\S+)?))*\s+(?:commit|push)(?:$|[\s;&|)` + "`" + `])`)

// CommitsOrPushes reports a command that runs git commit or git push.
func CommitsOrPushes(command string) bool { return gitCommitOrPush.MatchString(command) }

// ErrKeepsForeground: a commit or push is not moved to the background
// for an agent's message or report (Claude Code 2.1.348: "Fixed a slow
// commit or push being moved to the background when a subagent reported
// back, where a failing commit hook could erase Claude's next edits").
var ErrKeepsForeground = errors.New("a git commit or push stays in the foreground")

// forAgent reports a move made for another agent's message or report.
func forAgent(via string) bool { return via == ViaAgentMessage || via == ViaAgentReport }
