package application

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Claude Code's user context besides the instruction files (bundle f2r,
// tJt): the git status read when the conversation starts, at the start
// of the first user message. Claude Code's attribution reminder (gJt) is
// left out: sxh adds no attribution lines to commits or pull requests
// (owner decision, 2026-12-08).

// gitStatusCache keeps each session's git status: Claude Code reads it
// once, at the start of the conversation.
var gitStatusCache sync.Map // session id -> string ("" = not a repository)

// gitStatusContext is the session context block with the git status.
func (m *workspaceModule) gitStatusContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	if info.WorkspacePath == "" {
		return "", nil
	}
	// A system prompt that replaces the default one (--system-prompt, the
	// main-thread agent's) also drops the git status snapshot in -p; an
	// interactive session keeps it (Claude Code 2.1.354, live, zsys).
	if m.s != nil && m.s.repos != nil {
		if sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), info.SessionID); err == nil {
			if sess.Config[ConfigEntrypoint] == EntrypointHeadless {
				if _, agentPrompt := m.s.withMainAgent(sess); agentPrompt != "" || sess.Config[ConfigSystemPromptReplace] == "true" {
					return "", nil
				}
			}
			if m.s.noGitInstructions(ctx, info) {
				return "", nil
			}
			// Claude Code's Explore and Plan agents start without the
			// git status (its subagent documentation).
			if t := sess.Metadata["subagent_type"]; sess.Kind == session.KindSubagent && (t == agents.Explore || t == agents.Plan) {
				return "", nil
			}
		}
	}
	// Simple mode (CLAUDE_CODE_SIMPLE, --bare) sends no git status
	// (live, Claude Code 2.1.341).
	if m.s != nil && m.s.repos != nil && m.s.simpleMode(ctx, info.SessionID) {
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
		// A repository without commits: the branch HEAD names, and an
		// empty list of commits (Claude Code 2.1.354, live).
		if branch, ok = git("symbolic-ref", "--short", "HEAD"); !ok {
			return ""
		}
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
