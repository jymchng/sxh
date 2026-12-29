package agents

import (
	"strings"
	"testing"
)

// Claude Code loads a plugin's agent file leniently (2.1.337 `fe`, live
// 2.1.346 captures/cc-2.1.346/skill-fork): a frontmatter that does not
// parse or is missing, a missing name or description still give an
// agent named after the file.
func TestParsePluginDefinitionLenient(t *testing.T) {
	for _, c := range []struct {
		name, file, data, wantName, wantDesc, wantPrompt string
	}{
		{"ok", "a.md", "---\nname: alpha\ndescription: Does a.\n---\nPrompt A.\n", "alpha", "Does a.", "Prompt A."},
		{"no frontmatter", "bare.md", "You are bare.\n", "bare", "Agent from kit plugin", "You are bare."},
		{"no description", "nodesc.md", "---\nname: nodesc\n---\nBody.\n", "nodesc", "Agent from kit plugin", "Body."},
		{"no name", "anon.md", "---\ndescription: Anonymous.\n---\nBody.\n", "anon", "Anonymous.", "Body."},
		{"unterminated frontmatter", "open.md", "---\nname: open\ndescription: [unclosed\n", "open", "Agent from kit plugin", "---\nname: open\ndescription: [unclosed"},
		{"bad name", "colon.md", "---\nname: a:b\ndescription: D.\n---\nBody.\n", "colon", "D.", "Body."},
	} {
		def, err := ParsePluginDefinition([]byte(c.data), c.file, "kit")
		if err != nil || def.Name != c.wantName || def.Description != c.wantDesc || def.SystemPrompt != c.wantPrompt {
			t.Errorf("%s: %q %q %q (%v)", c.name, def.Name, def.Description, def.SystemPrompt, err)
		}
	}
	if _, err := ParsePluginDefinition(make([]byte, MaxDefinitionBytes+1), "big.md", "kit"); err == nil {
		t.Error("an oversized file was loaded")
	}
}

// A malformed line does not lift what the file's other lines forbid: a
// plugin's agent whose frontmatter does not parse keeps its tools, its
// disallowed tools, its mode, its isolation and its turn limit (Claude
// Code drops the whole frontmatter; docs/differences-from-cc.md). A
// user's or project's agent of that kind is not loaded at all.
func TestMalformedAgentKeepsRestrictions(t *testing.T) {
	const bad = "oops no colon here\n"
	for _, doc := range []string{
		"---\nname: a\ndescription: D.\n" + bad + "tools: Read, Grep\ndisallowedTools:\n  - Bash\n  - Write\npermissionMode: plan\nisolation: worktree\nmaxTurns: 3\nskills: s1\n---\nP.\n",
		"---\ntools: [Read, Grep]\ndisallowed_tools: Bash, Write\npermission_mode: plan\nisolation: worktree\nmaxTurns: 3\n" + bad + "name: a\n---\nP.\n",
		"---\n" + bad + "tools: Read, Grep\ndisallowedTools: [Bash, Write\npermissionMode: \"plan\nisolation: worktree\nmaxTurns: 3\n", // never closed
	} {
		if _, err := ParseDefinition([]byte(doc)); err == nil {
			t.Fatalf("a user's agent with a malformed line was loaded:\n%s", doc)
		}
		def, err := ParsePluginDefinition([]byte(doc), "a.md", "kit")
		if err != nil {
			t.Fatalf("%v\n%s", err, doc)
		}
		if strings.Join(def.Tools, ",") != "Read,Grep" || strings.Join(def.DisallowedTools, ",") != "Bash,Write" ||
			def.PermissionMode != "plan" || def.Isolation != "worktree" || def.MaxTurns != 3 {
			t.Errorf("restrictions lost: tools %q, disallowed %q, mode %q, isolation %q, turns %d\n%s",
				def.Tools, def.DisallowedTools, def.PermissionMode, def.Isolation, def.MaxTurns, doc)
		}
		if len(def.Skills) != 0 {
			t.Errorf("a grant stayed: skills %q", def.Skills)
		}
	}
	// The restriction's own line is the malformed one: lists left open
	// and a quote left open still say what they said.
	def, err := ParseDefinition([]byte("---\nname: a\ndescription: D.\ntools: [Read, Grep\ndisallowedTools: [Bash, \"Write\npermissionMode: 'plan\n---\nP.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(def.Tools, ",") != "Read,Grep" || strings.Join(def.DisallowedTools, ",") != "Bash,Write" || def.PermissionMode != "plan" {
		t.Errorf("tools %q, disallowed %q, mode %q", def.Tools, def.DisallowedTools, def.PermissionMode)
	}
	// Restriction lines that cannot be read either: the agent is refused.
	if _, err := ParsePluginDefinition([]byte("---\n"+bad+"hooks:\n  PreToolUse: [unclosed\n---\nP.\n"), "a.md", "kit"); err == nil {
		t.Error("an agent whose hooks cannot be read was loaded without them")
	}
}
