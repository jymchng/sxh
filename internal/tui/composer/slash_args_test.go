package composer

import "testing"

// A slash command's arguments are not a prompt: "/add-dir /h" must not
// open the mid-prompt command menu (COMP-15 is for prompts), or Enter
// would complete "/help" instead of submitting the path.
func TestSlashCommandArgumentIsNotAMidPromptCommand(t *testing.T) {
	m := menuModel(t)
	typeText(m, "/add-dir /hel")
	if m.MenuOpen() {
		t.Fatal("mid-prompt menu opened on a slash command's argument")
	}
	m.SetValue("")
	typeText(m, "please /hel")
	if !m.MenuOpen() {
		t.Fatal("mid-prompt menu should still open in a prompt")
	}
}
