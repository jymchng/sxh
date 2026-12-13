package agents

import "testing"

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
