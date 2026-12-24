package extmodule

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/bundledskills"
	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Bundled skills (internal/bundledskills): the skills that ship with
// sxh, listed with scope "bundled" by commands.list and skills.list,
// offered to the model like Claude Code 2.1.337's (those without
// disable-model-invocation), and rendered per invocation.
//
// As in Claude Code 2.1.337 (getCommands lists the skill folders, then
// workflows and plugins, then the bundled skills, and the first command
// of a name answers), a user, project or plugin skill or command of the
// same name wins over a bundled skill, which is left out; only a
// bundled skill closed to repositories keeps its name from a project
// skill (withBundledSkills). disableBundledSkills (settings) or
// CLAUDE_CODE_DISABLE_BUNDLED_SKILLS / SXH_DISABLE_BUNDLED_SKILLS (the
// session's settings env, then the daemon's environment) remove them
// all but /doctor (Claude Code's survivesBundledKillSwitch).

const (
	keyDisableBundledSkills = "disableBundledSkills"
	envDisableBundledSkills = "CLAUDE_CODE_DISABLE_BUNDLED_SKILLS"
)

// bundledSkill converts a bundled skill to the extensions form.
func bundledSkill(b bundledskills.Skill) extensions.Skill {
	return extensions.Skill{
		Name: b.Name, Description: b.Description, WhenToUse: b.WhenToUse, ArgumentHint: b.ArgumentHint,
		AllowedTools: b.AllowedTools, DisableModelInvocation: b.DisableModelInvocation, UserInvocable: !b.ModelOnly,
		Scope: extensions.ScopeBundled, Source: extensions.SourceBundled,
		MenuDescription: b.MenuDescription, Aliases: b.Aliases,
		DisallowedTools: b.DisallowedTools, ClosedToRepositories: b.ClosedToRepositories,
	}
}

// gateOn reports the switch of a bundled skill that ships off (owner
// decision OWN-033; bundledskills/gated.go), read from the session's
// settings env, then the daemon's environment. Claude Code's server
// flags (tengu_cinder_relay for commit and pr, tengu_melodic_tide for
// eval-builder) are false without its flag service; sxh has none, so
// each has an SXH_ switch. eval-builder also stays off in a remote
// workspace (CLAUDE_CODE_REMOTE).
func gateOn(s *settings.Snapshot, gate string) bool {
	env := func(k string) string {
		if s != nil {
			if v, ok := s.Map("env")[k]; ok && v != "" {
				return v
			}
		}
		return envx.Get(k)
	}
	switch gate {
	case "":
		return true
	case bundledskills.GateGit:
		return truthy(env(bundledskills.EnvGitSkills))
	case bundledskills.GateCowork:
		return env(bundledskills.EnvEntrypoint) == bundledskills.EntrypointCowork
	case bundledskills.GateEvalBuilder:
		return truthy(env(bundledskills.EnvEvalBuilder)) && !truthy(env("CLAUDE_CODE_REMOTE"))
	}
	return false
}

// bundledOff reports the kill switch of a session.
func bundledOff(s *settings.Snapshot) bool {
	if s != nil {
		if v, _ := s.Bool(keyDisableBundledSkills); v {
			return true
		}
		env := s.Map("env")
		for _, k := range []string{"SXH_DISABLE_BUNDLED_SKILLS", envDisableBundledSkills} {
			if v, ok := env[k]; ok && v != "" {
				return truthy(v)
			}
		}
	}
	if v, ok := envx.Lookup(envDisableBundledSkills); ok && v != "" {
		return truthy(v)
	}
	return false
}

// doctorOff reports DISABLE_DOCTOR_COMMAND (the session's settings env,
// then the daemon's environment): Claude Code leaves /doctor out
// ("Unknown command: /doctor", 2.1.339).
func doctorOff(s *settings.Snapshot) bool {
	if s != nil {
		if v, ok := s.Map("env")["DISABLE_DOCTOR_COMMAND"]; ok && v != "" {
			return truthy(v)
		}
	}
	return truthy(os.Getenv("DISABLE_DOCTOR_COMMAND"))
}

// claudeAPIOff reports CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL (the
// session's settings env, then the daemon's environment): Claude Code
// 2.1.339 then registers no claude-api skill.
func claudeAPIOff(s *settings.Snapshot) bool {
	const k = "CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL"
	if s != nil {
		if v, ok := s.Map("env")[k]; ok && v != "" {
			return truthy(v)
		}
	}
	return truthy(envx.Get(k))
}

// builtinOn reads a built-in plugin's enabledPlugins entry (on unless
// a scope turns it off; owner decision 2026-12-10).
func builtinOn(s *settings.Snapshot, id string) bool {
	if s == nil {
		return true
	}
	return plugins.BuiltinOn(id, func(k, sub string) (any, bool) { return s.Lookup(k, sub) })
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// withBundled returns the session's view with the bundled skills: after
// the user, project and plugin skills, in Claude Code's registration
// order. A bundled skill (these, and those of withBundledSkills and
// withWorkflows) whose name a user, project or plugin skill or command
// already has is left out, as in Claude Code.
func (m *Module) withBundled(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off {
		return snap
	}
	// One settings snapshot for the whole view (PERF-DMN-02), not one
	// per bundled skill.
	set := m.sessionSettings(ctx, sessionID)
	off := bundledOff(set)
	taken := map[string]bool{}
	for _, c := range snap.commands {
		taken[c.Name] = true
	}
	// A bundled skill closed to repositories (eval-builder, when on)
	// is not replaced by a project skill of its name.
	closed := map[string]bool{}
	for _, b := range bundledskills.Gated() {
		if b.ClosedToRepositories && !off && gateOn(set, b.Gate) {
			closed[b.Name] = true
		}
	}
	for _, s := range snap.skills {
		if !shipped(s) && !(closed[s.Name] && s.Scope == extensions.ScopeProject) {
			taken[s.Name] = true
		}
	}
	cp := *snap
	cp.skills = make([]extensions.Skill, 0, len(snap.skills)+len(bundledskills.All()))
	for _, s := range snap.skills {
		if (shipped(s) && taken[s.Name]) || (closed[s.Name] && s.Scope == extensions.ScopeProject) {
			continue
		}
		cp.skills = append(cp.skills, s)
	}
	noDoctor := doctorOff(set)
	noClaudeAPI := claudeAPIOff(set)
	noAuthoring := !builtinOn(set, plugins.BuiltinPluginAuthoring)
	for _, b := range bundledskills.All() {
		if !gateOn(set, b.Gate) {
			continue
		}
		if (off && !b.SurvivesKillSwitch) || taken[b.Name] || (noDoctor && b.Name == "doctor") ||
			(noClaudeAPI && b.Name == bundledskills.ClaudeAPIName) || (noAuthoring && b.Name == "plugin-authoring") {
			continue
		}
		cp.skills = append(cp.skills, bundledSkill(b))
	}
	// Every bundled skill (these and those of withBundledSkills and
	// withWorkflows) after the others, in Claude Code's registration
	// order, then by name.
	sort.SliceStable(cp.skills, func(i, j int) bool {
		a, b := cp.skills[i], cp.skills[j]
		if shipped(a) != shipped(b) {
			return !shipped(a)
		}
		if !shipped(a) {
			return false
		}
		if ra, rb := bundledskills.Rank(a.Name), bundledskills.Rank(b.Name); ra != rb {
			return ra < rb
		}
		return a.Name < b.Name
	})
	return &cp
}

// withBundledSkills adds the bundled skills registered with
// extensions.RegisterBundledSkill that a session is offered (the
// Artifact and DesignSync companions, extensions/bundled.go; /code-review
// and /security-review, below), after the user's and the project's
// skills: a skill of the same name there wins, except over a bundled
// skill closed to repositories, which a project skill cannot take. The
// kill switch removes them all, as in Claude Code 2.1.337, but
// /security-review, a built-in command there, which stays typable but is
// hidden from the model.
func (m *Module) withBundledSkills(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off || sessionID == "" {
		return snap
	}
	off := bundledOff(m.sessionSettings(ctx, sessionID))
	list := extensions.OfferedBundledSkills(ctx, sessionID)
	if off {
		var builtins []extensions.Skill
		for _, b := range list {
			if b.Name == codereview.SecurityName {
				b.DisableModelInvocation = true
				builtins = append(builtins, b)
			}
		}
		list = builtins
	}
	if len(list) == 0 {
		return snap
	}
	cp := *snap
	cp.skills = nil
	closed := map[string]bool{}
	for _, b := range list {
		if b.ClosedToRepositories {
			closed[b.Name] = true
		}
	}
	taken := map[string]bool{}
	for _, sk := range snap.skills {
		if closed[sk.Name] && sk.Scope == extensions.ScopeProject {
			continue
		}
		taken[sk.Name] = true
		cp.skills = append(cp.skills, sk)
	}
	for _, b := range list {
		if !taken[b.Name] {
			cp.skills = append(cp.skills, b)
		}
	}
	sort.SliceStable(cp.skills, func(i, j int) bool { return cp.skills[i].Name < cp.skills[j].Name })
	return &cp
}

// shipped reports a skill sxh ships (scope or source bundled: the
// workflow-authoring skill is listed with scope user).
func shipped(sk extensions.Skill) bool {
	return sk.Scope == extensions.ScopeBundled || sk.Source == extensions.SourceBundled
}

// generated reports a skill of internal/bundledskills, whose prompt is
// rendered per session (renderBundled), not from a body or Prompt.
func generated(sk extensions.Skill) bool {
	if !sk.Bundled() || sk.Prompt != nil || sk.Body != "" {
		return false
	}
	_, ok := bundledskills.Lookup(sk.Name)
	return ok
}

// renderBundled renders a bundled skill's prompt for a session.
func (m *Module) renderBundled(ctx context.Context, sessionID string, snap *snapshot, sk extensions.Skill, arguments string) (string, bool) {
	b, ok := bundledskills.Lookup(sk.Name)
	if !ok {
		return "", false
	}
	if sk.Name == "plugin-authoring" && sessionID != "" && m.app != nil {
		// Loading the skill starts the watch on the session's dev-mods
		// folder (docs/mods/live-captures.md §1.3).
		m.app.ModsArmDevMods(ctx, sessionID)
	}
	env := bundledskills.Env{Args: arguments, Facts: m.bundledFacts(ctx, sessionID, snap)}
	if b.Shell {
		// The "!`git …`" lines of /commit and /pr run as the skill's own
		// Bash calls, checked against its allowed-tools; without a runner
		// (commands.render without run_shell) they stay as written.
		run := bundledShell(ctx)
		if cc, inCall := tools.CallFrom(ctx); run == nil && inCall && sessionID != "" {
			run = m.shellRunner(ctx, sessionID, cc.TurnID, cc.CallID, "skill:"+sk.Name, nil, sk.AllowedTools...)
		}
		if snap != nil {
			run = snap.shellFor(run)
		}
		if run != nil {
			env.Shell = func(template string) string {
				out, err := extensions.Render(template, "", run)
				if err != nil {
					return template
				}
				return out
			}
		}
	}
	return b.RenderWith(env), true
}

type bundledShellKey struct{}

// withBundledShell gives renderBundled the runner of a command render
// (commands.render with run_shell).
func withBundledShell(ctx context.Context, run extensions.ShellFunc) context.Context {
	return context.WithValue(ctx, bundledShellKey{}, run)
}

func bundledShell(ctx context.Context) extensions.ShellFunc {
	run, _ := ctx.Value(bundledShellKey{}).(extensions.ShellFunc)
	return run
}

// bundledTokens estimates a bundled skill's prompt (bytes/4), rendered
// without a session (no side effects: /debug's log is not turned on).
func bundledTokens(name string) int {
	b, ok := bundledskills.Lookup(name)
	if !ok {
		return 0
	}
	return (len(b.Prompt(bundledskills.Env{})) + 3) / 4
}

// bundledNotice is the notice Claude Code shows when the user runs the
// skill (onUserTypedArgs), "" when none.
func (m *Module) bundledNotice(ctx context.Context, sessionID string, snap *snapshot, name string) string {
	b, ok := bundledskills.Lookup(name)
	if !ok || b.TypedArgsHint == nil {
		return ""
	}
	return b.TypedArgsHint(bundledskills.Env{Facts: m.bundledFacts(ctx, sessionID, snap)})
}

// bundledFacts answers the bundled skills' questions for a session.
func (m *Module) bundledFacts(ctx context.Context, sessionID string, snap *snapshot) bundledskills.Facts {
	f := &facts{m: m, ctx: ctx, sessionID: sessionID, snap: snap}
	if sess, err := m.app.SessionGet(ctx, sessionID); err == nil {
		f.workspace = sess.WorkspacePath
	}
	return f
}

type facts struct {
	m         *Module
	ctx       context.Context
	sessionID string
	workspace string
	snap      *snapshot
}

func (f *facts) Workspace() string { return f.workspace }

// SessionID is the session (bundledskills.SessionFacts).
func (f *facts) SessionID() string { return f.sessionID }

// Terminal reports a session a terminal draws: not a -p run
// (bundledskills.TerminalFacts).
func (f *facts) Terminal() bool {
	if f.sessionID == "" || f.m.app == nil {
		return false
	}
	sess, err := f.m.app.SessionGet(f.ctx, f.sessionID)
	return err == nil && sess.Config[application.ConfigEntrypoint] != application.EntrypointHeadless
}

// HasSkill reports a bundled skill the session is offered
// (bundledskills.SkillFacts).
func (f *facts) HasSkill(name string) bool {
	if f.snap == nil {
		return false
	}
	for _, s := range f.snap.skills {
		if s.Name == name && shipped(s) {
			return true
		}
	}
	return false
}

func (f *facts) UserDir() string {
	if f.m.userDir != "" {
		return f.m.userDir
	}
	return sxhhome.Dir()
}

// GitRepo looks for .git from the workspace up.
func (f *facts) GitRepo() bool {
	dir := f.workspace
	for dir != "" {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return false
}

// MachineChecks are /doctor's machine checks (Claude Code 2.1.352,
// bundledskills.MachineFacts): the start time of the session's shell,
// the one the Bash tool runs, fastest of three `<shell> --version`.
func (f *facts) MachineChecks() []bundledskills.MachineCheck {
	configured := ""
	if f.m.cfg != nil {
		configured = f.m.cfg.Tools.Shell
	}
	sh := shellenv.Detect(configured, os.Getenv("SHELL"))
	if c, ok := bundledskills.ShellStartCheck(f.ctx, sh.Path); ok {
		return []bundledskills.MachineCheck{c}
	}
	return nil
}

// WorktreeHook: sxh runs no WorktreeCreate hooks (worktrees need git).
func (f *facts) WorktreeHook() bool { return false }

// AgentTool reports whether the session's model is offered the Agent
// tool (as /code-review's environment sees it).
func (f *facts) AgentTool() bool {
	if f.sessionID == "" {
		return true
	}
	return f.m.app.CodeReviewEnv(f.ctx, f.sessionID).Agent
}

func (f *facts) LoopFile() (bundledskills.LoopFile, bool) {
	return bundledskills.ReadLoopFile(bundledskills.LoopFilePaths(f.workspace, f.UserDir())...)
}

// RecurringExpiryDays is the scheduler's expiry of recurring schedules.
func (f *facts) RecurringExpiryDays() int {
	if d := f.m.cfg.Schedules.DefaultExpiry.D(); d > 0 {
		return int(d.Hours() / 24)
	}
	return bundledskills.DefaultRecurringExpiryDays
}

// debugTailBytes and stateTailBytes are Claude Code's nn and sn.
const (
	debugTailBytes = 65536
	stateTailBytes = 8192
)

// Debug turns the session's debug log on (~/.sxh/debug/<session>.txt)
// and describes it with the daemon's state.
func (f *facts) Debug() bundledskills.DebugLog {
	home := f.UserDir()
	d := bundledskills.DebugLog{Path: filepath.Join(home, sxhhome.DebugDir, f.sessionID+".txt")}
	wasOn, err := observability.EnableSessionDebug(f.sessionID, d.Path)
	d.WasOn = wasOn
	if err != nil {
		f.m.app.Logger().Warn("extensions: session debug log", "session", f.sessionID, "err", err)
	}
	d.Log = tailFile(d.Path, debugTailBytes)
	cfg := f.m.cfg
	d.DaemonLock = tailFile(cfg.Database.Path+".lock", stateTailBytes)
	d.DaemonStatus = bundledskills.FileTail{Missing: true}
	d.DaemonLogPath = filepath.Join(cfg.DataDir, sxhhome.DaemonLogFile)
	d.DaemonLog = tailFile(d.DaemonLogPath, debugTailBytes)
	d.RosterPath = filepath.Join(home, sxhhome.SessionsDir)
	d.JobsDir = filepath.Join(home, sxhhome.JobsDir)
	d.UserSettings = settings.ResolvePaths().User
	if f.workspace != "" {
		d.ProjectSettings = hooks.ProjectSettingsPath(f.workspace)
		d.LocalSettings = settings.LocalPath(f.workspace)
	}
	return d
}

// tailFile reads the last n bytes of a file.
func tailFile(path string, n int64) bundledskills.FileTail {
	fh, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return bundledskills.FileTail{Missing: true}
		}
		return bundledskills.FileTail{Err: err}
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return bundledskills.FileTail{Err: err}
	}
	off := max(st.Size()-n, 0)
	if _, err := fh.Seek(off, io.SeekStart); err != nil {
		return bundledskills.FileTail{Err: err}
	}
	b, err := io.ReadAll(io.LimitReader(fh, n))
	if err != nil {
		return bundledskills.FileTail{Err: err}
	}
	return bundledskills.FileTail{Content: string(b), Size: st.Size()}
}

// Claude Code 2.1.337's /code-review (alias /review,
// docs/cc-parity/code-review.md) and its built-in prompt command
// /security-review are bundled skills of the registry whose prompt is
// built for each run (internal/codereview): /code-review's depends on
// the session's model and effort, on how it reports (a forked subagent's
// reply, or the ReportFindings call in the conversation with
// SXH_REPORT_FINDINGS), on the level and findings limit typed last and on
// the repository's origin remote. None has a gate in Claude Code.
// /simplify is one of internal/bundledskills (its prompt is
// codereview.SimplifyPrompt's, golden-tested there).
func init() {
	for _, sk := range []extensions.Skill{
		{
			Name: codereview.Name, Description: codereview.Description, WhenToUse: codereview.WhenToUse,
			ArgumentHint: codereview.ArgumentHint, UserInvocable: true,
		},
		{
			// Claude Code's built-in prompt command /security-review.
			Name: codereview.SecurityName, Description: codereview.SecurityDescription,
			AllowedTools: codereview.SecurityAllowedTools, UserInvocable: true,
		},
	} {
		extensions.RegisterBundledSkill(extensions.BundledSkill{Skill: sk})
	}
}

// bundledInfo is what the "/" menu shows of a run-built bundled skill.
type bundledInfo struct {
	aliases []string
	menu    string
}

var bundledMenu = map[string]bundledInfo{
	codereview.Name:         {aliases: []string{codereview.Alias}, menu: codereview.MenuDescription},
	codereview.SecurityName: {},
}

// isBundled reports whether sk is a bundled skill whose prompt is built
// for each run (runBundled).
func isBundled(sk extensions.Skill) bool {
	_, ok := bundledMenu[sk.Name]
	return ok && sk.Scope == extensions.ScopeBundled
}

// runBuiltSkill finds a run-built bundled skill of the snapshot by its
// name or alias (/review is /code-review unless something else has that
// name).
func runBuiltSkill(snap *snapshot, name string) (extensions.Skill, bool) {
	if sk, ok := snap.skill(name); ok {
		return sk, isBundled(sk)
	}
	if _, ok := snap.command(name); ok {
		return extensions.Skill{}, false
	}
	for b, info := range bundledMenu {
		if slices.Contains(info.aliases, name) {
			if sk, ok := snap.skill(b); ok && isBundled(sk) {
				return sk, true
			}
		}
	}
	return extensions.Skill{}, false
}

// bundledRun is how a bundled skill runs now.
type bundledRun struct {
	prompt string
	fork   bool   // in a forked subagent
	effort string // the run's reasoning effort ("" = the session's)
	notice string // what the user is told (a reused level)
	format bool   // a foreground fork's result is formatted (/code-review)
	// review is a forked /code-review's second look and filter.
	review *codereview.Review
}

// runBundled builds a bundled skill's run for a session. typed is true
// when the user typed the command: what they typed is kept for the
// next run (Claude Code's onUserTypedArgs).
func (m *Module) runBundled(ctx context.Context, sessionID string, sk extensions.Skill, arguments string, typed bool) bundledRun {
	switch sk.Name {
	case codereview.Name:
		if typed {
			m.app.CodeReviewRemember(arguments)
		}
		env := m.app.CodeReviewEnv(ctx, sessionID)
		r := bundledRun{
			prompt: codereview.Prompt(arguments, env),
			fork:   env.Mode != codereview.ModeSpawn,
			effort: codereview.Effort(arguments, env),
			format: true,
		}
		if typed {
			r.notice = codereview.Notice(arguments, env)
		}
		if rv, ok := codereview.ReviewOf(arguments, env); ok && r.fork {
			r.review = &rv
		}
		return r
	}
	return bundledRun{}
}

// bundledInvocable is the "/" menu entry of a bundled skill.
func bundledInvocable(sk *extensions.Skill) invocable {
	info := bundledMenu[sk.Name]
	return invocable{skill: sk, info: dto.CommandInfo{
		Name: sk.Name, Kind: string(extensions.KindSkill), Description: sk.Description,
		ArgumentHint: sk.ArgumentHint, Scope: string(extensions.ScopeBundled), Source: extensions.SourceBundled,
		Aliases: info.aliases, MenuDescription: info.menu,
	}}
}

// renderRunBuilt fills commands.render for a run-built bundled skill: a
// forked run is started by skills.run; an inline one is a command turn.
func (m *Module) renderRunBuilt(ctx context.Context, sessionID string, snap *snapshot, sk extensions.Skill, arguments string, o RenderOptions, out *dto.CommandRender) error {
	if sk.Name == codereview.SecurityName {
		var run extensions.ShellFunc
		if o.RunShell {
			run = m.shellRunner(permissions.WithTrustedCommandGrants(ctx, sk.AllowedTools, sk.AllowedTools), sessionID, "", "", "command:"+sk.Name, &out.ShellRan)
		}
		out.Name, out.AllowedTools = sk.Name, sk.AllowedTools
		p, err := m.securityReview(ctx, sessionID, snap.shellFor(run))
		if err != nil {
			return renderError(ctx, err)
		}
		out.Prompt = p
		// Expansions are left to run without run_shell (none outside a
		// repository, nor under disableSkillShellExecution).
		out.ShellExpansion = !o.RunShell && !snap.noShell && extensions.HasShellExpansion(p)
		return nil
	}
	r := m.runBundled(ctx, sessionID, sk, arguments, o.Invocation)
	out.Name, out.Effort, out.Notice = sk.Name, r.effort, r.notice
	if r.fork && o.RunShell {
		out.Fork = true
		return nil
	}
	out.Prompt = r.prompt
	return nil
}

// securityReview is the /security-review prompt of a session (Claude
// Code's r4n): outside a git repository, what to tell the user;
// otherwise the template with its git commands run, and the reply rule.
// Arguments are not used, as in Claude Code.
func (m *Module) securityReview(ctx context.Context, sessionID string, run extensions.ShellFunc) (string, error) {
	cwd := ""
	if sess, err := m.app.SessionGet(ctx, sessionID); err == nil {
		cwd = application.SessionCwd(sess)
	}
	if !codereview.InGitRepo(cwd) {
		return codereview.SecurityNotRepo(cwd), nil
	}
	body, err := extensions.Render(codereview.SecurityTemplate, "", run)
	if err != nil {
		return "", err
	}
	return codereview.SecurityPrompt(body), nil
}

// runBundledFork is skills.run of a bundled skill: the review starts in
// a background subagent named after the skill (code-review,
// code-review-2, ...).
func (m *Module) runBundledFork(ctx context.Context, sessionID string, sk extensions.Skill, arguments string) (dto.SkillRun, error) {
	r := m.runBundled(ctx, sessionID, sk, arguments, false)
	if !r.fork {
		return dto.SkillRun{}, invalid("skill %q runs in the conversation; render it with commands.render and submit the prompt", sk.Name)
	}
	name := m.app.FreeSubagentName(ctx, sessionID, sk.Name)
	line := skillLine(sk.Name, arguments)
	if r.review != nil {
		m.expectReview(sessionID, name, *r.review)
	}
	res, err := m.app.RunSubagent(tools.WithCall(ctx, tools.CallContext{SessionID: sessionID, Tool: builtin.SkillToolName}), builtin.TaskRequest{
		Description: line, TypedLine: line, Name: name, Prompt: r.prompt, Effort: r.effort, Background: !skillForeground(ctx), Skill: sk.Name,
	})
	if err != nil || res.IsError {
		m.dropExpectedReview(sessionID, name)
	}
	if err != nil {
		return dto.SkillRun{}, err
	}
	if res.IsError {
		return dto.SkillRun{}, conflict("%s", res.Output)
	}
	out := dto.SkillRun{Name: name}
	out.ChildSessionID, _ = res.Data["child_session_id"].(string)
	out.ChildTurnID, _ = res.Data["child_turn_id"].(string)
	if bg, _ := res.Data["background"].(bool); !bg {
		// Background tasks are disabled: the review ran in the
		// foreground, and its result is shown formatted (Claude Code's
		// formatForegroundForkResult).
		out.Result = foregroundText(res.Output)
		if skillRaw(ctx) {
			// Print mode's text and json output: the filtered list as the
			// reviewer wrote it (live 2.1.354).
			m.takeAllHidden(out.ChildSessionID)
			out.Result = strings.TrimPrefix(out.Result, codereview.SecondLookNotFinished+"\n\n")
		} else if r.format {
			out.Result = codereview.FormatReviewResult(out.Result, m.takeAllHidden(out.ChildSessionID))
		}
	}
	if err := m.app.Events().Durable(context.WithoutCancel(ctx), sessionID, EventSkillLoaded, map[string]any{
		"name": sk.Name, "context": "fork", "child_session_id": out.ChildSessionID,
	}); err != nil {
		m.app.Logger().Warn("extensions: skill.loaded not recorded", "err", err)
	}
	return out, nil
}

// loadBundled is the Skill tool's load of a bundled skill: inline, the
// prompt follows "Launching skill:"; forked, the review runs in a
// foreground subagent whose result is the tool's (Claude Code formats a
// forked result only for a command the user ran in the foreground).
func (l *skillLoader) loadBundled(ctx context.Context, sk extensions.Skill, arguments string) builtin.LoadedSkill {
	out := builtin.LoadedSkill{Name: sk.Name, Source: "bundled:" + sk.Name, AllowedTools: len(sk.AllowedTools)}
	if sk.Name == codereview.SecurityName {
		cc, inCall := tools.CallFrom(ctx)
		var run extensions.ShellFunc
		if inCall && l.sessionID != "" {
			run = l.m.shellRunner(permissions.WithTrustedCommandGrants(ctx, sk.AllowedTools, sk.AllowedTools), l.sessionID, cc.TurnID, cc.CallID, "skill:"+sk.Name, nil)
		}
		p, err := l.m.securityReview(ctx, l.sessionID, l.snap.shellFor(run))
		if err != nil {
			res := tools.Result{Output: err.Error(), IsError: true}
			out.Result = &res
			return out
		}
		out.Prompt = p
		if inCall && l.sessionID != "" {
			out.Followup = p
		}
		return out
	}
	r := l.m.runBundled(ctx, l.sessionID, sk, arguments, false)
	out.Prompt = r.prompt
	cc, inCall := tools.CallFrom(ctx)
	if r.fork && inCall {
		req := builtin.TaskRequest{
			Description: skillLine(sk.Name, arguments), Prompt: r.prompt, Effort: r.effort, Skill: sk.Name,
		}
		if l.m.forksInBackground(ctx, l.sessionID) {
			req.Background, req.Name = true, l.m.app.FreeSubagentName(ctx, l.sessionID, sk.Name)
		}
		res, err := l.m.app.RunSubagent(ctx, req)
		if err != nil {
			res = tools.Result{Output: fmt.Sprintf("skill %s: %v", sk.Name, err), IsError: true}
		}
		if res.Data == nil {
			res.Data = map[string]any{}
		}
		if bg, _ := res.Data["background"].(bool); bg && !res.IsError {
			res.Output = forkedSkillLaunched(sk.Name, "", req.Name)
		} else {
			res = forkedSkillResult(sk.Name, "", res)
		}
		res.Data["name"], res.Data["context"] = sk.Name, "fork"
		out.Result = &res
		return out
	}
	l.m.setTurnEffort(cc.TurnID, r.effort)
	if inCall && l.sessionID != "" {
		out.Followup = r.prompt
	}
	return out
}

// foregroundText is the final text of a subagent that ran in the
// foreground: its notes and its report without the hand-back frame,
// "Command completed" when it returned none (Claude Code's lao).
func foregroundText(output string) string {
	if output = agentReportText(output); strings.TrimSpace(output) == "" {
		return "Command completed"
	}
	return output
}

// agentReportText is the text of an Agent result a person or a forked
// skill's caller reads: without the hand-back frame and the trailer, ""
// for a subagent that wrote nothing.
func agentReportText(output string) string {
	if p, ok := handback.Parse(output); ok {
		return p.Text()
	}
	return output
}
