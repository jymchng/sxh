package application

import "testing"

// OWN-122: the unknown-command note does not count Claude Code's own
// model-only skill (keybindings-help) among "and N more"; a model-only
// skill of the user counts (Claude Code 2.1.358, live).
func TestBundledModelOnlySkillIsNotCounted(t *testing.T) {
	if modelOnlyCounts("keybindings-help") {
		t.Error("keybindings-help is counted")
	}
	if !modelOnlyCounts("uskill") {
		t.Error("a skill of the user is not counted")
	}
}
