package extmodule

import (
	"context"
	"sort"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/workflow"
)

// SourceWorkflow is the source of a named workflow's command, and
// SourceBundled that of the bundled workflow-authoring skill (Claude
// Code's "bundled").
const (
	SourceWorkflow = "workflow"
	SourceBundled  = "bundled"
)

// withWorkflows adds a session's workflow extensions to its view: the
// bundled workflow-authoring skill and each named workflow as /name
// (Claude Code 2.1.337's workflow commands, kind "workflow"). A name
// taken by a command or skill stays theirs.
func (m *Module) withWorkflows(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off || m.app == nil {
		return snap
	}
	named, bundled, ok := m.app.WorkflowExtras(ctx, sessionID)
	if !ok {
		return snap
	}
	cp := *snap
	taken := map[string]bool{}
	for _, c := range snap.commands {
		taken[c.Name] = true
	}
	for _, s := range snap.skills {
		// A bundled skill gives its name up (Claude Code lists the
		// workflows before the bundled skills; withBundled drops it).
		if !shipped(s) {
			taken[s.Name] = true
		}
	}
	if bundled && !taken[workflow.AuthoringSkill] {
		cp.skills = append(append([]extensions.Skill(nil), snap.skills...), extensions.Skill{
			Name: workflow.AuthoringSkill, Description: workflow.AuthoringSkillDescription,
			MenuDescription: workflow.AuthoringSkillMenuDescription,
			UserInvocable:   true, Source: SourceBundled, Scope: extensions.ScopeBundled,
			Body: workflow.AuthoringReference(),
		})
		sort.SliceStable(cp.skills, func(i, j int) bool { return cp.skills[i].Name < cp.skills[j].Name })
		taken[workflow.AuthoringSkill] = true
	}
	added := false
	cmds := append([]extensions.Command(nil), snap.commands...)
	for _, n := range named {
		if taken[n.Name] || (n.Source == "built-in" && !bundled) {
			continue
		}
		cmds = append(cmds, workflowCommand(n))
		added = true
	}
	if added {
		sort.SliceStable(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
		cp.commands = cmds
	}
	return &cp
}

// workflowCommand is a named workflow as a /name command. A workflow
// that ships with sxh is listed with the bundled skills (Claude Code
// 2.1.341 shows /deep-research among them, in /help's Commands tab); a
// saved one is the user's. Its whenToUse follows its description in the
// model's skill listing (2.1.358: `- <name>: <description> -
// <whenToUse>`).
func workflowCommand(n workflow.Named) extensions.Command {
	scope := extensions.ScopeUser
	if n.Source == "built-in" {
		scope = extensions.ScopeBundled
	}
	return extensions.Command{
		Name: n.Name, Description: n.Description, WhenToUse: n.WhenToUse, Kind: extensions.KindCommand, Source: SourceWorkflow,
		Scope: scope, Path: n.FilePath, Body: n.Script, DisableModelInvocation: n.DisableModelInvocation,
		Prompt: func(arguments string) string {
			return workflow.CommandPrompt(n.Name, n.Description, n.WhenToUse, n.Phases, arguments, true)
		},
	}
}
