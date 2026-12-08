package extmodule

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

const keyDisableBundledSkills = "disableBundledSkills"

// withBundledSkills adds the bundled skills a session is offered
// (extensions/bundled.go) to its snapshot, after the user's and the
// project's skills: a skill of the same name there wins, except over a
// bundled skill closed to repositories, which a project skill cannot
// take. disableBundledSkills and CLAUDE_CODE_DISABLE_BUNDLED_SKILLS
// remove them all, as in Claude Code 2.1.337; /security-review, a
// built-in command there, stays typable but is hidden from the model.
func (m *Module) withBundledSkills(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off || sessionID == "" {
		return snap
	}
	off := bundledOff()
	if s := m.sessionSettings(ctx, sessionID); s != nil && !off {
		off, _ = s.Bool(keyDisableBundledSkills)
	}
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

func bundledOff() bool {
	switch strings.ToLower(strings.TrimSpace(envx.Get("CLAUDE_CODE_DISABLE_BUNDLED_SKILLS"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Claude Code 2.1.337's /code-review (alias /review), /simplify
// (docs/cc-parity/code-review.md) and its built-in prompt command
// /security-review are bundled skills of the registry whose prompt is
// built for each run (internal/codereview): /code-review's depends on
// the session's model and effort, on how it reports (a forked subagent's
// reply, or the ReportFindings call in the conversation with
// SXH_REPORT_FINDINGS), on the level and findings limit typed last and on
// the repository's origin remote. None has a gate in Claude Code.
func init() {
	for _, sk := range []extensions.Skill{
		{
			Name: codereview.Name, Description: codereview.Description, WhenToUse: codereview.WhenToUse,
			ArgumentHint: codereview.ArgumentHint, UserInvocable: true,
		},
		{
			Name: codereview.SimplifyName, Description: codereview.SimplifyDescription,
			ArgumentHint: codereview.SimplifyArgumentHint, UserInvocable: true,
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
	codereview.SimplifyName: {menu: codereview.SimplifyMenuDescription},
	codereview.SecurityName: {},
}

// isBundled reports whether sk is a bundled skill whose prompt is built
// for each run (runBundled).
func isBundled(sk extensions.Skill) bool {
	_, ok := bundledMenu[sk.Name]
	return ok && sk.Scope == extensions.ScopeBundled
}

// bundledSkill finds a run-built bundled skill of the snapshot by its
// name or alias (/review is /code-review unless something else has that
// name).
func bundledSkill(snap *snapshot, name string) (extensions.Skill, bool) {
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
		return r
	case codereview.SimplifyName:
		env := m.app.CodeReviewEnv(ctx, sessionID)
		return bundledRun{prompt: codereview.SimplifyPrompt(arguments, env.Agent)}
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

// renderBundled fills commands.render for a bundled skill: a forked run
// is started by skills.run; an inline one is a command turn.
func (m *Module) renderBundled(ctx context.Context, sessionID string, snap *snapshot, sk extensions.Skill, arguments string, o RenderOptions, out *dto.CommandRender) error {
	if sk.Name == codereview.SecurityName {
		var run extensions.ShellFunc
		if o.RunShell {
			run = m.shellRunner(permissions.WithCommandGrants(ctx, sk.AllowedTools), sessionID, "", "", "command:"+sk.Name, &out.ShellRan)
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
	line := "/" + sk.Name
	if a := strings.TrimSpace(arguments); a != "" {
		line += " " + a
	}
	res, err := m.app.RunSubagent(tools.WithCall(ctx, tools.CallContext{SessionID: sessionID, Tool: builtin.SkillToolName}), builtin.TaskRequest{
		Description: line, Name: name, Prompt: r.prompt, Effort: r.effort, Background: true,
	})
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
		if r.format {
			out.Result = codereview.FormatForkResult(out.Result, "")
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
	out := builtin.LoadedSkill{Name: sk.Name, Source: "bundled:" + sk.Name}
	if sk.Name == codereview.SecurityName {
		cc, inCall := tools.CallFrom(ctx)
		var run extensions.ShellFunc
		if inCall && l.sessionID != "" {
			run = l.m.shellRunner(permissions.WithCommandGrants(ctx, sk.AllowedTools), l.sessionID, cc.TurnID, cc.CallID, "skill:"+sk.Name, nil)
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
		res, err := l.m.app.RunSubagent(ctx, builtin.TaskRequest{
			Description: "skill " + sk.Name, Prompt: r.prompt, Effort: r.effort,
		})
		if err != nil {
			res = tools.Result{Output: fmt.Sprintf("skill %s: %v", sk.Name, err), IsError: true}
		}
		if res.Data == nil {
			res.Data = map[string]any{}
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
// foreground: its result without sxh's footer line, "Command completed"
// when it returned none (Claude Code's lao).
func foregroundText(output string) string {
	if i := strings.LastIndex(output, "\n\n[subagent session "); i >= 0 {
		output = output[:i]
	}
	if strings.TrimSpace(output) == "" || output == "(the subagent returned no text)" {
		return "Command completed"
	}
	return output
}
