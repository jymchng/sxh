package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// EXT-16: /plugin's Installed tab lists the session's MCP servers and
// skills next to the plugins, as Claude Code 2.1.339 does ("✘ broken
// MCP failed" under "Needs attention", "✔ greet Skill user · ~14 tok ·
// never used" under "Skills"). Enter on a server opens Claude Code's MCP
// server view; Space turns the server off (it moves under "Show disabled
// (1)") and cycles a skill's state, written at once to the project's
// local skillOverrides; f makes it a favorite.
func TestPluginInstalledTabServersAndSkills(t *testing.T) {
	f := newFixture(t)
	home := filepath.Join(f.d.Dir, "home")
	skill := filepath.Join(home, ".sxh", "skills", "greet")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: greet\ndescription: Greet the user warmly by name when they say hello.\n---\nSay hello.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A user MCP server whose command does not exist: it fails.
	cfg := map[string]any{}
	path := filepath.Join(home, ".sxh.json")
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	cfg["mcpServers"] = map[string]any{"broken": map[string]any{"command": filepath.Join(f.workspace, "no-such-mcp-server")}}
	raw, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// The skill's state is written to the project's local settings.
	f.do("workspace.trust.set", map[string]any{"path": f.workspace, "trusted": true})
	term := f.start(normal)
	submit(term, "/plugin")
	term.WaitFor(harness.All("Installed", "Needs attention", "✘ broken", "MCP     failed", "Skills", "✔ greet",
		"Skill   user · ~14 tok · never used"))
	term.Checkpoint("plugin-installed-tab")

	// Enter on the server: Claude Code's MCP server view.
	term.Type("bro") // no j or k: they move the cursor
	term.WaitFor("⌕ bro")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("MCP server", "✘ failed", "Reconnect", "Disable in this project"))
	term.Checkpoint("plugin-installed-server")
	term.Send(harness.KeyEsc)
	term.WaitFor("⌕ bro")

	// Space turns it off: it moves under Show disabled.
	term.Send(harness.KeySpace)
	term.Send(harness.KeyEsc) // clears the search
	term.WaitFor(harness.All("Show disabled (1)", harness.Not("✘ broken")))

	// Space on the skill writes its next state at once.
	term.Type("greet")
	term.WaitFor("⌕ greet")
	term.Send(harness.KeySpace)
	term.WaitFor(harness.All("● greet", "name-only · user"))
	local := filepath.Join(f.workspace, ".sxh", "settings.local.json")
	eventually(t, "skillOverrides.greet in the local settings", func() bool {
		raw, err := os.ReadFile(local)
		var v struct {
			SkillOverrides map[string]string `json:"skillOverrides"`
		}
		return err == nil && json.Unmarshal(raw, &v) == nil && v.SkillOverrides["greet"] == "name-only"
	})
	// Enter: the skill's view with its state choice.
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("Source:", "user · ~14 tokens", "State:", "✔ name-only", "user-invocable-only"))
	term.Checkpoint("plugin-installed-skill")

	// f adds the skill to the favorites (Claude Code's favoritePlugins in
	// the global state file).
	term.Send(harness.KeyEsc) // back to the list
	// The second Esc only once the list is back: two ESC bytes in one
	// read are one Alt+Esc (tmux 3.4 delivers them together).
	term.WaitFor(harness.All("⌕ greet", harness.Not("Source:")))
	term.Send(harness.KeyEsc) // clears the search
	term.WaitFor(harness.All("❯ ● greet", "Show disabled (1)", "f to favorite"))
	term.Type("f")
	term.WaitFor(harness.All("Favorites", "● greet"))
	eventually(t, "favoritePlugins in ~/.sxh.json", func() bool {
		raw, err := os.ReadFile(filepath.Join(f.home, ".sxh.json"))
		var v struct {
			FavoritePlugins []string `json:"favoritePlugins"`
		}
		return err == nil && json.Unmarshal(raw, &v) == nil && len(v.FavoritePlugins) == 1 && v.FavoritePlugins[0] == "skill:userSettings:greet"
	})
}
