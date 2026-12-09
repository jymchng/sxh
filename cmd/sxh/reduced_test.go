package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// LAUNCH-10: the reduced modes and --setting-sources decide what loads,
// as Claude Code 2.1.339 does (live -p captures of its init message):
//
//   - setting_sources: a source left out brings no skills, commands or
//     hooks (and no .mcp.json servers without "project");
//   - reduced_mode "safe": none of the user's or the project's, the
//     bundled skills stay;
//   - reduced_mode "bare": no hooks; the user's and the project's skills
//     and commands still run as /name but are listed nowhere, and only
//     the command line's MCP servers connect.
func TestReducedModesAndSettingSources(t *testing.T) {
	user := t.TempDir()
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Extensions.UserDir = user
		c.Agents.UserDir = filepath.Join(user, "agents")
	}})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	for p, text := range map[string]string{
		filepath.Join(ws, ".sxh/commands/pcmd.md"):       "PROJECT COMMAND $ARGUMENTS\n",
		filepath.Join(ws, ".sxh/skills/pskill/SKILL.md"): "---\ndescription: project skill\n---\nPROJECT SKILL\n",
		filepath.Join(ws, ".sxh/agents/pagent.md"):       "---\nname: pagent\ndescription: project agent\n---\nYou are pagent.\n",
		filepath.Join(user, "commands/ucmd.md"):          "USER COMMAND\n",
		filepath.Join(user, "skills/uskill/SKILL.md"):    "---\ndescription: user skill\n---\nUSER SKILL\n",
		filepath.Join(user, "agents/uagent.md"):          "---\nname: uagent\ndescription: user agent\n---\nYou are uagent.\n",
		filepath.Join(ws, ".sxh/settings.json"):          `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo project"}]}]}}`,
		filepath.Join(ws, ".mcp.json"):                   `{"mcpServers":{"pserver":{"command":"true"}}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Do(ctx, "workspace.trust.set", map[string]any{"path": ws, "trusted": true}, nil); err != nil {
		t.Fatal(err)
	}
	newSession := func() string {
		t.Helper()
		created, err := c.SessionCreate(ctx, "reduced", ws, "")
		if err != nil {
			t.Fatal(err)
		}
		sid := created["id"].(string)
		if _, err := c.SessionAttach(ctx, sid, "approver"); err != nil {
			t.Fatal(err)
		}
		return sid
	}
	state := func(cfg map[string]string) (listed, unlisted, bundled, hooks, servers, agentNames string) {
		t.Helper()
		sid := newSession()
		if len(cfg) > 0 {
			changes := map[string]any{"session_id": sid}
			for k, v := range cfg {
				changes[k] = v
			}
			if err := c.Do(ctx, "session.configure", changes, nil); err != nil {
				t.Fatalf("configure %v: %v", cfg, err)
			}
		}
		list, err := c.CommandsList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var l, u []string
		nb := 0
		for _, c := range list.Commands {
			switch {
			case c.Scope == "bundled" || c.Source == "bundled" || c.Source == "workflow":
				nb++
			case c.Unlisted:
				u = append(u, c.Name)
			default:
				l = append(l, c.Name)
			}
		}
		sort.Strings(l)
		sort.Strings(u)
		b := "none"
		if nb > 0 {
			b = "some"
		}
		var hs []string
		if hl, err := c.HooksList(ctx, sid); err == nil {
			for _, h := range hl.Hooks {
				hs = append(hs, h.Scope)
			}
		}
		var ss []string
		if ml, err := c.MCPList(ctx, sid); err == nil {
			for _, s := range ml.Servers {
				ss = append(ss, s.Name)
			}
		}
		var defs struct {
			Definitions []struct {
				Name   string `json:"name"`
				Source string `json:"source"`
			} `json:"definitions"`
		}
		var as []string
		if err := c.Do(ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &defs); err == nil {
			for _, a := range defs.Definitions {
				if a.Name == "pagent" || a.Name == "uagent" || a.Name == "statusline-setup" {
					as = append(as, a.Name)
				}
			}
		}
		sort.Strings(as)
		return strings.Join(l, ","), strings.Join(u, ","), b, strings.Join(hs, ","), strings.Join(ss, ","), strings.Join(as, ",")
	}
	for _, tc := range []struct {
		name                                  string
		cfg                                   map[string]string
		listed, unlisted, bundled, hooks, mcp string
		agents                                string
	}{
		{"normal", nil, "pcmd,pskill,ucmd,uskill", "", "some", "project", "pserver", "pagent,statusline-setup,uagent"},
		{"user only", map[string]string{"setting_sources": "user"}, "ucmd,uskill", "", "some", "", "", "statusline-setup,uagent"},
		{"project only", map[string]string{"setting_sources": "project"}, "pcmd,pskill", "", "some", "project", "pserver", "pagent,statusline-setup"},
		{"no source", map[string]string{"setting_sources": "none"}, "", "", "some", "", "", "statusline-setup"},
		{"safe", map[string]string{"reduced_mode": "safe"}, "", "", "some", "", "", ""},
		{"bare", map[string]string{"reduced_mode": "bare"}, "", "pcmd,pskill,ucmd,uskill", "some", "", "", "statusline-setup"},
	} {
		listed, unlisted, bundled, hooks, mcp, agents := state(tc.cfg)
		if listed != tc.listed || unlisted != tc.unlisted || bundled != tc.bundled || hooks != tc.hooks || mcp != tc.mcp || agents != tc.agents {
			t.Errorf("%s: listed %q unlisted %q bundled %s hooks %q mcp %q agents %q; want %q %q %s %q %q %q", tc.name,
				listed, unlisted, bundled, hooks, mcp, agents, tc.listed, tc.unlisted, tc.bundled, tc.hooks, tc.mcp, tc.agents)
		}
	}
	// Bare mode: a skill still resolves as /name.
	sid := newSession()
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "reduced_mode": "bare"}, nil); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Prompt string `json:"prompt"`
	}
	if err := c.Do(ctx, "commands.render", map[string]any{"session_id": sid, "name": "pcmd", "arguments": "x"}, &r); err != nil || !strings.Contains(r.Prompt, "PROJECT COMMAND x") {
		t.Fatalf("bare render: %v %q", err, r.Prompt)
	}
}

// LAUNCH-10: what --bare, --safe-mode and --restricted (and their
// environment variables) ask of the daemon.
func TestReducedModeFlags(t *testing.T) {
	changes := func(args ...string) (map[string]any, map[string]any, string) {
		t.Helper()
		o, err := parseFlags(args, io.Discard)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		o.launchFlags.cliRules = true
		c, err := o.settingsFlags.changesWith(&o.launchFlags, true, func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		settings := ""
		if raw, ok := c["settings"].(json.RawMessage); ok {
			settings = string(raw)
		}
		return c, o.launchFlags.sessionConfig(0), settings
	}
	// --bare: no hooks, memory or background commands; reduced_mode bare
	// with Claude Code's three tools.
	_, cfg, settings := changes("--bare")
	if cfg["reduced_mode"] != "bare" || cfg["tools"] != "Bash,Edit,Read" {
		t.Errorf("--bare config: %v", cfg)
	}
	for _, want := range []string{`"disableAllHooks":true`, `"autoMemoryEnabled":false`, `"SXH_SIMPLE":"1"`, `"SXH_DISABLE_BACKGROUND_TASKS":"1"`} {
		if !strings.Contains(settings, want) {
			t.Errorf("--bare settings lack %s: %s", want, settings)
		}
	}
	if _, cfg, _ := changes("--bare", "--tools", "Read"); cfg["tools"] != "Read" {
		t.Errorf("--bare --tools: %v", cfg)
	}
	// --safe-mode: reduced_mode safe (bundled skills stay, so not
	// extensions off), no auto memory.
	_, cfg, settings = changes("--safe-mode")
	if cfg["reduced_mode"] != "safe" || cfg["extensions"] != nil || !strings.Contains(settings, `"autoMemoryEnabled":false`) || !strings.Contains(settings, `"SXH_SAFE_MODE":"1"`) {
		t.Errorf("--safe-mode: %v %s", cfg, settings)
	}
	// --restricted: no user, project or local settings; the code-running
	// tools and WebFetch denied; the file tools confined; no bypass.
	c, cfg, settings := changes("--restricted")
	if c["setting_sources"] != "none" || cfg["reduced_mode"] != nil {
		t.Errorf("--restricted: %v %v", c, cfg)
	}
	if got := string(c["cli_permission_rules"].(json.RawMessage)); got != `{"deny":["Bash","Monitor","WebFetch","CronCreate","Workflow"]}` {
		t.Errorf("--restricted rules: %s", got)
	}
	for _, want := range []string{`"blockReadsOutsideWorkingDirectories":true`, `"blockWritesOutsideWorkingDirectories":true`, `"disableBypassPermissionsMode":"disable"`} {
		if !strings.Contains(settings, want) {
			t.Errorf("--restricted settings lack %s: %s", want, settings)
		}
	}
	if c, _, _ := changes("--restricted", "--tools", "Bash,Read"); !strings.Contains(string(c["cli_permission_rules"].(json.RawMessage)), `"Monitor"`) ||
		strings.Contains(string(c["cli_permission_rules"].(json.RawMessage)), `"Bash"`) {
		t.Errorf("--restricted --tools Bash: %v", c)
	}
	if _, err := parseFlags([]string{"--restricted", "--dangerously-skip-permissions"}, io.Discard); err == nil || err.Error() != "Error: bypassPermissions not supported in restricted mode" {
		t.Errorf("--restricted with bypass: %v", err)
	}
	// The environment variables, by either name.
	t.Setenv("CLAUDE_CODE_SIMPLE", "1")
	if _, cfg, _ := changes(); cfg["reduced_mode"] != "bare" {
		t.Errorf("CLAUDE_CODE_SIMPLE: %v", cfg)
	}
	t.Setenv("CLAUDE_CODE_SIMPLE", "")
	t.Setenv("SXH_SAFE_MODE", "true")
	if _, cfg, _ := changes(); cfg["reduced_mode"] != "safe" {
		t.Errorf("SXH_SAFE_MODE: %v", cfg)
	}
	if got := safeModeExit(false); got != "unset SXH_SAFE_MODE" {
		t.Errorf("safe mode exit: %q", got)
	}
	if got := safeModeExit(true); got != "restart without --safe-mode" {
		t.Errorf("safe mode exit: %q", got)
	}
	t.Setenv("SXH_SAFE_MODE", "0")
	t.Setenv("SXH_RESTRICTED", "1")
	if c, cfg, _ := changes(); c["setting_sources"] != "none" || cfg["reduced_mode"] != nil {
		t.Errorf("SXH_RESTRICTED: %v %v", c, cfg)
	}
}

// HEAD-05: in print mode nobody answers a prompt: --permission-prompts
// none (the default) puts permissions.denyInsteadOfPrompting in the
// session's flag settings, so a call that would ask is denied and listed
// in permission_denials; host and --permission-prompt-tool leave the
// prompt to another answerer.
func TestPermissionPromptsTarget(t *testing.T) {
	deny := func(args ...string) bool {
		t.Helper()
		o, err := parseFlags(args, io.Discard)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		c, err := o.settingsFlags.changesWith(&o.launchFlags, true, func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := c["settings"].(json.RawMessage)
		return strings.Contains(string(raw), `"denyInsteadOfPrompting":true`)
	}
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"-p", "hi"}, true},
		{[]string{"-p", "--permission-prompts", "none", "hi"}, true},
		{[]string{"-p", "--permission-prompts", "host", "hi"}, false},
		{[]string{"-p", "--permission-prompt-tool", "mcp__a__ok", "hi"}, false},
		{[]string{"hi"}, false},
	} {
		if got := deny(tc.args...); got != tc.want {
			t.Errorf("%v: denyInsteadOfPrompting=%v, want %v", tc.args, got, tc.want)
		}
	}
}
