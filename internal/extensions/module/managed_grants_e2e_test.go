package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestManagedRulesOnlyAllowedTools (OWN-119): with the managed setting
// allowManagedPermissionRulesOnly, the allowed-tools frontmatter of a
// project skill and of a project command grants nothing, also when the
// client sends the rules itself with the command turn, while a skill of
// the managed folder keeps its grants; without the setting all three
// run without a question. Claude Code 2.1.337:
// frontmatterToolGrantWithheldReason "managed_rules_only"
// (docs/cc-parity/knowledge/04-permissions-and-modes.md).
func TestManagedRulesOnlyAllowedTools(t *testing.T) {
	for _, c := range []struct {
		name        string
		managedOnly bool
	}{{"managed rules only", true}, {"setting off", false}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			managed := filepath.Join(dir, "managed-settings.json")
			body := `{}`
			if c.managedOnly {
				body = `{"allowManagedPermissionRulesOnly": true}`
			}
			writeFile(t, managed, body)
			writeFile(t, filepath.Join(dir, ".claude", "skills", "org", "SKILL.md"),
				"---\ndescription: The organization's.\nallowed-tools: Bash(touch org-*)\n---\nORG-BODY\n")
			t.Setenv(settings.EnvManagedFile, managed)
			t.Setenv(settings.EnvUserFile, filepath.Join(dir, "user-settings.json"))
			e := fullEnv(t, map[string]string{
				".sxh/skills/proj/SKILL.md": "---\ndescription: The project's.\nallowed-tools: Bash(touch proj-*)\n---\nPROJ-BODY\n",
				".sxh/commands/pcmd.md":     "---\ndescription: A project command.\nallowed-tools: Bash(touch pcmd-*)\n---\nPCMD-BODY\n",
			}, nil)
			ctx := context.Background()
			sid := e.session(e.c, "admin")
			// A session of print mode trusts its folder: the project's
			// skills and commands load.
			if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
				t.Fatal(err)
			}

			// ran runs "/name" as a command turn in which the model
			// calls Bash with a command the frontmatter allows, and
			// reports whether the command ran without a question.
			ran := func(name, rule string) bool {
				t.Helper()
				r, err := e.c.CommandsRenderWith(ctx, sid, name, "", client.RenderOptions{Invocation: true})
				if err != nil {
					t.Fatalf("render /%s: %v", name, err)
				}
				withheld := r.AllowedToolsIgnored != nil
				if want := c.managedOnly && name != "org"; withheld != want || (len(r.AllowedTools) == 0) != want {
					t.Errorf("/%s rendered allowed_tools %v, ignored %+v (want withheld %v)", name, r.AllowedTools, r.AllowedToolsIgnored, want)
				}
				if withheld && (r.AllowedToolsIgnored.From != "/"+name+" (project)" || r.AllowedToolsIgnored.Reason != "managed_rules_only" ||
					len(r.AllowedToolsIgnored.Tools) != 1 || r.AllowedToolsIgnored.Tools[0] != rule) {
					t.Errorf("/%s allowed_tools_ignored = %+v", name, r.AllowedToolsIgnored)
				}
				file := name + "-1"
				args, _ := json.Marshal(map[string]any{"command": "touch " + file})
				e.d.Fake().SetSteps(
					fake.ToolCallStep{CallID: "b-" + name, Tool: "Bash", Args: args},
					fake.TextStep{Chunks: []string{"done"}},
				)
				// The rules go with the turn whatever the render said,
				// as a client that reads the frontmatter itself would
				// send them.
				var tr client.Turn
				if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": sid, "input": "/" + name,
					"command": map[string]any{"name": name, "prompt": r.Prompt, "allowed_tools": []string{rule}}}, &tr); err != nil {
					t.Fatalf("submit /%s: %v", name, err)
				}
				made := func() bool {
					_, err := os.Stat(filepath.Join(e.ws, file))
					return err == nil
				}
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
					if l, _ := e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"}); len(l) > 0 {
						if made() {
							t.Fatalf("/%s: the command ran before its question was answered", name)
						}
						if _, err := e.c.PermissionDeny(ctx, l[0].ID, ""); err != nil {
							t.Fatal(err)
						}
						e.waitTurn(sid, tr.ID)
						return false
					}
					var got client.Turn
					if err := e.c.Do(ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": tr.ID}, &got); err == nil &&
						(got.Status == "COMPLETED" || got.Status == "FAILED" || got.Status == "CANCELLED") {
						return made()
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Fatalf("/%s: the turn neither asked nor ended", name)
				return false
			}
			if got := ran("proj", "Bash(touch proj-*)"); got == c.managedOnly {
				t.Errorf("the project skill ran without a question: %v", got)
			}
			if got := ran("pcmd", "Bash(touch pcmd-*)"); got == c.managedOnly {
				t.Errorf("the project command ran without a question: %v", got)
			}
			if !ran("org", "Bash(touch org-*)") {
				t.Errorf("the managed skill's command did not run without a question")
			}
			// The Status row (commands.list permission_rules, feature
			// managed_rules_status): what the session ignored, in the
			// order of first use; nothing without the setting.
			var list struct {
				PermissionRules *struct {
					ManagedOnly bool     `json:"managed_only"`
					Ignored     []string `json:"allowed_tools_ignored"`
				} `json:"permission_rules"`
			}
			if err := e.c.Do(ctx, "commands.list", map[string]any{"session_id": sid}, &list); err != nil {
				t.Fatal(err)
			}
			if pr := list.PermissionRules; c.managedOnly {
				if pr == nil || !pr.ManagedOnly || len(pr.Ignored) != 2 || pr.Ignored[0] != "/proj (project)" || pr.Ignored[1] != "/pcmd (project)" {
					t.Errorf("permission_rules = %+v, want both project names", pr)
				}
			} else if pr != nil {
				t.Errorf("permission_rules without the setting: %+v", pr)
			}
		})
	}
}
