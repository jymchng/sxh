package keymap

import "testing"

// MOD-114: one of Claude Code's actions sxh lists as inert is read as
// live once a feature registers it (the mods panels: abovePrompt:focus).
func TestRegisteredInertActionIsLive(t *testing.T) {
	a := Action("pane:grow")
	if _, inert := canonicalAction(Global, a); !inert {
		t.Fatal("pane:grow is not inert before it is registered")
	}
	RegisterAction(ActionInfo{Name: a})
	defer func() {
		reg.mu.Lock()
		delete(reg.actions, a)
		reg.mu.Unlock()
	}()
	if _, inert := canonicalAction(Global, a); inert {
		t.Fatal("a registered action is still inert")
	}
}
