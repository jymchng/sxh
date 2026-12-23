package bundledskills

import (
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/codereview"
)

// The skills whose prompt is a fixed text, as Claude Code 2.1.337
// registers them (bundle: Xu({...}) per skill).

func dataviz() Skill {
	return Skill{
		Name:            "dataviz",
		MenuDescription: "Chart and dashboard design guidance",
		Description:     "Use this skill whenever you are about to create ANY chart, graph, plot, dashboard, or data visualization, in ANY output medium — an HTML or React artifact, inline SVG, plotting code in any library (matplotlib, plotly, d3, Recharts, …), an image/PNG you will render and upload, or a chart shared into Slack. Read it BEFORE writing the first line of chart code, choosing chart colors, building a stat tile / meter / KPI row, or laying out a dashboard. When the destination is a first-party document connector (host-designated, never self-described) that renders live charts, hand it the rows (inline, or as an uploaded data file the chart cites) rather than a rendered PNG/SVG — a picture of a chart loses hover, data inspection and per-value comments. Produces visualizations that read as one system — elegant, accessible, consistent in light and dark — using a brand-neutral placeholder palette you swap for your own. Teaches a design-system-agnostic method: a form heuristic, a color formula with a runnable validator, mark specs, and interaction rules. A validated default palette is documented in `references/palette.md` — swap that file's values for your brand's. Triggers on: \"chart\", \"graph\", \"plot\", \"data viz\", \"visualization\", \"dashboard\", \"analytics\", \"visualize data\", \"categorical colors\", \"sequential / diverging palette\", \"stat tile\", \"sparkline\", \"heatmap\", \"legend\", \"axis\", \"tooltip\", \"chart colors\", \"color by series\".",
		Files:           "dataviz/files",
		Prompt:          func(e Env) string { return withRequest(text("dataviz/prompt.md"), e.Args) },
	}
}

func verify() Skill {
	return Skill{
		Name:            "verify",
		MenuDescription: "Try your change and report if it works",
		Description:     "Verify that a code change actually does what it's supposed to by exercising it end-to-end and observing behavior — drive the affected flow, not just tests or typecheck. Run before committing nontrivial changes; bootstraps this repo's project verify skill if none exists yet. Don't invoke it on a diff that only touches tests, docs, or other code with no runtime surface to drive (a change to product source always has one) — there's nothing to observe.",
		// Claude Code passes a function (()=>!Vxi()), which its
		// registration turns into true.
		DisableModelInvocation: true,
		Files:                  "verify/files",
		Prompt:                 func(e Env) string { return withRequest(text("verify/prompt.md"), e.Args) },
	}
}

func run() Skill {
	return Skill{
		Name:            "run",
		MenuDescription: "Launch this project’s app to see your change working",
		Description:     "Launch and drive this project's app to see a change working. Use when asked to run, start, or screenshot the app, or to confirm a change works in the real app (not just tests). First looks for a project skill that already covers launching the app; otherwise falls back to built-in patterns per project type (CLI, server, TUI, Electron, browser-driven, library).",
		Files:           "run/files",
		Prompt:          func(e Env) string { return withRequest(text("run/prompt.md"), e.Args) },
	}
}

func runSkillGenerator() Skill {
	return Skill{
		Name:                   "run-skill-generator",
		MenuDescription:        "Create a skill that knows how to run this project’s app",
		Description:            "Author or improve the run-<unit> skill - a per-project skill that tells agents how to build, launch, and drive this project's app. Use when the user asks to set up the project, get it running, write run instructions, or verify build/run steps work from a clean environment.",
		DisableModelInvocation: true,
		Files:                  "run-skill-generator/files",
		Prompt:                 func(e Env) string { return withRequest(text("run-skill-generator/prompt.md"), e.Args) },
	}
}

func simplify() Skill {
	return Skill{
		Name:            codereview.SimplifyName,
		MenuDescription: codereview.SimplifyMenuDescription,
		Description:     codereview.SimplifyDescription,
		ArgumentHint:    codereview.SimplifyArgumentHint,
		// The prompt is internal/codereview's (its templates share
		// /code-review's review angles): the 4-agent fan-out needs the
		// Agent tool; without it the single-pass inline text.
		Prompt: func(e Env) string {
			return codereview.SimplifyPrompt(e.Args, e.Facts == nil || e.Facts.AgentTool())
		},
	}
}

func batch() Skill {
	return Skill{
		Name:                   "batch",
		MenuDescription:        "Plan a large change; background agents each open a PR",
		Description:            "Research and plan a large-scale change, then execute it in parallel across 5–30 isolated worktree agents that each open a PR.",
		WhenToUse:              "Use when the user wants to make a sweeping, mechanical change across many files (migrations, refactors, bulk renames) that can be decomposed into independent parallel units.",
		ArgumentHint:           "<instruction>",
		DisableModelInvocation: true,
		Prompt: func(e Env) string {
			instr := strings.TrimSpace(e.Args)
			if instr == "" {
				return text("batch/usage.md")
			}
			git := e.Facts == nil || e.Facts.GitRepo()
			vcs := ""
			if !git {
				if !e.Facts.WorktreeHook() {
					return text("batch/novcs.md")
				}
				vcs = text("batch/hookvcs.md")
			}
			return strings.NewReplacer("{{ARGS}}", instr, "{{VCS}}", vcs).Replace(text("batch/prompt.md"))
		},
	}
}

func fewerPermissionPrompts() Skill {
	return Skill{
		Name:            "fewer-permission-prompts",
		MenuDescription: "Pre-approve safe read-only commands based on your usage",
		Description:     "Scan your transcripts for common read-only Bash and MCP tool calls, then add a prioritized allowlist to project .sxh/settings.json to reduce permission prompts.",
		Prompt: func(e Env) string {
			out := text("fewer-permission-prompts/prompt.md")
			if e.Args != "" {
				out += "\n\n## Additional instructions from the user\n\n" + e.Args
			}
			return out
		},
	}
}

func doctor() Skill {
	return Skill{
		Name:                   "doctor",
		Aliases:                []string{"checkup"},
		MenuDescription:        "Health-check your setup and fix issues: installation, unused extensions, duplicated or bloated memory files, slow hooks, updates, permissions",
		Description:            "Health-check the user's sxh setup and fix issues: diagnose installation health — what the `sxh doctor` terminal diagnostics cover — from local data (duplicate or leftover installs, PATH, unparseable settings files, broken or colliding agent definitions, skills whose frontmatter fails to parse); find unused skills, MCP servers, and plugins versus their context cost and disable dead weight; deduplicate local CLAUDE.md files against checked-in ones; trim checked-in CLAUDE.md files by cutting content a session could derive from the codebase (directory layouts, tech-stack lists, architecture overviews) while keeping gotchas, rationale, and non-standard conventions; migrate always-loaded CLAUDE.md guidance into lazy skills and nested CLAUDE.md files; flag slow hooks and context-heavy extensions; check the installed version is current; make auto mode the default permission mode; and pre-approve frequently denied read-only commands. Use when the user asks for a doctor run, checkup, audit, tune-up, or cleanup of their sxh setup or configuration.",
		ArgumentHint:           "[prompt-audit [<path>]]",
		DisableModelInvocation: true,
		SurvivesKillSwitch:     true,
		TypedArgsHint:          func(Env) string { return "/status checks your setup if the model can't be reached" },
		Prompt: func(e Env) string {
			// "prompt-audit" hands off to the claude-api skill: its
			// prompt for the request (with no path, Claude Code's scope
			// of the session's configuration), or Claude Code's text
			// when the session has no claude-api skill.
			if first, rest, _ := strings.Cut(strings.TrimSpace(e.Args), " "); first == "prompt-audit" {
				if sf, ok := e.Facts.(SkillFacts); !ok || !sf.HasSkill(ClaudeAPIName) {
					return text("doctor/prompt-audit.md")
				}
				args := strings.TrimSpace(e.Args)
				if strings.TrimSpace(rest) == "" {
					args = "prompt-audit\n\n" + text("doctor/prompt-audit-scope.md")
				}
				return claudeAPI().Render(args, e.Facts)
			}
			out := text("doctor/prompt.md")
			if mf, ok := e.Facts.(MachineFacts); ok {
				out = withMachineChecks(out, mf.MachineChecks())
			}
			if e.Args != "" {
				out += "\n\n## Additional instructions from the user\n\n" + e.Args
			}
			return out
		},
	}
}

func updateConfig() Skill {
	return Skill{
		Name:            "update-config",
		MenuDescription: "Change settings: hooks, permissions, environment variables",
		Description:     "Use this skill to configure the sxh harness via settings.json. Automated behaviors (\"from now on when X\", \"each time X\", \"whenever X\", \"before/after X\") require hooks configured in settings.json - the harness executes these, not Claude, so memory/preferences cannot fulfill them. Also use for: permissions (\"allow X\", \"add permission\", \"move permission to\"), auto mode (\"where do I manage approvals\"), env vars (\"set X=Y\"), hook troubleshooting, or any change to settings.json/settings.local.json. Examples: \"allow npm commands\", \"add bq permission to global settings\", \"set DEBUG=true\", \"when claude stops show X\". For simple settings like theme/model, suggest the /config command.",
		AllowedTools:    []string{"Read"},
		// Claude Code 2.1.354 sends the whole schema inline to a -p run,
		// and in a terminal the list of the keys, whose schemas are files.
		Files: "update-config/files", TerminalFiles: true,
		Prompt: func(e Env) string {
			if rest, ok := strings.CutPrefix(e.Args, "[hooks-only]"); ok {
				out := text("update-config/hooks-only.md")
				if task := strings.TrimSpace(rest); task != "" {
					out += "\n\n## Task\n\n" + task
				}
				return out
			}
			out := text("update-config/prompt.md")
			if e.Dir != "" {
				// The settings schema is in the skill's files, one file
				// per key (schema/<key>.json).
				out += text("update-config/all-settings.md")
			} else {
				out += "\n\n## Full Settings JSON Schema\n\n```json\n" + fullSchema() + "\n```"
			}
			if e.Args != "" {
				out += "\n\n## User Request\n\n" + e.Args
			}
			return out
		},
	}
}

// fullSchema is the settings schema as one JSON object, from the
// per-key files (in Claude Code's key order, which all-settings.md
// lists).
func fullSchema() string {
	var keys []string
	for _, line := range strings.Split(text("update-config/all-settings.md"), "\n") {
		if k, _, ok := strings.Cut(strings.TrimPrefix(line, "- "), ": "); ok && strings.HasPrefix(line, "- ") {
			keys = append(keys, k)
		}
	}
	var b strings.Builder
	b.WriteString("{\n  \"$schema\": \"https://json-schema.org/draft/2020-12/schema\",\n  \"type\": \"object\",\n  \"properties\": {")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(",")
		}
		v := text("update-config/files/schema/" + filepath.ToSlash(k) + ".json")
		b.WriteString("\n    " + quoteJSON(k) + ": " + strings.ReplaceAll(v, "\n", "\n    "))
	}
	b.WriteString("\n  },\n  \"additionalProperties\": {}\n}")
	return b.String()
}

func quoteJSON(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}
