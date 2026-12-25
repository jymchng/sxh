package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestRestrictPersonalConfig (OWN-120): a session under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (session key
// restrict_personal_config) ignores the allowed-tools of the user's own
// skills and commands, also when a client sends the rules with the
// command turn, and keeps those of the project's; a plugin folder of
// the user's skills directory does not load as a plugin; the key cannot
// be cleared. Claude Code 2.1.337: frontmatterToolGrantWithheldReason
// "personal_config" (`Alr`, `S`), skills as plugins (`oni`).
func TestRestrictPersonalConfig(t *testing.T) {
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	for _, restricted := range []bool{true, false} {
		name := "restricted"
		if !restricted {
			name = "not restricted"
		}
		t.Run(name, func(t *testing.T) {
			e := fullEnv(t, map[string]string{
				"~/skills/mine/SKILL.md":                   "---\ndescription: Mine.\nallowed-tools: Bash(touch mine-*)\n---\nMINE-BODY\n",
				"~/commands/ucmd.md":                       "---\ndescription: My command.\nallowed-tools: Bash(touch ucmd-*)\n---\nUCMD-BODY\n",
				"~/skills/plug/.claude-plugin/plugin.json": `{"name":"plug"}`,
				"~/skills/plug/commands/hello.md":          "---\ndescription: Hello\n---\nHELLO\n",
				".sxh/skills/proj/SKILL.md":                "---\ndescription: The project's.\nallowed-tools: Bash(touch proj-*)\n---\nPROJ-BODY\n",
			}, nil)
			ctx := context.Background()
			sid := e.session(e.c, "admin")
			cfg := map[string]any{"session_id": sid, "mcp_non_interactive": "true"}
			if restricted {
				cfg["restrict_personal_config"] = "true"
			}
			if err := e.c.Do(ctx, "session.configure", cfg, nil); err != nil {
				t.Fatal(err)
			}
			// asked runs "/name" as a command turn whose model calls
			// Bash with a command the frontmatter allows; the client
			// sends the rule itself. It reports whether the call asked.
			asked := func(name, rule string, personal bool) bool {
				t.Helper()
				r, err := e.c.CommandsRenderWith(ctx, sid, name, "", client.RenderOptions{Invocation: true})
				if err != nil {
					t.Fatalf("render /%s: %v", name, err)
				}
				held := restricted && personal
				if (r.AllowedToolsIgnored != nil) != held || (len(r.AllowedTools) == 0) != held {
					t.Errorf("/%s rendered allowed_tools %v, ignored %+v (want held %v)", name, r.AllowedTools, r.AllowedToolsIgnored, held)
				}
				if ig := r.AllowedToolsIgnored; ig != nil && (ig.Reason != "personal_config" || ig.From != "/"+name+" (user)" || len(ig.Tools) != 1 || ig.Tools[0] != rule) {
					t.Errorf("/%s allowed_tools_ignored = %+v", name, ig)
				}
				file := name + "-1"
				args, _ := json.Marshal(map[string]any{"command": "touch " + file})
				e.d.Fake().SetSteps(
					fake.ToolCallStep{CallID: "b-" + name, Tool: "Bash", Args: args},
					fake.TextStep{Chunks: []string{"done"}},
				)
				var tr client.Turn
				if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": sid, "input": "/" + name,
					"command": map[string]any{"name": name, "prompt": r.Prompt, "allowed_tools": []string{rule}}}, &tr); err != nil {
					t.Fatalf("submit /%s: %v", name, err)
				}
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
					if l, _ := e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"}); len(l) > 0 {
						if _, err := os.Stat(filepath.Join(e.ws, file)); err == nil {
							t.Fatalf("/%s: the command ran before its question was answered", name)
						}
						if _, err := e.c.PermissionDeny(ctx, l[0].ID, ""); err != nil {
							t.Fatal(err)
						}
						e.waitTurn(sid, tr.ID)
						return true
					}
					var got client.Turn
					if err := e.c.Do(ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": tr.ID}, &got); err == nil &&
						(got.Status == "COMPLETED" || got.Status == "FAILED" || got.Status == "CANCELLED") {
						return false
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Fatalf("/%s: the turn neither asked nor ended", name)
				return false
			}
			if got := asked("mine", "Bash(touch mine-*)", true); got != restricted {
				t.Errorf("the user's skill asked: %v", got)
			}
			if got := asked("ucmd", "Bash(touch ucmd-*)", true); got != restricted {
				t.Errorf("the user's command asked: %v", got)
			}
			if asked("proj", "Bash(touch proj-*)", false) {
				t.Error("the project's skill asked")
			}
			// The plugin folder of the user's skills directory.
			if got := hasCommand(t, e, sid, "plug:hello"); got == restricted {
				t.Errorf("the skills-dir plugin of the user loaded: %v", got)
			}
			// The Status row lists what the managed setting ignored, not
			// these.
			var list struct {
				PermissionRules any `json:"permission_rules"`
			}
			if err := e.c.Do(ctx, "commands.list", map[string]any{"session_id": sid}, &list); err != nil || list.PermissionRules != nil {
				t.Errorf("permission_rules = %v (%v)", list.PermissionRules, err)
			}
			if restricted {
				if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "restrict_personal_config": ""}, nil); err == nil {
					t.Error("the restriction was cleared")
				}
			}
		})
	}
}
