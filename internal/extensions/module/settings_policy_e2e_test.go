package extmodule_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

// ccHook is a settings-file hooks entry in Claude Code's format.
func ccHook(command string) []map[string]any {
	return []map[string]any{{"matcher": "", "hooks": []map[string]any{{"type": "command", "command": command}}}}
}

// TestHookSettingsPolicies: disableAllHooks and allowManagedHooksOnly
// decide which hooks run, as in Claude Code 2.1.337. disableAllHooks in
// the project settings leaves only the managed hooks; allowManagedHooksOnly
// in the managed settings does the same (user, project, daemon-config
// and plugin hooks are ignored); disableAllHooks in the managed settings
// turns every hook off. hooks.list shows the hooks that run.
func TestHookSettingsPolicies(t *testing.T) {
	cases := []struct {
		name            string
		project, manage map[string]any
		want            []string // scopes of the hooks that ran
		// hooks_state: disabled, managed_only.
		disabled    string
		managedOnly bool
	}{
		{name: "none", want: []string{"managed", "plugin", "project", "user", "user"}},
		{name: "project-disableAllHooks", project: map[string]any{"disableAllHooks": true}, want: []string{"managed"}, disabled: "settings"},
		{name: "managed-allowManagedHooksOnly", manage: map[string]any{"allowManagedHooksOnly": true}, want: []string{"managed"}, managedOnly: true},
		{name: "managed-strict-hooks", manage: map[string]any{"strictPluginOnlyCustomization": []string{"hooks"}}, want: []string{"managed", "plugin"}},
		{name: "managed-disableAllHooks", manage: map[string]any{"disableAllHooks": true}, want: nil, disabled: "managed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			managed := filepath.Join(dir, "managed-settings.json")
			user := filepath.Join(dir, "user-settings.json")
			// Distinct commands: identical ones would run once (Claude
			// Code's deduplication).
			mdoc := map[string]any{"hooks": map[string]any{"UserPromptSubmit": ccHook("true managed")}}
			for k, v := range tc.manage {
				mdoc[k] = v
			}
			pdoc := map[string]any{"hooks": map[string]any{"UserPromptSubmit": ccHook("true project")}}
			for k, v := range tc.project {
				pdoc[k] = v
			}
			writeFile(t, managed, mustJSON(mdoc))
			writeFile(t, user, mustJSON(map[string]any{"hooks": map[string]any{"UserPromptSubmit": ccHook("true user")}}))
			t.Setenv(settings.EnvManagedFile, managed)
			t.Setenv(settings.EnvUserFile, user)

			e := fullEnv(t, map[string]string{
				".sxh/settings.json":                 mustJSON(pdoc),
				"~/plugins/hooky/plugin.json":        `{"name":"hooky"}`,
				"~/plugins/hooky/hooks/hooks.json":   mustJSON(map[string]any{"hooks": map[string]any{"UserPromptSubmit": ccHook("true plugin")}}),
				"~/plugins/hooky/commands/unused.md": "x\n",
			}, func(c *config.Config) {
				c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: "true"})
			})
			ctx := context.Background()
			if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
				t.Fatal(err)
			}
			sid := e.session(e.c, "admin")
			if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "hooky", Scope: "user"}); err != nil {
				t.Fatal(err)
			}
			hl, err := e.c.HooksList(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			var listed []string
			for _, h := range hl.Hooks {
				listed = append(listed, h.Scope)
			}
			sort.Strings(listed)
			if strings.Join(listed, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("hooks.list scopes = %v, want %v", listed, tc.want)
			}
			// Every configured hook is counted, whether it runs or not.
			if hl.Disabled != tc.disabled || hl.ManagedOnly != tc.managedOnly || hl.Configured != 5 {
				t.Fatalf("hooks.list state disabled %q managed_only %v configured %d", hl.Disabled, hl.ManagedOnly, hl.Configured)
			}
			for _, h := range hl.Hooks {
				if h.Type != "command" {
					t.Fatalf("hook type %q", h.Type)
				}
			}

			e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
			if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
				t.Fatalf("turn = %+v", tr)
			}
			var ran []string
			for _, ev := range e.events(sid, "hook.executed") {
				ran = append(ran, ev["scope"].(string))
			}
			sort.Strings(ran)
			if strings.Join(ran, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("hooks that ran = %v, want %v", ran, tc.want)
			}
		})
	}
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSkillOverridesAndShell: skillOverrides, skillListingMaxDescChars
// and disableSkillShellExecution of the project settings (Claude Code
// 2.1.337). "name-only" lists the skill without its description;
// "user-invocable-only" hides it from the listing and the skill tool but
// keeps /name; "off" hides it from both. Descriptions are cut at the
// cap with "…". Shell expansions of skills and commands become Claude
// Code's placeholder and nothing runs.
func TestSkillOverridesAndShell(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("word ", 20)
	e := fullEnv(t, map[string]string{
		".sxh/settings.json": mustJSON(map[string]any{
			"skillOverrides": map[string]string{
				"quiet": "name-only", "manual": "user-invocable-only", "gone": "off", "plain": "on",
				"hooky:tool": "off",
			},
			"skillListingMaxDescChars":   30,
			"disableSkillShellExecution": true,
		}),
		"~/skills/plain/SKILL.md":  "---\ndescription: " + long + "\n---\nPLAIN-BODY\n",
		"~/skills/quiet/SKILL.md":  "---\ndescription: QUIET-DESC\n---\nQUIET-BODY\n",
		"~/skills/manual/SKILL.md": "---\ndescription: MANUAL-DESC\n---\nMANUAL-BODY !`echo SHELL-RAN`\n",
		"~/skills/gone/SKILL.md":   "---\ndescription: GONE-DESC\n---\nGONE-BODY\n",
		"~/commands/sh.md":         "Status:\n```!\necho SHELL-RAN\n```\n",
		// A plugin's skills follow the plugin: an override does not
		// apply to them.
		"~/plugins/hooky/plugin.json":          `{"name":"hooky"}`,
		"~/plugins/hooky/skills/tool/SKILL.md": "---\ndescription: PLUGIN-DESC\n---\nPLUGIN-BODY\n",
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "hooky", Scope: "user"}); err != nil {
		t.Fatal(err)
	}

	sk := skillMap(t, e, sid)
	if s := sk["quiet"]; s.Override != "name-only" || !s.ModelInvocable || !s.UserInvocable {
		t.Fatalf("quiet = %+v", s)
	}
	if s := sk["manual"]; s.Override != "user-invocable-only" || s.ModelInvocable || !s.UserInvocable {
		t.Fatalf("manual = %+v", s)
	}
	if s := sk["gone"]; s.Override != "off" || s.ModelInvocable || s.UserInvocable {
		t.Fatalf("gone = %+v", s)
	}
	if s := sk["plain"]; s.Override != "" || !s.ModelInvocable {
		t.Fatalf("plain = %+v", s)
	}
	if s := sk["hooky:tool"]; s.Override != "" || !s.ModelInvocable {
		t.Fatalf("plugin skill = %+v", s)
	}

	cl, err := ownCommands(e.c.CommandsList(ctx, sid))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range cl.Commands {
		names[c.Name] = true
	}
	if !names["manual"] || names["gone"] || !names["quiet"] {
		t.Fatalf("commands.list = %v", names)
	}
	if _, err := e.c.CommandsRender(ctx, sid, "gone", ""); rpcCode(err) != -32001 {
		t.Fatalf("render of an off skill: %v", err)
	}

	// The listing and the skill tool.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "load", Match: "^load$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{skillCall("s1", "manual", ""), skillCall("s2", "gone", ""), skillCall("s3", "quiet", "")}},
		{Text: []string{"done"}},
	}}}})
	if tr := e.run(e.c, sid, "load"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("load")
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	sys := modelContext(reqs[0])
	cut := strings.TrimSpace(strings.Join(strings.Fields(long), " "))[:29] + "…"
	for _, want := range []string{"- plain: " + cut + "\n", "- quiet\n", "- hooky:tool: PLUGIN-DESC"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("listing lacks %q:\n%s", want, sys)
		}
	}
	for _, not := range []string{"QUIET-DESC", "- manual", "- gone", "GONE-DESC"} {
		if strings.Contains(sys, not) {
			t.Fatalf("listing has %q:\n%s", not, sys)
		}
	}
	txt := reqText(reqs[1])
	// Claude Code 2.1.358 (live, capture cc-2.1.358/extensions-runtime,
	// case sk4): one text for "off" and "user-invocable-only".
	if !strings.Contains(txt, `Skill manual is disabled for model invocation in skillOverrides settings`) ||
		!strings.Contains(txt, `Skill gone is disabled for model invocation in skillOverrides settings`) || !strings.Contains(txt, "QUIET-BODY") {
		t.Fatalf("skill tool results: %s", txt)
	}
	// The skill that is off is named for the clients, which answer a
	// typed /gone themselves.
	if len(cl.Disabled) != 1 || cl.Disabled[0].Name != "gone" {
		t.Fatalf("commands.list disabled = %+v", cl.Disabled)
	}

	// /manual still runs, with its shell expansion replaced.
	for _, name := range []string{"manual", "sh"} {
		r, err := e.c.CommandsRenderWith(ctx, sid, name, "", client.RenderOptions{RunShell: true})
		if err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		if !strings.Contains(r.Prompt, extensions.ShellDisabledPlaceholder) || strings.Contains(r.Prompt, "SHELL-RAN") ||
			r.ShellExpansion || len(r.ShellRan) != 0 {
			t.Fatalf("render %s = %+v", name, r)
		}
	}
	for _, ev := range e.events(sid, "tool.execution.started") {
		if strings.Contains(mustJSON(ev), "Bash") {
			t.Fatalf("a shell command ran: %v", ev)
		}
	}
}

// TestSkillListingBudget: over skillListingBudgetFraction of the context
// window (4 characters a token) the listing keeps every skill and drops
// descriptions that no longer fit (Claude Code 2.1.337).
func TestSkillListingBudget(t *testing.T) {
	t.Parallel()
	desc := strings.Repeat("d", 300)
	e := fullEnv(t, map[string]string{
		"~/skills/aa/SKILL.md": "---\ndescription: AA " + desc + "\n---\nx\n",
		"~/skills/bb/SKILL.md": "---\ndescription: BB " + desc + "\n---\nx\n",
		"~/skills/cc/SKILL.md": "---\ndescription: CC short\n---\nx\n",
	}, func(c *config.Config) { c.History.DefaultContextWindow = 100000 })
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	// 100000 tokens * 4 * 0.001 = 400 characters: aa's line fits, bb's
	// description no longer does, cc's still does. (No bundled skill: the
	// model is offered none with the kill switch.)
	e.write(".sxh/settings.json", `{"skillListingBudgetFraction": 0.001, "disableBundledSkills": true}`)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	waitFor(t, "the budgeted listing", func() bool {
		if tr := e.run(e.c, sid, "hi"); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		reqs := e.d.Fake().Requests()
		sys := modelContext(reqs[len(reqs)-1])
		return strings.Contains(sys, "- aa: AA ") && strings.Contains(sys, "\n- bb\n") && strings.Contains(sys, "- cc: CC short")
	})
}

// EXT-13: strictPluginOnlyCustomization of the managed settings locks
// the skills and agents surfaces to plugins, the managed folder and the
// built-in ones: the user's and the project's own do not load.
func TestStrictPluginOnlySkillsAndAgents(t *testing.T) {
	for _, locked := range []bool{false, true} {
		t.Run(fmt.Sprint(locked), func(t *testing.T) {
			dir := t.TempDir()
			managed := filepath.Join(dir, "managed-settings.json")
			doc := map[string]any{}
			if locked {
				doc["strictPluginOnlyCustomization"] = []string{"skills", "agents"}
			}
			writeFile(t, managed, mustJSON(doc))
			t.Setenv(settings.EnvManagedFile, managed)
			e := fullEnv(t, map[string]string{
				".claude/skills/mine/SKILL.md":         "---\ndescription: Mine.\n---\nx\n",
				".claude/commands/cmd.md":              "x\n",
				".claude/agents/helper.md":             "---\nname: helper\ndescription: Helps.\n---\nYou help.\n",
				"~/plugins/kit/plugin.json":            `{"name":"kit"}`,
				"~/plugins/kit/skills/hammer/SKILL.md": "---\ndescription: Hammer.\n---\nx\n",
				"~/plugins/kit/agents/smith.md":        "---\nname: smith\ndescription: Forges.\n---\nYou forge.\n",
			}, nil)
			ctx := context.Background()
			if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
				t.Fatal(err)
			}
			sid := e.session(e.c, "admin")
			if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "kit", Scope: "user"}); err != nil {
				t.Fatal(err)
			}
			sk := skillMap(t, e, sid)
			_, mine := sk["mine"]
			_, hammer := sk["kit:hammer"]
			_, bundled := sk["simplify"]
			if mine == locked || !hammer || !bundled {
				t.Fatalf("locked %v: mine %v, kit:hammer %v, simplify %v", locked, mine, hammer, bundled)
			}
			cl, err := e.c.CommandsList(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			hasCmd := false
			for _, c := range cl.Commands {
				hasCmd = hasCmd || c.Name == "cmd"
			}
			if hasCmd == locked {
				t.Fatalf("locked %v: the project command is listed: %v", locked, hasCmd)
			}
			al, err := e.c.AgentDefinitions(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			names := map[string]bool{}
			for _, a := range al.Definitions {
				names[a.Name] = true
			}
			if names["helper"] == locked || !names["kit:smith"] {
				t.Fatalf("locked %v: agents = %v", locked, names)
			}
		})
	}
}
