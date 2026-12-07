package application

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Mid-conversation notices (agent.Notice): what Claude Code 2.1.337
// tells its model about the session in system messages inside the
// conversation rather than in the system prompt, so that the system
// prompt is the same from session to session
// (docs/cc-parity/prompt-caching.md): the environment, the model and
// the date. Each is announced once, after the user message that starts
// the conversation (and again after a compaction), and again where it
// changes.

// Notice kinds of the workspace module.
const (
	NoticeEnvironment = "environment"
	NoticeModel       = "model"
	NoticeDate        = "date"
)

func (m *workspaceModule) notices() []agent.Notice {
	return []agent.Notice{
		{Kind: NoticeEnvironment, Order: agent.NoticeOrderEnvironment, Build: m.environmentNotice},
		{Kind: NoticeModel, Order: agent.NoticeOrderModel, Build: modelNotice},
		{Kind: NoticeDate, Order: agent.NoticeOrderDate, Build: dateNotice},
	}
}

// environmentNotice is Claude Code's "# Environment" attachment: the
// working directories, whether it is a git repository, the platform, the
// shell and the OS version.
func (m *workspaceModule) environmentNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	var roots []string
	if r, err := m.s.WorkspaceRoots(ctx, info.SessionID); err == nil {
		roots = r.Roots
	}
	body := EnvironmentText(info.WorkspacePath, roots)
	if body == announced {
		return "", announced, nil
	}
	head := "# Environment"
	if announced != "" {
		head = "# Environment update"
	}
	return head + "\nYou have been invoked in the following environment: \n" + body, body, nil
}

// EnvironmentText lists the environment as Claude Code does.
func EnvironmentText(workspace string, extraRoots []string) string {
	lines := []string{
		" - Primary working directory: " + workspace,
		" - Is a git repository: " + boolText(isGitRepo(workspace)),
	}
	if len(extraRoots) > 0 {
		lines = append(lines, " - Additional working directories:")
		for _, r := range extraRoots {
			lines = append(lines, "  - "+r)
		}
	}
	lines = append(lines, " - Platform: "+runtime.GOOS)
	if sh := filepath.Base(os.Getenv("SHELL")); sh != "" && sh != "." && sh != "/" {
		lines = append(lines, " - Shell: "+sh)
	}
	if v := osVersion(); v != "" {
		lines = append(lines, " - OS Version: "+v)
	}
	return strings.Join(lines, "\n")
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// isGitRepo reports whether dir is inside a git work tree.
func isGitRepo(dir string) bool {
	for d := dir; d != ""; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return false
}

var osVersion = sync.OnceValue(func() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	out, err := exec.Command("uname", "-sr").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
})

// modelNotice is Claude Code's model line.
func modelNotice(_ context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if info.Model == "" || info.Model == announced {
		return "", announced, nil
	}
	return "You are powered by the model " + info.Model + ".", info.Model, nil
}

// noticeNow is the clock of the date notice (tests replace it).
var noticeNow = time.Now

// dateNotice is Claude Code's date attachment, and its date_change
// notice when the day changes.
func dateNotice(_ context.Context, _ agent.TurnInfo, announced string) (string, string, error) {
	date := noticeNow().Format("2006-01-02")
	switch announced {
	case date:
		return "", announced, nil
	case "":
		return "Today's date is " + date + ".", date, nil
	}
	return "The date has changed. Today's date is now " + date + ". No need to announce the new date — the user's own clock shows it.", date, nil
}
