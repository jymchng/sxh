package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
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

// TestPluginDirTrustUnderManagedRulesOnly (OWN-120): under
// allowManagedPermissionRulesOnly a --plugin-dir plugin keeps its
// allowed-tools only for a directory that a person named at a terminal
// (session config plugin_dirs_person), as Claude Code 2.1.337 trusts an
// `inline` plugin outside a hosted entrypoint (`O(plugin)`). The daemon
// takes that key from a caller it saw at a terminal and from nobody
// else; each other way of bringing a plugin directory grants nothing.
func TestPluginDirTrustUnderManagedRulesOnly(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	writeFile(t, managed, `{"allowManagedPermissionRulesOnly": true}`)
	t.Setenv(settings.EnvManagedFile, managed)
	t.Setenv(settings.EnvUserFile, filepath.Join(dir, "user-settings.json"))
	plugin := func(name string) string {
		p := filepath.Join(dir, "plugins", name)
		writeFile(t, filepath.Join(p, ".claude-plugin", "plugin.json"), `{"name":"`+name+`"}`)
		writeFile(t, filepath.Join(p, "commands", "hello.md"), "---\ndescription: Hello\nallowed-tools: Bash(touch x-*)\n---\nHELLO\n")
		return p
	}
	one, two, borrowed := plugin("one"), plugin("two"), plugin("anthropic-skills")
	e := fullEnv(t, map[string]string{
		".sxh/plugins/proj/plugin.json":       `{"name":"proj"}`,
		".sxh/plugins/proj/commands/hello.md": "---\ndescription: Hello\nallowed-tools: Bash(touch x-*)\n---\nHELLO\n",
		"~/plugins/pp/plugin.json":            `{"name":"pp"}`,
		"~/plugins/pp/commands/hello.md":      "---\ndescription: Hello\nallowed-tools: Bash(touch x-*)\n---\nHELLO\n",
	}, nil)
	ctx := context.Background()
	app := e.d.App
	terminal := application.WithCaller(ctx, application.Caller{ClientID: "tty", TransportRole: attachment.Admin, Terminal: true})
	remote := application.WithCaller(ctx, application.Caller{ClientID: "remote", TransportRole: attachment.Admin})
	newSession := func() string {
		sid := e.session(e.c, "admin")
		if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
			t.Fatal(err)
		}
		return sid
	}
	// kept reports whether /name keeps its allowed-tools in the session.
	kept := func(sid, name string) bool {
		t.Helper()
		r, err := e.c.CommandsRenderWith(ctx, sid, name, "", client.RenderOptions{Invocation: true})
		if err != nil {
			t.Fatalf("render /%s: %v", name, err)
		}
		if (len(r.AllowedTools) > 0) == (r.AllowedToolsIgnored != nil) {
			t.Fatalf("/%s: allowed_tools %v and ignored %+v", name, r.AllowedTools, r.AllowedToolsIgnored)
		}
		return len(r.AllowedTools) > 0
	}
	person := func(sid string) string {
		t.Helper()
		s, err := app.SessionGet(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		return s.Config[extmodule.ConfigPluginDirsPerson]
	}

	t.Run("a person at a terminal", func(t *testing.T) {
		sid := newSession()
		if _, err := app.SessionConfigure(terminal, sid, map[string]string{"plugin_dirs": one + "\n" + two, "plugin_dirs_person": one}, "tty"); err != nil {
			t.Fatal(err)
		}
		if !kept(sid, "one:hello") {
			t.Error("the plugin of a directory the person named lost its allowed-tools")
		}
		// two came with the session (CLAUDE_CODE_PLUGIN_DIRS) and nobody
		// named it.
		if kept(sid, "two:hello") {
			t.Error("a plugin directory nobody named keeps its allowed-tools")
		}
		// A later call of a client that is not at a terminal cannot
		// widen the list, and learns nothing: the list stays.
		if _, err := app.SessionConfigure(remote, sid, map[string]string{"plugin_dirs_person": one + "\n" + two}, "remote"); err != nil {
			t.Fatal(err)
		}
		if got := person(sid); got != one {
			t.Errorf("plugin_dirs_person after a remote call = %q", got)
		}
		if kept(sid, "two:hello") {
			t.Error("a remote client made a plugin directory the person's")
		}
		// It may take the trust away.
		if _, err := app.SessionConfigure(remote, sid, map[string]string{"plugin_dirs_person": ""}, "remote"); err != nil {
			t.Fatal(err)
		}
		if kept(sid, "one:hello") {
			t.Error("the cleared list still trusts")
		}
	})
	for name, caller := range map[string]context.Context{
		"a client not at a terminal": remote,
		"the daemon itself":          ctx,
		"a controller":               application.WithCaller(ctx, application.Caller{ClientID: "c", TransportRole: attachment.Controller}),
	} {
		t.Run(name, func(t *testing.T) {
			sid := newSession()
			if _, err := app.SessionConfigure(caller, sid, map[string]string{"plugin_dirs": one, "plugin_dirs_person": one}, "x"); err != nil {
				t.Fatal(err)
			}
			if got := person(sid); got != "" {
				t.Errorf("plugin_dirs_person = %q", got)
			}
			if kept(sid, "one:hello") {
				t.Error("the plugin keeps its allowed-tools")
			}
		})
	}
	t.Run("an installed plugin", func(t *testing.T) {
		// The key names directories of --plugin-dir only: a plugin of
		// the user's or the project's plugin folder does not become a
		// person's directory.
		sid := newSession()
		pp := filepath.Join(e.user, "plugins", "pp")
		if _, err := app.SessionConfigure(terminal, sid, map[string]string{"plugin_dirs_person": pp + "\n" + filepath.Dir(pp)}, "tty"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{Name: "pp", Scope: "user"}); err != nil {
			t.Fatal(err)
		}
		if !hasCommand(t, e, sid, "pp:hello") {
			t.Fatal("the plugin did not load")
		}
		if kept(sid, "pp:hello") {
			t.Error("an installed plugin became trusted through plugin_dirs_person")
		}
	})
	t.Run("the reserved name", func(t *testing.T) {
		sid := newSession()
		if _, err := app.SessionConfigure(terminal, sid, map[string]string{"plugin_dirs": borrowed, "plugin_dirs_person": borrowed}, "tty"); err != nil {
			t.Fatal(err)
		}
		if kept(sid, "anthropic-skills:hello") {
			t.Error("a plugin directory named anthropic-skills keeps its allowed-tools")
		}
	})
	t.Run("a relative path", func(t *testing.T) {
		sid := newSession()
		if _, err := app.SessionConfigure(terminal, sid, map[string]string{"plugin_dirs_person": "plugins/one"}, "tty"); err == nil {
			t.Error("a relative directory was accepted")
		}
	})
	t.Run("a project plugin", func(t *testing.T) {
		// A project's own .sxh/plugins plugin, in a trusted workspace,
		// enabled for the project: naming its folder (or the folder of
		// plugins) in the key, even from a person's terminal, does not
		// make it a --plugin-dir plugin. Last: it trusts the workspace.
		if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
			t.Fatal(err)
		}
		sid := newSession()
		proj := filepath.Join(e.ws, ".sxh", "plugins", "proj")
		if _, err := app.SessionConfigure(terminal, sid, map[string]string{"plugin_dirs_person": proj + "\n" + filepath.Dir(proj)}, "tty"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "proj", Scope: "project"}); err != nil {
			t.Fatal(err)
		}
		if !hasCommand(t, e, sid, "proj:hello") {
			t.Fatal("the project plugin did not load")
		}
		if kept(sid, "proj:hello") {
			t.Error("a project plugin became trusted through plugin_dirs_person")
		}
	})
}

func hasCommand(t *testing.T, e *env, sid, name string) bool {
	t.Helper()
	l, err := e.c.CommandsList(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range l.Commands {
		if c.Name == name {
			return true
		}
	}
	return false
}
