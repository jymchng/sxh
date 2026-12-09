package agents

import "testing"

// An agent's frontmatter "hooks" block is kept as JSON; the other keys
// read as before.
func TestDefinitionHooks(t *testing.T) {
	def, err := ParseDefinition([]byte("---\nname: checker\ndescription: Checks.\nhooks:\n  Stop:\n    - hooks:\n        - type: command\n          command: echo done\ntools: Read, Grep\n---\nYou check.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(def.Hooks) != `{"Stop":[{"hooks":[{"command":"echo done","type":"command"}]}]}` || def.Name != "checker" || len(def.Tools) != 2 {
		t.Fatalf("def = %+v hooks %s", def, def.Hooks)
	}
}
