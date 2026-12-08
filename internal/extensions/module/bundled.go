package extmodule

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/bundledskills"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Bundled skills (internal/bundledskills): the skills that ship with
// sxh, listed with scope "bundled" by commands.list and skills.list,
// offered to the model like Claude Code 2.1.337's (those without
// disable-model-invocation), and rendered per invocation.
//
// As in Claude Code a bundled skill wins over a user, project or plugin
// skill of the same name. disableBundledSkills (settings) or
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
		AllowedTools: b.AllowedTools, DisableModelInvocation: b.DisableModelInvocation, UserInvocable: true,
		Scope: extensions.ScopeBundled, Source: extensions.SourceBundled,
		MenuDescription: b.MenuDescription, Aliases: b.Aliases,
	}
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

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// withBundled returns the session's view with the bundled skills: after
// the user, project and plugin skills, in Claude Code's registration
// order; a skill of the same name is dropped (reported as shadowed).
func (m *Module) withBundled(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off {
		return snap
	}
	off := bundledOff(m.sessionSettings(ctx, sessionID))
	var add []extensions.Skill
	names := map[string]bool{}
	for _, b := range bundledskills.All() {
		if off && !b.SurvivesKillSwitch {
			continue
		}
		add = append(add, bundledSkill(b))
		names[b.Name] = true
	}
	if len(add) == 0 {
		return snap
	}
	cp := *snap
	cp.skills = make([]extensions.Skill, 0, len(snap.skills)+len(add))
	cp.problems = append([]extensions.Problem(nil), snap.problems...)
	for _, s := range snap.skills {
		if names[s.Name] {
			cp.problems = append(cp.problems, extensions.Problem{Path: s.Path, Message: "skill \"" + s.Name + "\" is shadowed by the bundled skill of the same name"})
			continue
		}
		cp.skills = append(cp.skills, s)
	}
	cp.skills = append(cp.skills, add...)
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
// Artifact and DesignSync companions, extensions/bundled.go), after the
// user's and the project's skills: a skill of the same name there wins,
// except over a bundled skill closed to repositories, which a project
// skill cannot take. The kill switch removes them all.
func (m *Module) withBundledSkills(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off || sessionID == "" || bundledOff(m.sessionSettings(ctx, sessionID)) {
		return snap
	}
	list := extensions.OfferedBundledSkills(ctx, sessionID)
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
	return b.Render(arguments, m.bundledFacts(ctx, sessionID, snap)), true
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

// WorktreeHook: sxh runs no WorktreeCreate hooks (worktrees need git).
func (f *facts) WorktreeHook() bool { return false }

// AgentTool: every sxh session's model has the Agent tool.
func (f *facts) AgentTool() bool { return true }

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
