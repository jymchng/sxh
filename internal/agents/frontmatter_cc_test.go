package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AGENT-10, AGENT-15: Claude Code 2.1.337's agent frontmatter keys
// (bundle UPn): maxTurns, autoCompactWindow, skills, mcpServers, hooks,
// initialPrompt, omitClaudeMd, isolation, color; its name rule.
func TestFrontmatterKeysAsClaudeCode(t *testing.T) {
	def, err := ParseDefinition([]byte(`---
name: Security Reviewer
description: "Reviews\nsecurity"
color: purple
maxTurns: 7
autoCompactWindow: 150000
skills: [lint, deploy]
initialPrompt: Start with the diff
omitClaudeMd: true
isolation: worktree
mcpServers:
  - github
  - local-db:
      command: db-mcp
      args: ["--ro"]
hooks:
  PreToolUse:
    - matcher: Bash
      hooks:
        - type: command
          command: ./check.sh
  Stop:
    - hooks:
        - type: command
          command: ./done.sh
---
Prompt body.
`))
	if err != nil {
		t.Fatal(err)
	}
	if def.Name != "Security Reviewer" || def.Description != "Reviews\nsecurity" || def.Color != "purple" || def.MaxTurns != 7 ||
		def.AutoCompactWindow != 150000 || strings.Join(def.Skills, ",") != "lint,deploy" || def.InitialPrompt != "Start with the diff" ||
		!def.OmitClaudeMd || def.Isolation != "worktree" {
		t.Fatalf("definition %+v", def)
	}
	if string(def.MCPServers) != `["github",{"local-db":{"args":["--ro"],"command":"db-mcp"}}]` {
		t.Fatalf("mcpServers %s", def.MCPServers)
	}
	if !strings.Contains(string(def.Hooks), `"PreToolUse":[{"hooks":[{"command":"./check.sh","type":"command"}],"matcher":"Bash"}]`) || !strings.Contains(string(def.Hooks), `"Stop"`) {
		t.Fatalf("hooks %s", def.Hooks)
	}
	if len(def.Warnings) != 0 {
		t.Fatalf("warnings %v", def.Warnings)
	}

	bad, err := ParseDefinition([]byte("---\nname: x\ndescription: d\ncolor: teal\nmaxTurns: 0\nautoCompactWindow: 5000\nisolation: vm\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	if bad.Color != "" || bad.MaxTurns != 0 || bad.AutoCompactWindow != 0 || bad.Isolation != "" || len(bad.Warnings) != 4 {
		t.Fatalf("invalid values kept: %+v", bad)
	}
	for name, want := range map[string]string{
		"-x":                     `Invalid "name": names must not start with "-"`,
		"p:x":                    `Invalid "name": names must not contain ":" (reserved for plugin namespacing)`,
		strings.Repeat("a", 257): `Invalid "name": names must be at most 256 characters`,
	} {
		if _, err := ParseDefinition([]byte("---\nname: \"" + name + "\"\ndescription: d\n---\n")); err == nil || err.Error() != want {
			t.Errorf("name %q: %v", name, err)
		}
	}
}

// AGENT-10: managed agents (next to the managed settings) win over every
// source, the session's --agents JSON included; directories are read
// recursively.
func TestManagedAgentsAndRecursiveScan(t *testing.T) {
	ws, user, managedRoot := t.TempDir(), t.TempDir(), t.TempDir()
	managed := ManagedAgentsDir(filepath.Join(managedRoot, "managed-settings.json"))
	if managed != filepath.Join(managedRoot, ".claude", "agents") {
		t.Fatalf("managed dir %s", managed)
	}
	writeAgent(t, managed, "rev.md", "reviewer", "from-managed")
	writeAgent(t, filepath.Join(ws, ".claude", "agents"), "rev.md", "reviewer", "from-project")
	writeAgent(t, filepath.Join(user, "team", "deep"), "deep.md", "deep", "nested")
	set := Discover(Locations{WorkspaceRoot: ws, UserDir: user, Trusted: true, ManagedDir: managed})
	if rev, _ := set.Get("reviewer"); rev.Source != SourceManaged || rev.Description != "from-managed" {
		t.Fatalf("managed precedence: %+v", rev)
	}
	if d, ok := set.Get("deep"); !ok || d.Source != SourceUser {
		t.Fatalf("nested file not read: %v", set.Names())
	}
	over := Overlay(set, []Definition{{Name: "reviewer", Description: "from-flag", Source: SourceFlag}})
	if rev, _ := over.Get("reviewer"); rev.Source != SourceManaged {
		t.Fatalf("--agents over managed: %+v", rev)
	}
	if err := os.RemoveAll(managed); err != nil {
		t.Fatal(err)
	}
}

// AGENT: Claude Code 2.1.340 does not load a project agent whose
// frontmatter is over 64 KB and says why; a user agent still loads.
func TestFrontmatterOverLimitAgents(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "big.md")
	big := "---\nname: big\ndescription: " + strings.Repeat("x", 64<<10) + "\n---\nprompt\n"
	if err := os.WriteFile(p, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, diag, ok := loadFile(p, SourceProject, ""); ok || diag.Reason != "its frontmatter is over 64 KB or has too many YAML aliases" {
		t.Fatalf("project agent: ok %v, %+v", ok, diag)
	}
	if _, diag, ok := loadFile(p, "user", ""); !ok {
		t.Fatalf("user agent refused: %+v", diag)
	}
}
