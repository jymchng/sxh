package application

import (
	"context"
	"errors"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// The permission settings of Claude Code 2.1.337 that the permissions
// service applies (internal/permissions: outside_writes.go, noprompt.go,
// managedonly.go):
//
//   - permissions.blockWritesOutsideWorkingDirectories (any scope; true
//     wins): the file tools refuse writes outside the working
//     directories and to settings files, and the worktree tools are not
//     offered;
//   - permissions.denyInsteadOfPrompting (user, flag and managed
//     settings; true wins): a call that would prompt is denied at once,
//     and the question and plan-mode tools are not offered;
//   - allowManagedPermissionRulesOnly (managed settings): only managed
//     settings add allow rules.
const (
	KeyBlockOutsideWrites   = "permissions.blockWritesOutsideWorkingDirectories"
	KeyDenyInsteadOfPrompt  = "permissions.denyInsteadOfPrompting"
	KeyManagedRulesOnlyPerm = "allowManagedPermissionRulesOnly"
	// KeyWebFetchSkipAsk (managed settings, Claude Code 2.1.345): a
	// WebFetch(domain:…) allow rule answers before the ask rules.
	KeyWebFetchSkipAsk = "permissions.webFetchAllowRulesSkipAsk"
)

// permissionSettings fills the settings view's switches from a session's
// merged settings.
func permissionSettings(snap *settings.Snapshot, v *permissions.SettingsView) {
	if on, _ := snap.Bool(KeyManagedRulesOnlyPerm); on {
		v.ManagedRulesOnly = true
	}
	if e := snap.Entry(KeyWebFetchSkipAsk); e != nil {
		if on, _ := e.ByScope[settings.ScopeManaged].(bool); on {
			v.WebFetchAllowSkipAsk = true
		}
	}
	if snap.AnyBool(KeyDenyInsteadOfPrompt, true) {
		v.DenyInsteadOfPrompting = true
		// Only the flag settings say so: a print-mode client's own, or
		// the user's --settings (denySource tells them apart).
		v.DenyByPrintMode = true
		for sc, val := range snap.Entry(KeyDenyInsteadOfPrompt).ByScope {
			if on, _ := val.(bool); on && sc != settings.ScopeFlag {
				v.DenyByPrintMode = false
			}
		}
	}
	if e := snap.Entry(KeyBlockOutsideWrites); e != nil && e.Set {
		for _, sc := range append(append([]settings.Scope(nil), settings.Precedence...), settings.ScopeSystem) {
			if b, ok := e.ByScope[sc].(bool); ok && b {
				v.BlockOutsideWrites, v.BlockWritesSource = true, string(sc)
				break
			}
		}
	}
}

// wirePermissionSettings installs the session paths, the
// PermissionRequest hooks runner, the turn stopper and the tool filter
// of these settings.
func (s *Services) wirePermissionSettings() {
	s.perms.SetSessionPaths(s.permissionSessionPaths)
	s.perms.SetPromptHooks(func(ctx context.Context, req tools.CheckRequest) (bool, bool, string) {
		h := s.PermissionRequestHooks()
		if h == nil || req.SessionID == "" {
			return false, false, ""
		}
		return h.RunPermissionRequest(ctx, req.SessionID, req.TurnID, req.Tool, req.Input)
	})
	s.perms.SetStopTurn(func(sessionID, turnID string) {
		// The turn is the caller's: stop it from another goroutine.
		go func() {
			if _, err := s.TurnCancel(context.Background(), sessionID, turnID); err != nil && s.log != nil {
				s.log.Warn("permissions: could not end the turn after a run of refusals under permissions.denyInsteadOfPrompting",
					"session_id", sessionID, "turn_id", turnID, "error", err)
			}
		}()
		if s.log != nil {
			s.log.Warn("permissions: calls in a row refused under permissions.denyInsteadOfPrompting, ending the turn",
				"session_id", sessionID, "turn_id", turnID, "refused", permissions.MaxRefusedStreak)
		}
	})
	s.AddHooks(&agent.Hooks{ToolFilters: []agent.ToolFilter{s.filterPermissionTools}, FinalToolFilters: []agent.ToolFilter{s.legacyToolTexts}})
}

// noGitInstructions reports includeGitInstructions false: Bash's text has
// no section on git and the conversation no git status (Claude Code
// 2.1.354, live, zsys).
func (s *Services) noGitInstructions(ctx context.Context, info agent.TurnInfo) bool {
	sm := s.settingsMod()
	return sm != nil && sm.sessionSnapshot(ctx, info.SessionID, info.WorkspacePath).AnyBool("includeGitInstructions", false)
}

// legacyToolTexts gives a Claude model that takes no mid-conversation
// system message Claude Code 2.1.339's older tool texts
// (builtin.LegacyDefinition).
func (s *Services) legacyToolTexts(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	if info.SessionID == "" || info.Model == "" {
		return defs
	}
	if s.noGitInstructions(ctx, info) {
		defs = builtin.WithoutGitText(defs)
	}
	if s.simpleMode(ctx, info.SessionID) {
		// --bare, CLAUDE_CODE_SIMPLE: Claude Code 2.1.354's one-line
		// descriptions, on every model.
		out := make([]tools.Definition, len(defs))
		for i, d := range defs {
			out[i] = builtin.SimpleWording(d)
		}
		return out
	}
	if claudemodel.Canonical(info.Model) == "claude-opus-4-8" {
		// The current texts in the older words (builtin.ReminderWording).
		out := make([]tools.Definition, len(defs))
		for i, d := range defs {
			out[i] = builtin.ReminderWording(d)
		}
		return out
	}
	sess, err := s.SessionGet(ctx, info.SessionID)
	if err != nil || !s.legacyModel(ctx, info) {
		return defs
	}
	headless := sess.Config[ConfigEntrypoint] == EntrypointHeadless
	out := make([]tools.Definition, len(defs))
	for i, d := range defs {
		out[i] = builtin.LegacyDefinition(d, headless)
		if builtin.ReadsNoPDF(info.Model) {
			out[i] = builtin.WithoutPDF(out[i])
		}
	}
	return out
}

// ConfigDenySetting ("true") is set by a print-mode client whose user
// wrote permissions.denyInsteadOfPrompting in --settings: the flag
// settings of such a client carry the setting anyway (nobody answers its
// prompts), so this key says the user's own is on too. The words of a
// refusal follow it (permissions noPromptText). Feature
// "deny_prompts_setting".
const ConfigDenySetting = "deny_prompts_setting"

// denySource fills the view's DenyByPrintMode, NoApprovalSurface and
// Child for a session under permissions.denyInsteadOfPrompting. v
// arrives with DenyByPrintMode true when only the flag settings carry
// the setting.
func (s *Services) denySource(ctx context.Context, sessionID string, v *permissions.SettingsView) {
	headless, promptTool, users := false, "", false
	for depth, id := 0, sessionID; id != "" && depth < 16; depth++ {
		sess, err := s.SessionGet(ctx, id)
		if err != nil {
			// A child whose parent is not found stays a child.
			v.Child = v.Child || depth > 0
			break
		}
		headless = headless || sess.Config[ConfigEntrypoint] == EntrypointHeadless
		users = users || sess.Config[ConfigDenySetting] == "true"
		if promptTool == "" {
			promptTool = sess.Config[configPermissionPromptTool]
		}
		// A subagent its caller waits for is refused in the words of the
		// conversation that waits (Claude Code 2.1.358 -p, live, parity
		// run oddprog: "Claude requested permissions to read from <path>,
		// but you haven't granted it yet." for a foreground agent of the
		// main conversation); a background one, a teammate and a
		// workflow's agent in a child's.
		if sess.ParentSessionID != "" && !(sess.Kind == session.KindSubagent && sess.Metadata[MetaForeground] != "" && sess.Metadata[MetaWorkflowRunID] == "") {
			v.Child = true
		}
		id = sess.ParentSessionID
	}
	v.NoApprovalSurface = headless && promptTool == ""
	v.DenyByPrintMode = v.DenyByPrintMode && v.NoApprovalSurface && !users
}

// DenyInsteadOfPrompting reports whether permissions.denyInsteadOfPrompting
// is on for a session: nobody is asked anything (a call that would
// prompt is denied, an MCP server's request for input is cancelled).
func (s *Services) DenyInsteadOfPrompting(ctx context.Context, sessionID string) bool {
	sm := s.settingsMod()
	if sm == nil || sessionID == "" {
		return false
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return false
	}
	return sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath).AnyBool(KeyDenyInsteadOfPrompt, true)
}

// noPromptTools are the tools Claude Code stops offering under
// permissions.denyInsteadOfPrompting: its question tool and plan mode's
// tools.
var noPromptTools = map[string]bool{
	builtin.ToolAskUserQuestion: true, builtin.ToolEnterPlanMode: true, builtin.ToolExitPlanMode: true,
}

// configPermissionPromptTool is the session config key of
// --permission-prompt-tool (the extensions module's).
const configPermissionPromptTool = "permission_prompt_tool"

// writeBlockTools are the tools that move the working directory, which
// permissions.blockWritesOutsideWorkingDirectories takes out of the offer.
var writeBlockTools = map[string]bool{builtin.ToolEnterWorktree: true, builtin.ToolExitWorktree: true}

// filterPermissionTools drops the tools these settings take out of the
// offer.
func (s *Services) filterPermissionTools(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	sm := s.settingsMod()
	if sm == nil || info.SessionID == "" {
		return defs
	}
	var v permissions.SettingsView
	permissionSettings(sm.sessionSnapshot(ctx, info.SessionID, info.WorkspacePath), &v)
	writes := s.perms.WritesBlocked(ctx, info.SessionID, v.BlockOutsideWrites)
	// A headless session (-p) asks nobody: Claude Code's sdk-cli
	// entrypoint offers neither the question tool nor EnterPlanMode.
	noPrompt := v.DenyInsteadOfPrompting
	headless, promptTool, taskCheck := false, "", false
	if sess, err := s.SessionGet(ctx, info.SessionID); err == nil {
		headless = sess.Config[ConfigEntrypoint] == EntrypointHeadless
		taskCheck = headless && providers.EnvTruthy(s.sessionLookup(ctx, sess), EnvMcpTaskCheckPrint)
		// --permission-prompt-tool: Claude Code keeps the question and
		// plan tools (the tool answers them) and does not offer the
		// prompt tool itself to the model.
		promptTool = sess.Config[configPermissionPromptTool]
	}
	if !noPrompt && !writes && !headless && promptTool == "" {
		return defs
	}
	// An agent in plan mode of its own (its agent file) in a run where
	// nobody answers keeps ExitPlanMode, as in Claude Code 2.1.358: the
	// call is answered with an error and plan mode stays
	// (interactions.PlanNobodyAnswers; the extensions module's
	// filterNobodyAnswers keeps it the same way).
	ownPlan := false
	if noPrompt && info.SessionID != "" && s.NobodyAnswers(ctx, info.SessionID) {
		if sess, err := s.SessionGet(ctx, info.SessionID); err == nil && sess.ParentSessionID != "" {
			mode, source, err := s.PermissionMode(ctx, info.SessionID)
			ownPlan = err == nil && mode == permissions.ModePlan && source != permissions.ModeSourceParent
		}
	}
	out := make([]tools.Definition, 0, len(defs))
	for _, d := range defs {
		if ownPlan && d.Name == builtin.ToolExitPlanMode {
			out = append(out, d)
			continue
		}
		if (noPrompt && noPromptTools[d.Name]) || (writes && writeBlockTools[d.Name]) || d.Name == promptTool ||
			(headless && promptTool == "" && (d.Name == builtin.ToolAskUserQuestion || d.Name == builtin.ToolEnterPlanMode)) ||
			(headless && !taskCheck && d.Name == toolMcpTaskCheck) {
			continue
		}
		if headless {
			// Claude Code's sdk-cli texts of Agent and Bash.
			switch d.Name {
			case builtin.TaskToolName:
				d = builtin.HeadlessAgentDefinition(d)
			case "Bash":
				d.Description = strings.Replace(d.Description, " You will be notified when it exits \u2014 do not poll its output file while waiting.", "", 1)
			}
		}
		out = append(out, d)
	}
	return out
}

// toolMcpTaskCheck is Claude Code's McpTaskCheck, which its terminal
// sessions list and its -p sessions do not, with a
// --permission-prompt-tool too (W-08, W-17; 2.1.351 parity harness
// permtool).
const toolMcpTaskCheck = "McpTaskCheck"

// EnvMcpTaskCheckPrint lists McpTaskCheck to -p sessions too (Claude
// Code 2.1.358 with the server flag tengu_glowing_lark, which a
// third-party provider never gets; captures/cc-2.1.358/flags/print.diff).
// Off by default (OWN-033, OWN-122).
const EnvMcpTaskCheckPrint = "SXH_MCP_TASK_CHECK_PRINT"

// permissionSessionPaths implements permissions.SessionPathsFunc: the
// files sxh keeps for the session (its plan file, its background job
// folder, the project's auto-memory folder) and the settings files.
func (s *Services) permissionSessionPaths(ctx context.Context, sess *session.Session) permissions.SessionPaths {
	var sp permissions.SessionPaths
	add := func(list *[]string, paths ...string) {
		for _, p := range paths {
			if p == "" || !filepath.IsAbs(p) {
				continue
			}
			p = filepath.Clean(p)
			*list = append(*list, p)
			if real := linkTarget(p); real != p {
				*list = append(*list, real)
			}
		}
	}
	if home := sxhhome.For(s.cfg.DataDir); home.Valid() {
		add(&sp.WriteExempt, home.Plan(sess.ID), home.Job(runtimedir.SessionShort(sess.ID)))
	}
	if !s.cfg.Memory.Disabled && sess.WorkspacePath != "" {
		if m, err := s.wsModule(); err == nil {
			add(&sp.WriteExempt, m.projectMemoryDir(ctx, sess.WorkspacePath))
			if dir := s.namedProjectMemoryDir(ctx, sess.ID); dir != "" {
				add(&sp.WriteExempt, dir)
			}
		}
	}
	paths := settings.ResolvePaths()
	add(&sp.SettingsFiles, paths.User, paths.Managed, settings.ClaudeManagedPath())
	if d := settings.ClaudeUserDir(); d != "" {
		add(&sp.SettingsFiles, filepath.Join(d, "settings.json"), filepath.Join(d, "settings.local.json"))
		add(&sp.SettingsDirs, d)
	}
	add(&sp.SettingsDirs, settings.UserConfigDir())
	for _, managed := range []string{paths.Managed, settings.ClaudeManagedPath()} {
		if managed == "" {
			continue
		}
		dir := filepath.Dir(managed)
		dropIns := filepath.Join(dir, "managed-settings.d")
		add(&sp.SettingsDirs, dir, dropIns)
		add(&sp.DropInDirs, dropIns)
		if !resolvable(dropIns) {
			sp.AnyJSON = true
		}
	}
	return sp
}

// projectMemoryDir is the auto-memory folder of a workspace's project.
func (m *workspaceModule) projectMemoryDir(ctx context.Context, workspacePath string) string {
	m.storeFor(ctx, workspacePath) // resolves and remembers the repository key
	m.mu.Lock()
	key, ok := m.repoKeys[workspacePath]
	m.mu.Unlock()
	if !ok {
		return ""
	}
	return m.mem.ProjectDir(key)
}

// linkTarget follows the links of the longest existing part of p.
func linkTarget(p string) string {
	rest := ""
	for cur := p; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return p
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// resolvable reports whether a managed drop-in folder can be compared by
// path: it resolves, does not exist, or cannot be entered (compared by
// name, as Claude Code does). Any other failure makes every .json file
// count as a possible drop-in.
func resolvable(dir string) bool {
	_, err := filepath.EvalSymlinks(dir)
	switch {
	case err == nil, errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.ENOTDIR):
		return true
	}
	var pe *os.PathError
	return errors.As(err, &pe) && errors.Is(pe.Err, syscall.ENOTDIR)
}
