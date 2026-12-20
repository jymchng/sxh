package bundledskills

// The Artifact and DesignSync companions: Claude Code 2.1.337's
// artifact-design and artifact-diagramming, and design-sync (its
// converter scripts from 2.1.351, its texts the last claude.ai/design
// flow, 2.1.348: 2.1.349 publishes to Design System artifacts on
// claude.ai instead, D349-52), copied from its binary and adapted only
// where sxh's backend differs (skills/*: the
// artifact database in place of the artifact-capabilities skill; the
// local design store in place of claude.ai/design). The application
// registers them with their gates (internal/application/pages.go,
// design.go) through extensions.RegisterBundledSkill.

import (
	"embed"
	"io/fs"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
)

// files are the companions' folders (the same embedded tree as texts).
//
//go:embed skills
var files embed.FS

func skill(name string) extensions.Skill {
	doc, err := fs.ReadFile(files, "skills/"+name+"/SKILL.md")
	if err != nil {
		panic("bundledskills: " + name + ": " + err.Error())
	}
	fm, body := extensions.ParseFrontmatter(string(doc))
	return extensions.Skill{
		Name: name, Description: fm.Get("description"), WhenToUse: fm.Get("when_to_use"),
		UserInvocable: true, Body: strings.TrimLeft(body, " \t\r\n"),
	}
}

func folder(name string) fs.FS {
	sub, err := fs.Sub(files, "skills/"+name)
	if err != nil {
		panic(err)
	}
	return sub
}

// ArtifactDesign is Claude Code's artifact-design: the model loads it
// before writing an artifact; not a slash command.
func ArtifactDesign() extensions.Skill {
	s := skill("artifact-design")
	s.UserInvocable, s.ClosedToRepositories = false, true
	body := s.Body
	s.Prompt = func(string) string { return body }
	return s
}

// ArtifactDiagramming is Claude Code's artifact-diagramming.
func ArtifactDiagramming() extensions.Skill {
	s := skill("artifact-diagramming")
	s.ClosedToRepositories = true
	body := s.Body
	s.Prompt = func(string) string { return body }
	return s
}

// DesignSyncFiles is the folder of design-sync (SKILL.md, the
// storybook and non-storybook sub-skills and the converter scripts).
func DesignSyncFiles() fs.FS { return folder("design-sync") }

// DesignSync is Claude Code's /design-sync: run by the user only, with
// the hint block Claude Code appends.
func DesignSync() extensions.Skill {
	s := skill("design-sync")
	s.ArgumentHint = `[<project hint, e.g. "Acme DS">]`
	s.DisableModelInvocation = true
	body := s.Body
	s.Prompt = func(args string) string {
		if a := strings.TrimSpace(args); a != "" {
			return body + "\n\n## Hint\n\n```\n" + a + "\n```"
		}
		return body
	}
	return s
}
