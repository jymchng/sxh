package application

import (
	"context"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// Sessions linked to pull requests (Claude Code's --from-pr): when a
// shell command of the session creates a pull request (`gh pr create`,
// whose output names the new pull request's URL), the session's
// metadata records it: pr_url, pr_number and pr_repository
// (owner/name). `sxh --from-pr <number|url>` resumes the session linked
// to that pull request. Feature "session_pr_links".
const (
	MetaPRURL        = "pr_url"
	MetaPRNumber     = "pr_number"
	MetaPRRepository = "pr_repository"
)

var prURLRe = regexp.MustCompile(`https://[A-Za-z0-9.-]+/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([0-9]+)`)

// prLinkHook records a pull request a shell command created.
func (s *Services) prLinkHook(ctx context.Context, call *agent.ToolCallInfo, res *tools.Result) {
	if call == nil || res == nil || res.IsError || !hasEffect(call.Definition, tools.EffectShell) {
		return
	}
	cmd := tools.ResourceOf(call.Definition, call.Input)
	if !strings.Contains(cmd, "gh pr create") && !strings.Contains(cmd, "gh pr new") {
		return
	}
	m := prURLRe.FindStringSubmatch(res.Output)
	if m == nil {
		return
	}
	merge := map[string]string{MetaPRURL: m[0], MetaPRNumber: m[2], MetaPRRepository: m[1]}
	sessionID := call.SessionID
	go func() {
		_, _ = s.askActor(context.WithoutCancel(ctx), sessionID, msgUpdateSession{Merge: merge})
	}()
}

func hasEffect(d tools.Definition, e tools.Effect) bool {
	for _, x := range d.Effects {
		if x == e {
			return true
		}
	}
	return false
}
