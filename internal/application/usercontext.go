package application

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Claude Code's user context besides the instruction files (bundle f2r,
// tJt, gJt): the git status read when the conversation starts and the
// attribution reminder, at the start of the first user message.

// gitStatusCache keeps each session's git status: Claude Code reads it
// once, at the start of the conversation.
var gitStatusCache sync.Map // session id -> string ("" = not a repository)

// gitStatusContext is the session context block with the git status.
func (m *workspaceModule) gitStatusContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	if info.WorkspacePath == "" {
		return "", nil
	}
	v, ok := gitStatusCache.Load(info.SessionID)
	if !ok {
		v, _ = gitStatusCache.LoadOrStore(info.SessionID, readGitStatus(ctx, info.WorkspacePath))
	}
	text, _ := v.(string)
	if text == "" {
		return "", nil
	}
	return ccprompt.Reminder(ccprompt.SessionContext(text)), nil
}

// readGitStatus runs the git commands Claude Code runs ("" outside a
// repository).
func readGitStatus(ctx context.Context, dir string) string {
	if !isGitRepo(dir) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	git := func(args ...string) (string, bool) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		return string(out), err == nil
	}
	branch, ok := git("rev-parse", "--abbrev-ref", "HEAD")
	if !ok {
		return ""
	}
	g := ccprompt.GitStatus{Branch: strings.TrimSpace(branch), MainBranch: "main", ShellTool: "Bash"}
	if ref, ok := git("symbolic-ref", "--short", "refs/remotes/origin/HEAD"); ok {
		if b := strings.TrimPrefix(strings.TrimSpace(ref), "origin/"); b != "" {
			g.MainBranch = b
		}
	}
	if st, ok := git("-c", "color.status=false", "--no-optional-locks", "status", "--short"); ok {
		g.Status = strings.TrimRight(st, " \t\r\n")
	} else {
		g.Status = "(unavailable)"
	}
	log, _ := git("--no-optional-locks", "log", "--no-color", "--oneline", "-n", "5")
	g.Commits = strings.TrimSpace(log)
	user, _ := git("config", "user.name")
	g.User = strings.TrimSpace(user)
	return g.Text()
}

// attributionContext is the attribution reminder of a main
// conversation, from the settings attribution and includeCoAuthoredBy.
func (m *workspaceModule) attributionContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	s := m.s
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), info.SessionID)
	if err != nil || sess.ParentSessionID != "" {
		return "", nil
	}
	commit, pr := ccprompt.DefaultAttribution(ccprompt.AttributionName(info.Model))
	if snap := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath); snap != nil {
		if v, ok := snap.Lookup("attribution"); ok {
			switch a := v.(type) {
			case bool:
				if !a {
					commit, pr = "", ""
				}
			case map[string]any:
				if c, ok := a["commit"].(string); ok {
					commit = c
				}
				if p, ok := a["pr"].(string); ok {
					pr = p
				}
			}
		} else if on, set := snap.Bool("includeCoAuthoredBy"); set && !on {
			commit, pr = "", ""
		}
	}
	return ccprompt.Reminder(ccprompt.Attribution(commit, pr)) + "\n", nil
}
