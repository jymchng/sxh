package application

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/workspace/facts"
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
	// NoticeOutputStyle carries the active output style's instructions
	// (Claude Code's output_style_instructions attachment), and
	// NoticeStyleReminder its per-call reminder (output_style).
	NoticeOutputStyle   = "output_style"
	NoticeStyleReminder = "output_style_reminder"
	// NoticeLanguage carries the language setting (language).
	NoticeLanguage = "language"
	// NoticeNestedMemory carries the instruction files a touched path
	// activated (nested_memory).
	NoticeNestedMemory = "nested_memory"
)

func (m *workspaceModule) notices() []agent.Notice {
	return []agent.Notice{
		{Kind: NoticeEnvironment, Order: agent.NoticeOrderEnvironment, Build: m.environmentNotice},
		{Kind: NoticeModel, Order: agent.NoticeOrderModel, Build: m.modelNotice},
		{Kind: NoticeOutputStyle, Order: agent.NoticeOrderOutputStyle, Build: m.outputStyleNotice},
		{Kind: NoticeLanguage, Order: agent.NoticeOrderLanguage, Build: m.languageNotice},
		{Kind: NoticeStyleReminder, Order: agent.NoticeOrderStyleReminder, Build: m.styleReminderNotice},
		{Kind: NoticeChangedFiles, Order: agent.NoticeOrderNestedMemory - 1, Build: m.changedFilesNotice},
		{Kind: NoticeNestedMemory, Order: agent.NoticeOrderNestedMemory, Build: m.nestedNotice},
		{Kind: NoticeDate, Order: agent.NoticeOrderDate, Build: m.dateNotice},
		{Kind: NoticeAutoMemory, Order: agent.NoticeOrderDate + 2, Build: m.autoMemoryNotice},
		{Kind: NoticeSlowCommand, Order: agent.NoticeOrderHookPrompt - 1, Build: m.slowCommandNotice},
		{Kind: NoticePastedContent, Order: agent.NoticeOrderHookPrompt - 1, Build: m.pastedContentNotice},
	}
}

// NoticePastedContent is Claude Code's pasted-content note (bundle qS):
// when the system prompt does not carry the <pasted_content> bullet (a
// replaced system prompt) and a prompt holds a tagged paste, the note is
// sent once as a reminder.
const NoticePastedContent = "pasted_content_note"

func (m *workspaceModule) pastedContentNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if announced != "" || info.TurnID == "" {
		return "", announced, nil
	}
	sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), info.SessionID)
	if err != nil || sess.Config[ConfigSystemPromptReplace] != "true" || strings.Contains(sess.Config[ConfigSystemPrompt], ccprompt.PastedContentNote) {
		return "", "", nil
	}
	tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), info.TurnID)
	if err != nil || !strings.Contains(tr.Input, strings.TrimSuffix(ccprompt.PasteOpen(ccprompt.PasteID(info.SessionID)), "\n")) {
		return "", "", nil
	}
	return ccprompt.PastedContentNote, "1", nil
}

// Claude Code 2.1.353's switches for the environment texts (not in its
// changelog; strings-2.1.351-2.1.353.md S353-09, live in -p): with
// CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO the "# Environment" block and the
// model line are not sent, with CLAUDE_CODE_DISABLE_CURRENT_DATE the
// date is not. Both are read from the session's environment.
const (
	envDisableEnvironmentInfo = "CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO"
	envDisableCurrentDate     = "CLAUDE_CODE_DISABLE_CURRENT_DATE"
)

// EnvNoTools is the last line of the environment of a session whose
// request has no tools (`--tools ""`; Claude Code 2.1.353, S353-03).
const EnvNoTools = "You have no tools that can run commands or read or write files. The only exception is a tool that your instructions describe together with the text to write to call it."

// envSwitch reports whether a switch of the session's environment is on.
func (m *workspaceModule) envSwitch(ctx context.Context, sessionID, name string) bool {
	return EnvTruthy(m.s.SessionEnvLookup(ctx, sessionID), name)
}

// modelNotice is the model line, unless the environment texts are off.
func (m *workspaceModule) modelNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if m.envSwitch(ctx, info.SessionID, envDisableEnvironmentInfo) {
		return "", announced, nil
	}
	text, state, err := modelNotice(ctx, info, announced)
	if text != "" && err == nil && m.s.repos != nil {
		// A Claude id typed in another case is called in lower case and
		// told as typed (Claude Code 2.1.358, live, parity run
		// oddcli/model-odd9: --model CLAUDE-OPUS-5-6 sends
		// claude-opus-5-6 and says "The exact model ID is
		// CLAUDE-OPUS-5-6").
		if sess, serr := m.s.SessionGet(ctx, info.SessionID); serr == nil {
			if _, typed := m.s.ModelSelection(sess); typed != info.Model && strings.EqualFold(strings.TrimSpace(typed), info.Model) {
				text = ccprompt.ModelNotice(strings.TrimSpace(typed))
			}
		}
	}
	return text, state, err
}

// dateNotice is the date notice, unless the date is off.
func (m *workspaceModule) dateNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if m.envSwitch(ctx, info.SessionID, envDisableCurrentDate) {
		return "", announced, nil
	}
	return dateNotice(ctx, info, announced)
}

// environmentNotice is Claude Code's "# Environment" attachment: the
// working directories, whether it is a git repository, the platform, the
// shell and the OS version.
func (m *workspaceModule) environmentNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if m.envSwitch(ctx, info.SessionID, envDisableEnvironmentInfo) {
		return "", announced, nil
	}
	var roots []string
	if r, err := m.s.WorkspaceRoots(ctx, info.SessionID); err == nil {
		roots = r.Roots
	}
	roots = withSettingsDirs(roots, m.s.settingsDirs(info.SessionID, info.WorkspacePath))
	sh := shellenv.Detect(m.s.cfg.Tools.Shell, os.Getenv("SHELL"))
	shell := sh.EnvironmentName(os.Getenv("SHELL"))
	cwd := info.WorkspacePath
	worktree := isGitWorktree(info.WorkspacePath)
	if m.s.repos != nil {
		if sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), info.SessionID); err == nil {
			cwd = SessionCwd(sess) // a `cd` of an earlier command
			// One a WorktreeCreate hook made counts, outside Git too
			// (live, zwt).
			worktree = worktree || worktreeSessionOf(sess) != nil || launchWorktreeOf(sess) != nil
			for _, d := range m.s.agentWorktrees(ctx, sess) {
				if !slices.Contains(roots, d) {
					roots = append(roots[:len(roots):len(roots)], d)
				}
			}
		}
	}
	repo := announcedRepo(announced, cwd, isGitRepo(info.WorkspacePath))
	body := environmentBody(worktree, repo, cwd, roots, shell)
	if len(m.s.sessionToolsDefinitions(ctx, info)) == 0 {
		body += "\n - " + EnvNoTools
	}
	if body == announced {
		return "", announced, nil
	}
	if delta, ok := environmentDelta(worktree, repo, cwd, shell, announced, roots); ok {
		return delta, body, nil
	}
	head := "# Environment"
	if announced != "" {
		head = "# Environment update"
	}
	return head + "\nYou have been invoked in the following environment: \n" + body, body, nil
}

// announcedRepo is whether the environment says the directory is a git
// repository: what was announced for cwd stays said while the session
// is in it. Claude Code 2.1.358 looks once (live,
// tests/parity/told/auto-worktree: after `git init` in the working
// directory the next request has no "# Environment update", and
// EnterWorktree still answers "not in a git repository").
func announcedRepo(announced, cwd string, now bool) bool {
	first, rest, _ := strings.Cut(announced, "\n")
	if old, ok := strings.CutPrefix(first, primaryDirLine); !ok || old != cwd {
		return now
	}
	switch {
	case strings.HasPrefix(rest, " - Is a git repository: true\n"), strings.Contains(rest, "\n - Is a git repository: true\n"):
		return true
	case strings.HasPrefix(rest, " - Is a git repository: false\n"), strings.Contains(rest, "\n - Is a git repository: false\n"):
		return false
	}
	return now
}

// environmentDelta is Claude Code's "# Environment update" when only the
// working directory (after a `cd`; 2.1.354, live in yfiles/bash) or the
// additional working directories (2.1.341) changed since the announced
// environment, or the session entered or left a worktree (2.1.354, live,
// zwt): what changed, not the whole environment again.
func environmentDelta(worktree, repo bool, cwd, shell, announced string, roots []string) (string, bool) {
	if announced == "" {
		return "", false
	}
	first, _, _ := strings.Cut(announced, "\n")
	oldCwd, ok := strings.CutPrefix(first, primaryDirLine)
	if !ok {
		return "", false
	}
	var old []string
	in := false
	for _, l := range strings.Split(announced, "\n") {
		switch {
		case l == " - Additional working directories:":
			in = true
		case in && strings.HasPrefix(l, "  - "):
			old = append(old, strings.TrimPrefix(l, "  - "))
		default:
			in = false
		}
	}
	wasWorktree := strings.Contains(announced, "\n - "+ccprompt.EnvWorktree+"\n")
	const repoLine = " - Is a git repository: "
	wasRepo := strings.Contains(announced, "\n"+repoLine+"true\n")
	if environmentBody(wasWorktree, wasRepo, oldCwd, old, shell) != strings.TrimSuffix(announced, "\n - "+EnvNoTools) {
		return "", false
	}
	lines := []string{"# Environment update"}
	if oldCwd != cwd {
		lines = append(lines, primaryDirLine+cwd+" (was "+oldCwd+")")
	}
	switch {
	case worktree && !wasWorktree:
		lines = append(lines, " - "+ccprompt.EnvWorktree, " - "+ccprompt.EnvGitStash)
	case wasWorktree && !worktree:
		lines = append(lines, " - "+ccprompt.EnvNoWorktree)
	}
	if repo != wasRepo {
		lines = append(lines, repoLine+boolText(repo))
	}
	list := func(head string, from, minus []string) {
		var out []string
		for _, r := range from {
			if !slices.Contains(minus, r) {
				out = append(out, "  - "+r)
			}
		}
		if len(out) > 0 {
			lines = append(append(lines, " - "+head), out...)
		}
	}
	list("Additional working directories added:", roots, old)
	list("Additional working directories removed:", old, roots)
	return strings.Join(lines, "\n"), len(lines) > 1
}

// EnvironmentText lists the environment as Claude Code does; shell is
// the "Shell:" value (shellenv.Shell.EnvironmentName).
func EnvironmentText(workspace string, extraRoots []string, shell string) string {
	return environmentText(workspace, workspace, extraRoots, shell)
}

const primaryDirLine = " - Primary working directory: "

// environmentText is EnvironmentText of a session whose commands start
// in cwd.
func environmentText(workspace, cwd string, extraRoots []string, shell string) string {
	return environmentBody(isGitWorktree(workspace), isGitRepo(workspace), cwd, extraRoots, shell)
}

func environmentBody(worktree, repo bool, cwd string, extraRoots []string, shell string) string {
	lines := []string{primaryDirLine + cwd}
	if worktree {
		lines = append(lines, " - "+ccprompt.EnvWorktree, " - "+ccprompt.EnvGitStash)
	}
	lines = append(lines, " - Is a git repository: "+boolText(repo))
	if len(extraRoots) > 0 {
		lines = append(lines, " - Additional working directories:")
		for _, r := range extraRoots {
			lines = append(lines, "  - "+r)
		}
	}
	lines = append(lines, " - Platform: "+runtime.GOOS)
	if shell != "" {
		lines = append(lines, " - Shell: "+shell)
	}
	if v := osVersion(); v != "" {
		lines = append(lines, " - OS Version: "+v)
	}
	lines = append(lines, " - "+ccprompt.EnvUntrustedDownloads, " - "+ccprompt.EnvCurl)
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
		if _, err := facts.Cached.Stat(filepath.Join(d, ".git")); err == nil { // PERF-DMN-15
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

// isGitWorktree reports whether dir is in a linked git worktree (its
// .git is a file pointing at the main repository's worktrees).
func isGitWorktree(dir string) bool {
	for d := dir; d != ""; {
		if fi, err := facts.Cached.Stat(filepath.Join(d, ".git")); err == nil { // PERF-DMN-15
			if fi.IsDir() {
				return false
			}
			b, err := facts.Cached.ReadFile(filepath.Join(d, ".git"))
			return err == nil && strings.Contains(string(b), "/worktrees/")
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return false
}

// outputStyleNotice announces the active output style's instructions,
// and the reset to the default when a style is dropped.
func (m *workspaceModule) outputStyleNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if sess, err := m.s.SessionGet(ctx, info.SessionID); err != nil || sess.Kind == session.KindSubagent {
		return "", announced, nil // the main conversation's (2.1.354, live, zpr_zpagent)
	}
	style, ok := m.s.activeOutputStyle(ctx, info.SessionID)
	state := ""
	if ok && strings.TrimSpace(style.Prompt) != "" {
		state = style.Name + "\x00" + style.Prompt
	}
	if state == announced {
		return "", announced, nil
	}
	if state == "" {
		return ccprompt.OutputStyleReset, "", nil
	}
	return ccprompt.OutputStyle(style.Name, style.Prompt), state, nil
}

// styleReminderNotice is Claude Code's output style reminder, on every
// model call while a style is active (captured 138, 139).
func (m *workspaceModule) styleReminderNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	style, ok := m.s.activeOutputStyle(ctx, info.SessionID)
	if !ok || strings.TrimSpace(style.Prompt) == "" {
		return "", announced, nil
	}
	state := fmt.Sprintf("%s#%d", info.TurnID, info.Iteration)
	if state == announced || !m.remindsOfStyle(ctx, info) {
		return "", announced, nil
	}
	text := style.TurnReminder
	if style.WaitingReminder != "" && m.s.waitsForShell(ctx, info.SessionID) {
		text = style.WaitingReminder
	}
	return ccprompt.OutputStyleReminder(style.Name, text), state, nil
}

// remindsOfStyle is false in a subagent, and in the first request of a
// turn a task notification started in a terminal session (2.1.354,
// live, zpr; -p has it there).
func (m *workspaceModule) remindsOfStyle(ctx context.Context, info agent.TurnInfo) bool {
	if sess, err := m.s.SessionGet(ctx, info.SessionID); err != nil || sess.Kind == session.KindSubagent {
		return false
	}
	if info.Iteration > 1 {
		return true
	}
	if _, unattended := m.s.unattendedRoot(ctx, info.SessionID); unattended {
		return true
	}
	tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), info.TurnID)
	return err != nil || tr.Metadata[turn.MetaSource] == SourceUser || !isTaskNotice(tr)
}

// waitsForShell reports whether a background command or a monitor of
// the session runs. Background agents do not count (2.1.354, live, zpr).
func (s *Services) waitsForShell(ctx context.Context, sessionID string) bool {
	pm, ok := s.Module(ProcsModuleName).(*ProcsModule)
	if !ok || pm.Manager() == nil {
		return false
	}
	if list, err := pm.Manager().List(ctx, sessionID); err == nil {
		for _, p := range list {
			if p.Status == procs.StatusRunning {
				return true
			}
		}
	}
	mons, err := pm.Manager().ListMonitors(ctx, sessionID)
	return err == nil && slices.ContainsFunc(mons, func(mo *procs.Monitor) bool { return mo.State == procs.MonitorActive })
}

// languageNotice announces the language setting, and its clearing.
func (m *workspaceModule) languageNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	lang := ""
	if sess, err := m.s.SessionGet(ctx, info.SessionID); err == nil {
		if snap := m.s.sessionSettings(ctx, sess.ID, sess.WorkspacePath); snap != nil {
			lang = snap.Language()
		}
	}
	if lang == announced {
		return "", announced, nil
	}
	if lang == "" {
		return ccprompt.LanguageCleared, "", nil
	}
	return ccprompt.Language(lang), lang, nil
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
	return ccprompt.ModelNotice(info.Model), info.Model, nil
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

// settingsDirs are permissions.additionalDirectories of the session's
// settings, as absolute paths (nil without the settings module).
func (s *Services) settingsDirs(sessionID, workspacePath string) []string {
	if m := s.settingsMod(); m != nil && sessionID != "" && workspacePath != "" {
		return m.dirs(sessionID, workspacePath)
	}
	return nil
}

// withSettingsDirs is roots with the directories of the settings'
// permissions.additionalDirectories that exist and are not listed yet:
// Claude Code 2.1.358 names them under "Additional working directories"
// as it names those of --add-dir (live, parity run oddsettings/add-dirs:
// ["/tmp", "/nonexistent/x"] lists /tmp alone).
func withSettingsDirs(roots, dirs []string) []string {
	for _, d := range dirs {
		if st, err := os.Stat(d); err != nil || !st.IsDir() || slices.Contains(roots, d) {
			continue
		}
		roots = append(roots[:len(roots):len(roots)], d)
	}
	return roots
}
