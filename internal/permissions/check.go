package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

// SetDefaultMode sets the mode of sessions that have none configured
// (config permissions.default_mode).
func (s *Service) SetDefaultMode(m Mode) {
	if m == "" {
		m = ModeDefault
	}
	s.defaultMode = m
}

// DefaultMode returns the mode of sessions that have none configured.
func (s *Service) DefaultMode() Mode { return s.defaultMode }

// SettingsView is what the settings files contribute to the policy of one
// workspace.
type SettingsView struct {
	// Rules are the merged allow, ask and deny rules of every scope.
	Rules []PolicyRule
	// DefaultMode is permissions.defaultMode ("" when no scope sets it).
	DefaultMode Mode
	// DisableBypass is permissions.disableBypassPermissionsMode: no
	// session of the workspace runs in bypassPermissions.
	DisableBypass bool
	// ManagedRulesOnly is allowManagedPermissionRulesOnly (managed
	// settings): RuleSetFor marks every rule but the managed ones not in
	// effect (managedonly.go).
	ManagedRulesOnly bool
	// WebFetchAllowSkipAsk is permissions.webFetchAllowRulesSkipAsk of
	// the managed settings (webfetch_skipask.go).
	WebFetchAllowSkipAsk bool
	// BlockOutsideWrites is permissions.blockWritesOutsideWorkingDirectories
	// (true in any scope; BlockWritesSource names the highest such scope).
	BlockOutsideWrites bool
	BlockWritesSource  string
	// DenyInsteadOfPrompting is permissions.denyInsteadOfPrompting (user,
	// flag or managed settings).
	DenyInsteadOfPrompting bool
	// DenyByPrintMode: the setting is on only because a print-mode
	// client put it in its flag settings (nobody answers its prompts);
	// the user did not write it. The same calls are refused; the words
	// differ (noprompt.go).
	DenyByPrintMode bool
	// NoApprovalSurface: nobody can answer a prompt of this session: a
	// print-mode session without a permission prompt tool, or a session
	// below one.
	NoApprovalSurface bool
	// Child: the session is below another (a background subagent, a
	// teammate, a workflow's agent, and whatever such a one starts); a
	// subagent its caller waits for is not one (SettingsView.Child).
	Child bool
	// NoLocalRules: the project's local settings file is not loaded for
	// this session (an untrusted workspace, --setting-sources without
	// local): no answer that saves a rule there is offered.
	NoLocalRules bool
}

// SettingsSource returns the settings view of a workspace path. It is
// called for every policy evaluation and must be fast (cached).
//
// sessionID selects the session's flag scope (its active profile and the
// settings its client gave); "" asks for the workspace's files only.
type SettingsSource func(ctx context.Context, sessionID, workspacePath string) SettingsView

// SetSettingsSource installs the settings layer (the settings module).
// Call it before the daemon serves requests.
func (s *Service) SetSettingsSource(f SettingsSource) { s.settings = f }

func (s *Service) settingsFor(ctx context.Context, sessionID, workspacePath string) SettingsView {
	if s.settings == nil || workspacePath == "" {
		return SettingsView{}
	}
	return s.settings(ctx, sessionID, workspacePath)
}

// modeDefaults returns the default mode of a workspace's sessions and
// its source: the settings files, else the daemon configuration.
func (s *Service) modeDefaults(v SettingsView) (Mode, string) {
	if v.DefaultMode != "" {
		return v.DefaultMode, ModeSourceSettings
	}
	return s.defaultMode, ModeSourceDefault
}

// Mode sources reported by ModeOf.
const (
	ModeSourceSession = "session"
	ModeSourceParent  = "parent"
	ModeSourceDefault = "default"
	// ModeSourceSettings: permissions.defaultMode of a settings file, or
	// bypassPermissions replaced by default because a settings file
	// disables it.
	ModeSourceSettings = "settings"
)

// TeammateConfigKey is the session config key of an agent-team teammate
// ("<team>/<name>", application.ConfigTeammate).
const TeammateConfigKey = "teammate"

// ProactivityConfigKey is the session config key of the proactivity
// level (Claude Code's --proactivity: ask, default, proactive;
// application.ConfigProactivity). A subagent follows its parent's.
const ProactivityConfigKey = "proactivity_level"

// EnvDisableProactivity keeps proactivity levels off (Claude Code's
// CLAUDE_CODE_DISABLE_PROACTIVITY).
const EnvDisableProactivity = "SXH_DISABLE_PROACTIVITY"

// askLevelEdit reports a file edit tool: the tools whose prompt the ask
// level keeps in auto mode (Claude Code 2.1.337 `X1e`).
func askLevelEdit(tool string) bool {
	return tool == "Edit" || tool == "Write" || tool == "NotebookEdit"
}

// proactivityOf is the level of a session or of the nearest ancestor
// that has one, "" for none or with levels off.
func (s *Service) proactivityOf(ctx context.Context, sess *session.Session) string {
	switch envx.Get(EnvDisableProactivity) {
	case "1", "true", "yes", "on":
		return ""
	}
	for depth := 0; sess != nil && depth < maxLineageDepth; depth++ {
		if v := sess.Config[ProactivityConfigKey]; v != "" {
			return v
		}
		if sess.ParentSessionID == "" {
			return ""
		}
		parent, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sess.ParentSessionID)
		if err != nil {
			return ""
		}
		sess = parent
	}
	return ""
}

// maxLineageDepth bounds the walk up a session's parents.
const maxLineageDepth = 16

// ModeOf returns the effective permission mode of a session and where it
// comes from. A session whose ancestor (subagent lineage) is in plan mode
// is in plan mode itself: children spawned while planning inherit the
// plan restrictions.
func (s *Service) ModeOf(ctx context.Context, r sqlite.Runner, sess *session.Session) (Mode, string) {
	view := s.settingsFor(ctx, sess.ID, sess.WorkspacePath)
	m, src := s.modeOf(ctx, r, sess, view)
	if m == ModeBypass && view.DisableBypass {
		return ModeDefault, ModeSourceSettings
	}
	if m == ModeAuto && s.AutoSettingsFor(ctx, sess).Disabled {
		// Auto mode is turned off: the session asks, as Claude Code's
		// does with permissions.disableAutoMode.
		return ModeDefault, ModeSourceSettings
	}
	return m, src
}

func (s *Service) modeOf(ctx context.Context, r sqlite.Runner, sess *session.Session, view SettingsView) (Mode, string) {
	own, source := s.modeDefaults(view)
	if raw := sess.Config[SessionConfigKey]; raw != "" {
		if m, err := ParseMode(raw); err == nil {
			own, source = m, ModeSourceSession
		}
	}
	if own == ModePlan || sess.Config[TeammateConfigKey] != "" {
		// A teammate of an agent team has its own mode (Claude Code: each
		// teammate task carries its permissionMode): the lead's later
		// plan mode does not reach it, and a plan the lead approved lets
		// it work while the lead still plans.
		return own, source
	}
	parentID := sess.ParentSessionID
	for depth := 0; parentID != "" && depth < maxLineageDepth; depth++ {
		parent, err := s.repos.Sessions.GetTx(ctx, r, parentID)
		if err != nil {
			break
		}
		pm, _ := s.modeDefaults(s.settingsFor(ctx, parent.ID, parent.WorkspacePath))
		if raw := parent.Config[SessionConfigKey]; raw != "" {
			if m, err := ParseMode(raw); err == nil {
				pm = m
			}
		}
		if pm == ModePlan {
			return ModePlan, ModeSourceParent
		}
		if parent.Config[TeammateConfigKey] != "" {
			break // a teammate's subagents follow the teammate, not the lead
		}
		parentID = parent.ParentSessionID
	}
	return own, source
}

func effectStrings(fx []tools.Effect) []string {
	out := make([]string, 0, len(fx))
	for _, e := range fx {
		out = append(out, string(e))
	}
	return out
}

// evaluate builds the policy query of a tool call (mode, workspace, rule
// layers of its session) and evaluates it.
func (s *Service) evaluate(ctx context.Context, req tools.CheckRequest) (Query, Verdict, error) {
	q, v, _, err := s.evaluateRules(ctx, req)
	return q, v, err
}

// evaluateRules is evaluate that also returns the rules consulted.
func (s *Service) evaluateRules(ctx context.Context, req tools.CheckRequest) (Query, Verdict, RuleSet, error) {
	q := Query{
		Tool: req.Tool, Resource: req.Resource, Effects: effectStrings(req.Effects),
		Mode: s.defaultMode, Home: s.home, Daemon: s.daemon,
		WorkingDirs: req.WorkingDirs, Path: req.Path,
	}
	if readsInput(req.Tool) {
		q.Input = req.Input
	}
	if s.worktreeLoss != nil && req.Tool == exitWorktreeTool && discardsWorktree(req.Input) {
		q.WorktreeLoss = s.worktreeLoss(ctx, req.SessionID)
	}
	if req.About != nil {
		q.ToolLabel = req.About.Name
		if req.About.MCPSkill != nil && req.Tool == SkillTool {
			q.MCPSkill = req.About.MCPSkill
		}
		if req.Tool == SkillTool {
			q.SkillAsks = req.About.Skill
			q.SkillForks = req.About.SkillForks
			q.SkillNames, q.SkillCanonical = req.About.SkillNames, req.About.SkillCanonical
		}
	}
	sessionID := ""
	if req.SessionID != "" {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), req.SessionID)
		switch {
		case err == nil:
			sessionID = sess.ID
			q.WorkspaceRoot = sess.WorkspacePath
			q.Cwd = sess.Config[ConfigShellCwd]
			q.BypassStarted = PlanWithoutPrompts(sess.Config)
			q.Mode, _ = s.ModeOf(ctx, s.db.SQL(), sess)
			if req.ForRemote {
				q.Mode = s.remoteMode(ctx, sess, q.Mode)
			}
			if q.Mode == ModeAuto && askLevelEdit(req.Tool) && s.proactivityOf(ctx, sess) == "ask" {
				// Claude Code's `Gsn`: at the ask level a file edit
				// raises its prompt in auto mode too.
				q.Mode = ModeDefault
			}
			as := s.AutoSettingsFor(ctx, sess)
			// The plan file and the memory files are the model's own in
			// every mode, plan mode included (Claude Code 2.1.346 `egt`,
			// `lHe`; OWN-066 R4).
			q.PlanFile = s.planFileOf(sess.ID)
			q.MemoryDirs = s.memoryDirsOf(sess.ID)
			q.MemoryAgentDir = s.memoryAgentDirOf(sess.ID)
			if q.Mode == ModeAuto || q.Mode == ModePlan {
				q.ClassifyAllShell = as.ClassifyAllShell
				q.PlanAuto = as.PlanAuto && !as.Disabled && s.classify != nil
			}
			if q.Mode == ModeAuto {
				q.HookScripts = as.HookScripts
			}
			q.BlockOutsideReads, q.BlockSource = as.BlockOutsideReads, as.BlockSource
			q.AutoAvailable = !as.Disabled && s.classify != nil
			s.mu.Lock()
			if s.outsideBlocked[sess.ID] {
				q.BlockOutsideReads = true
			}
			s.mu.Unlock()
			if q.Mode == ModeAuto && outsideRead(q) {
				q.OutsideReadsAnswered = s.outsideReadsAnswered(ctx, sess.ID)
			}
			view := s.settingsFor(ctx, sess.ID, sess.WorkspacePath)
			q.ManagedRulesOnly = view.ManagedRulesOnly
			q.WebFetchAllowSkipAsk = view.WebFetchAllowSkipAsk
			q.NoLocalRules = view.NoLocalRules
			q.DenyInsteadOfPrompting = view.DenyInsteadOfPrompting
			q.DenyByPrintMode, q.NoApprovalSurface = view.DenyByPrintMode, view.NoApprovalSurface
			q.Child = view.Child
			q.PrintMode = sess.Config[configEntrypoint] == entrypointPrint
			q.HostPrompts = sess.Config[ConfigPermissionPromptTool] == PromptToolStdio
			q.Subagent = sess.Kind == session.KindSubagent
			q.BlockOutsideWrites = s.WritesBlocked(ctx, sess.ID, view.BlockOutsideWrites)
			if req.ForRemote {
				// The remote agent's files are not this machine's.
				q.BlockOutsideReads, q.BlockOutsideWrites = false, false
			}
			if q.BlockOutsideWrites && fileWrite(q) {
				q.Session = s.sessionPathsFor(ctx, sess)
			}
		case errors.Is(err, sqlite.ErrNotFound):
			// No session record: configuration rules and the default mode.
		default:
			return q, Verdict{}, RuleSet{}, fmt.Errorf("permissions: load session: %w", err)
		}
	}
	q.GitTopUntrusted = s.untrustedGitTop(ctx, q)
	q.UntrustedRepo = s.untrustedWorktreeRepo(ctx, q)
	rs, _, err := s.RuleSetFor(ctx, s.db.SQL(), sessionID, q.WorkspaceRoot)
	if err != nil {
		return q, Verdict{}, rs, fmt.Errorf("permissions: load rules: %w", err)
	}
	if sessionID != "" {
		// After the managed-rules-only filter of RuleSetFor: the rules of
		// commands and skills carry their own mark (command_rules.go).
		rs.Session = append(rs.Session, s.commandRules(ctx, req.SessionID, req.TurnID, q.WorkspaceRoot, q.ManagedRulesOnly)...)
	}
	return q, s.interactionFloor(ctx, sessionID, req.Tool, req.Input, s.applySandbox(ctx, req, q, rs, Evaluate(q, rs))), rs, nil
}

// promptDetail builds what the approval prompt shows for a request. rs
// are the rules the request was evaluated with.
func promptDetail(approvalID string, q Query, v Verdict, rs RuleSet, about *tools.About) *sqlite.ApprovalDetail {
	offered, title := GrantOptionsWith(q, rs), TitleFor(q)
	if v.OutsideReads {
		offered, title = outsideReadsOptions(), OutsideReadsTitle
	}
	if v.Unsandboxed && !v.OutsideReads {
		// Claude Code 2.1.351 (live, TUI): "Bash command · unsandboxed"
		// with Yes, the switch to auto mode and No: no rule and no
		// directory is offered for a command that leaves the sandbox.
		title += UnsandboxedTitle
		once := offered[:0:0]
		for _, o := range offered {
			if o.Scope == ScopeOnce {
				once = append(once, o)
			}
		}
		offered = once
	}
	opts, err := json.Marshal(offered)
	if err != nil {
		opts = []byte("[]")
	}
	effects := q.Effects
	if effects == nil {
		effects = []string{}
	}
	reason := v.Reason
	if isShellTool(q.Effects) && genericReason(reason) {
		if u := uncheckedReason(q); u.text != "" {
			// Claude Code 2.1.358 (live, prompt screens): unchecked.go.
			if reason = u.text; u.ask != "" {
				reason = u.ask
			}
		} else if act := findAction(q.Resource); act != "" {
			// Claude Code 2.1.358 (live, prompt screen).
			reason = findActionText(act)
		} else if r := braceReason(q.Resource); r != "" {
			reason = r
		} else if r := variableReason(q.Resource); r != "" {
			reason = r
		}
	}
	if note := gitTopNote(q); note != "" && genericReason(reason) {
		// Claude Code 2.1.352: the prompt says how to trust the
		// repository (gittrust.go).
		reason = note
	}
	if v.Floor != "" && criticalFloor(q) != "" {
		// Claude Code's prompt shows the warning line of a critical
		// removal ("Dangerous rm operation on critical path: <path>").
		if w := RemovalWarning(q.Resource, q.WorkspaceRoot, q.Cwd, q.Home); w != "" {
			reason = w
		}
	}
	if v.Unsandboxed && reason == sandboxEscapeReason {
		// Claude Code 2.1.351's unsandboxed prompt says, behind a bar,
		// why the command needs approval where it names a path (live,
		// TUI: "│ touch in '<p>' needs approval. The path is inside the
		// working directories…"). It follows the decision reason on a
		// line of its own.
		why := shellOutsideReason(q, rs)
		if why == "" {
			why = shellInsideWriteReason(q)
		}
		if why != "" {
			reason += "\n" + why
		}
	}
	d := &sqlite.ApprovalDetail{
		ApprovalID: approvalID, Title: title, Risk: string(v.Risk), Reason: reason,
		Effects: effects, GrantOptions: opts, Applied: json.RawMessage("{}"),
	}
	if about.ForPrompt() {
		d.About, _ = json.Marshal(about)
	}
	return d
}

// VariableReason is the reason line of a shell prompt whose command uses
// a variable (Claude Code 2.1.339): no rule can describe the command, so
// the prompt offers none.
const VariableReason = "A variable in this command can't be checked before it runs"

// The other reason lines of variables, Claude Code 2.1.346 (live,
// 2026-12-15, OWN-066).
const (
	braceVariableReason = "A variable in braces in this command can't be checked before it runs"
	tildeAssignReason   = "Tilde in assignment value — bash may expand at assignment time"
)

// The reason lines of a brace expansion (Claude Code 2.1.354, live:
// capture cc-2.1.354/paths).
const (
	braceListReason  = "Brace expansion"
	braceRangeReason = "A brace pattern in this command can't be checked before it runs"
)

func braceReason(cmd string) string {
	switch parseShell(cmd).Brace {
	case ",":
		return braceListReason
	case "..":
		return braceRangeReason
	}
	return ""
}

// leadAssignRe is one assignment word whose value is plain text, $HOME
// or a variable set before it (checked by variableReason).
var leadAssignRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(\S*)$`)

// variableReason is the reason line of a shell prompt for the variables
// its command expands ("" when none needs one), as Claude Code 2.1.346
// shows it (live probes, 2026-12-15):
//
//   - $HOME is known;
//   - so is a variable the command sets first, before any other command,
//     to plain text or $HOME (SK=/x && node $SK/a.mjs, SK=/x; …,
//     export SK=$HOME/x && …): a skill's bundled script run through a
//     variable gets the ordinary prompt;
//   - such a value starting with ~ has its own line ("Tilde in
//     assignment value — bash may expand at assignment time");
//   - ${NAME} has its own line ("A variable in braces …");
//   - any other variable, a variable set after another command (cd /x &&
//     SK=/y && node $SK) or only for one command (SK=/x node $SK), and
//     $1 … $9 read "A variable in this command can't be checked before
//     it runs".
func variableReason(cmd string) string {
	known, tilde := knownVariables(cmd)
	if tilde != "" {
		return tilde
	}
	single := false
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; {
		case c == '\\' && !single:
			i++
		case c == '\'':
			single = !single
		case c == '$' && !single && i+1 < len(rs):
			n := rs[i+1]
			switch {
			case n == '{':
				return braceVariableReason
			case n >= '0' && n <= '9', strings.ContainsRune("?#!$@*-", n):
				// $# and $! too, a rule on echo or not (2.1.354, live:
				// docs/cc-parity/captures/cc-2.1.354/quoted-dollar).
				// $? too (Claude Code 2.1.351 -p, live: `echo rc=$?`
				// refused with these words, sandbox run sbx10/status).
				return VariableReason
			case n == '_' || (n >= 'a' && n <= 'z') || (n >= 'A' && n <= 'Z'):
				j := i + 1
				for j < len(rs) && (rs[j] == '_' || rs[j] >= 'a' && rs[j] <= 'z' || rs[j] >= 'A' && rs[j] <= 'Z' || rs[j] >= '0' && rs[j] <= '9') {
					j++
				}
				if !known[string(rs[i+1:j])] {
					return VariableReason
				}
				i = j - 1
			}
		}
	}
	return ""
}

// knownVariables are the variables whose value the text of cmd tells
// (HOME, and those its leading assignments set), or the reason of an
// assignment that starts with "~".
func knownVariables(cmd string) (known map[string]bool, tilde string) {
	known = map[string]bool{"HOME": true}
	knownValue := func(v string) bool {
		if strings.ContainsAny(v, "`'\"\\(){}") {
			return false
		}
		for i := 0; i < len(v); i++ {
			if v[i] != '$' {
				continue
			}
			j := i + 1
			for j < len(v) && (v[j] == '_' || v[j] >= 'a' && v[j] <= 'z' || v[j] >= 'A' && v[j] <= 'Z' || j > i+1 && v[j] >= '0' && v[j] <= '9') {
				j++
			}
			if !known[v[i+1:j]] {
				return false
			}
			i = j - 1
		}
		return true
	}
	// The leading assignments: their own commands, joined by && or ;.
	rest := cmd
	for {
		seg, after, sepFound := cutCommand(rest)
		words := strings.Fields(seg)
		if len(words) > 0 && words[0] == "export" {
			words = words[1:]
		}
		if len(words) == 0 || !sepFound {
			break
		}
		ok := true
		for _, w := range words {
			m := leadAssignRe.FindStringSubmatch(w)
			if m == nil {
				ok = false
				break
			}
			if strings.HasPrefix(m[2], "~") {
				return known, tildeAssignReason
			}
			if !knownValue(m[2]) {
				ok = false
				break
			}
		}
		if !ok {
			break
		}
		for _, w := range words {
			known[w[:strings.IndexByte(w, '=')]] = true
		}
		rest = after
	}
	return known, ""
}

// cutCommand splits off the first command of a list at a top-level &&
// or ; (outside quotes): the command, the rest, and whether there was a
// separator.
func cutCommand(s string) (string, string, bool) {
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			} else if c == '\\' && q == '"' {
				i++
			}
		case c == '\'' || c == '"':
			q = c
		case c == '\\':
			i++
		case c == ';':
			return s[:i], s[i+1:], true
		case c == '&' && i+1 < len(s) && s[i+1] == '&':
			return s[:i], s[i+2:], true
		case c == '|' || c == '&' || c == '\n':
			return s[:i], s[i+1:], false
		}
	}
	return s, "", false
}

// genericReason reports whether a verdict's reason only names the rule
// or default that asks: Claude Code's prompt shows no reason line then.
func genericReason(reason string) bool {
	return reason == "" || reason == "default policy" || strings.HasPrefix(reason, "matched ")
}

// ThenModes lists the modes an approval of this request may switch to
// with then_mode: the "Yes, and switch to …" answers among its grant
// options. acceptEdits is offered for a low-risk file edit in the
// default mode (not on a protected path; outside the working directories
// the switch comes with the directory, as one session answer), auto for
// a shell command when the session may switch to auto mode. Under
// allowManagedPermissionRulesOnly no answer changes the permissions and
// no mode switch is offered either, as in Claude Code.
func ThenModes(tool string, d *sqlite.ApprovalDetail) []string {
	out := []string{}
	if d == nil {
		return out
	}
	var opts []GrantOption
	_ = json.Unmarshal(d.GrantOptions, &opts)
	for _, o := range opts {
		if o.Scope == ScopeOnce && o.ThenMode != "" {
			out = append(out, o.ThenMode)
		}
	}
	return out
}

// OfferedOption returns the answer of an approval for a scope other
// than once (nil when the approval does not offer that scope).
func (s *Service) OfferedOption(ctx context.Context, approvalID, scope string) *GrantOption {
	d, err := sqlite.ApprovalDetailRepo{}.GetTx(ctx, s.db.SQL(), approvalID)
	if err != nil || d == nil {
		return nil
	}
	return offeredOption(d, scope)
}

func offeredOption(d *sqlite.ApprovalDetail, scope string) *GrantOption {
	var opts []GrantOption
	_ = json.Unmarshal(d.GrantOptions, &opts)
	for i := range opts {
		if opts[i].Scope == scope && scope != ScopeOnce {
			return &opts[i]
		}
	}
	return nil
}

// OffersThenMode reports whether an approval offers the switch to mode
// with its plain "Yes".
func (s *Service) OffersThenMode(ctx context.Context, approvalID, mode string) bool {
	d, err := sqlite.ApprovalDetailRepo{}.GetTx(ctx, s.db.SQL(), approvalID)
	if err != nil || d == nil {
		return false
	}
	for _, m := range ThenModes("", d) {
		if m == mode {
			return true
		}
	}
	return false
}

// onceOnly reports whether an approval offers no grant beyond "once".
func onceOnly(d *sqlite.ApprovalDetail) bool {
	var opts []GrantOption
	if json.Unmarshal(d.GrantOptions, &opts) != nil || len(opts) == 0 {
		return false
	}
	for _, o := range opts {
		if o.Scope != ScopeOnce {
			return false
		}
	}
	return true
}

// Detail returns the prompt details of an approval.
func (s *Service) Detail(ctx context.Context, approvalID string) (*sqlite.ApprovalDetail, error) {
	d, err := sqlite.ApprovalDetailRepo{}.GetTx(ctx, s.db.SQL(), approvalID)
	if d != nil {
		s.mu.Lock()
		d.AutoBlock = s.autoBlocking[approvalID]
		s.mu.Unlock()
	}
	return d, err
}

// grantForDecisionTx creates the grant of a scoped approval. The scope
// must be one the daemon offered with the request; a rule given by the
// client must cover the approved call.
func (s *Service) grantForDecisionTx(ctx context.Context, tx *sqlite.Tx, p *permission.Request, scope string, rule *RuleSpec, by string) (*sqlite.Grant, error) {
	detail, err := sqlite.ApprovalDetailRepo{}.GetTx(ctx, tx, p.ID)
	if err != nil {
		return nil, err
	}
	var offered []GrantOption
	_ = json.Unmarshal(detail.GrantOptions, &offered)
	var opt *GrantOption
	for i := range offered {
		if offered[i].Scope == scope && offered[i].Rule != nil {
			opt = &offered[i]
			break
		}
	}
	if opt == nil {
		return nil, fmt.Errorf("%w: this request cannot be approved with scope %q (offered: once%s)", ErrInvalidDecision, scope, offeredScopes(offered))
	}
	sess, err := s.repos.Sessions.GetTx(ctx, tx, p.SessionID)
	if err != nil {
		return nil, err
	}
	spec := GrantSpec{
		Scope: scope, SessionID: p.SessionID, WorkspacePath: sess.WorkspacePath,
		ToolPattern: opt.Rule.ToolPattern, ResourcePattern: opt.Rule.ResourcePattern,
		Effect: Allow, CreatedBy: by, SourceApprovalID: p.ID,
	}
	if rule != nil {
		spec.ToolPattern, spec.ResourcePattern = rule.ToolPattern, rule.ResourcePattern
		if err := validateGrant(spec); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidDecision, err)
		}
		q := Query{Tool: p.Tool, Resource: p.Resource, Effects: detail.Effects, WorkspaceRoot: sess.WorkspacePath}
		if !ruleMatches(withDomain(PolicyRule{ToolPattern: spec.ToolPattern, ResourcePattern: spec.ResourcePattern, Effect: Allow}), q) {
			return nil, fmt.Errorf("%w: the rule does not cover the approved call", ErrInvalidDecision)
		}
	}
	g, _, err := s.insertGrantTx(ctx, tx, spec)
	if errors.Is(err, ErrInvalidGrant) {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDecision, err)
	}
	return g, err
}

func offeredScopes(opts []GrantOption) string {
	out := ""
	seen := map[string]bool{ScopeOnce: true}
	for _, o := range opts {
		if !seen[o.Scope] {
			seen[o.Scope] = true
			out += ", " + o.Scope
		}
	}
	return out
}

// recordBlocked writes a durable permission.blocked event for a call the
// policy denied without asking (deny rule, plan mode, dontAsk), so clients
// can list recent blocks and offer a rule.
func (s *Service) recordBlocked(ctx context.Context, req tools.CheckRequest, q Query, v Verdict) {
	s.recordBlockedWith(ctx, req, q, v, nil)
}

// recordBlockedWith is recordBlocked with extra payload fields (the
// classifier's details for an auto mode block).
func (s *Service) recordBlockedWith(ctx context.Context, req tools.CheckRequest, q Query, v Verdict, extra map[string]any) {
	if s.broker == nil || req.SessionID == "" {
		return
	}
	payload := map[string]any{
		"session_id": req.SessionID, "turn_id": req.TurnID, "call_id": req.CallID,
		"tool": req.Tool, "resource": req.Resource, "summary": req.Summary,
		"reason": v.Reason, "source": string(v.Source), "rule_id": v.RuleID,
		"mode": string(q.Mode), "risk": string(v.Risk), "title": TitleFor(q),
		"effects": q.Effects,
	}
	if q.Cwd != "" {
		// Where the call was made: the after-turn card's answer is for
		// this folder.
		payload["cwd"] = q.Cwd
	}
	for k, x := range extra {
		payload[k] = x
	}
	_ = s.broker.Durable(ctx, req.SessionID, event.PermissionBlocked, marshal(payload))
}

// Blocked is one recorded policy denial.
type Blocked struct {
	Sequence   int64
	OccurredAt int64 // Unix nanoseconds
	Payload    json.RawMessage
}

// RecentBlocked lists the most recent permission.blocked events of a
// session, newest first.
func (s *Service) RecentBlocked(ctx context.Context, sessionID string, limit int) ([]Blocked, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	approved, err := s.approvedBlocks(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT sequence, occurred_at, payload FROM events
		WHERE session_id=? AND type=? ORDER BY sequence DESC LIMIT ?`, sessionID, event.PermissionBlocked, limit+len(approved))
	if err != nil {
		return nil, fmt.Errorf("permissions: list blocked: %w", err)
	}
	defer rows.Close()
	out := []Blocked{}
	for rows.Next() && len(out) < limit {
		var b Blocked
		var payload string
		if err := rows.Scan(&b.Sequence, &b.OccurredAt, &payload); err != nil {
			return nil, err
		}
		if approved[b.Sequence] {
			continue // approved in /permissions: no longer a recent block
		}
		b.Payload = json.RawMessage(payload)
		out = append(out, b)
	}
	return out, rows.Err()
}

// approvedBlocks returns the sequences of the blocks the user approved
// for a retry (permission.blocked.approved events).
func (s *Service) approvedBlocks(ctx context.Context, sessionID string) (map[int64]bool, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT payload FROM events WHERE session_id=? AND type=?`,
		sessionID, event.PermissionBlockedApproved)
	if err != nil {
		return nil, fmt.Errorf("permissions: list approved blocks: %w", err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		var p struct {
			Sequences []int64 `json:"sequences"`
		}
		if json.Unmarshal([]byte(payload), &p) == nil {
			for _, q := range p.Sequences {
				out[q] = true
			}
		}
	}
	return out, rows.Err()
}

// ApproveBlocked takes blocks off the list of recent blocks (the user
// approved them for a retry; no rule is added).
func (s *Service) ApproveBlocked(ctx context.Context, sessionID string, sequences []int64, calls []string, retry bool) error {
	if s.broker == nil {
		return nil
	}
	return s.broker.Durable(ctx, sessionID, event.PermissionBlockedApproved,
		marshal(map[string]any{"session_id": sessionID, "sequences": sequences, "calls": calls, "retry": retry}))
}

// remoteMode is the mode a relayed prompt of a remote agent is decided
// in (Claude Code's forRemoteExecution): the parent session's, with
// acceptEdits and bypassPermissions asking as default does.
func (s *Service) remoteMode(ctx context.Context, sess *session.Session, m Mode) Mode {
	if sess.ParentSessionID != "" {
		if p, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sess.ParentSessionID); err == nil {
			m, _ = s.ModeOf(ctx, s.db.SQL(), p)
		}
	}
	if m == ModeAcceptEdits || m == ModeBypass {
		return ModeDefault
	}
	return m
}

// Escalated reports whether an Ask verdict is more than the default
// question (Claude Code's matched ask rule, or a decision reason other
// than "other"): an ask rule the user wrote, a protected path, a path
// outside the working directories, a sandbox escape. A remote agent's
// escalated prompt is answered on its own daemon, never relayed.
func (v Verdict) Escalated() bool {
	return v.UserAsk || v.Floor != "" || v.OutsideReads || v.Source == SourceProtected ||
		v.Source == SourceWorkingDirs || v.Reason == sandboxEscapeReason
}
