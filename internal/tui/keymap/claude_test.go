package keymap

import (
	"os"
	"testing"
)

// Claude Code's own default table (2.1.337's keybinding table, the
// Linux keys) loads without a diagnostic: every context and action name
// is known, aliased to sxh's, or read and dropped (KEY-11).
func TestClaudeCodeDefaultsLoad(t *testing.T) {
	data, err := os.ReadFile("testdata/claude-code-defaults.json")
	if err != nil {
		t.Fatal(err)
	}
	k := Default()
	for _, d := range k.ApplyJSON(data) {
		t.Errorf("diagnostic: %s (%s)", d, d.Kind)
	}
	// The table changes nothing that sxh binds differently on purpose.
	for _, tc := range []struct {
		ctx  Context
		keys string
		want Action
	}{
		{Composer, "shift+tab", AppCycleMode},
		{Composer, "ctrl+s", ComposerStash},
		{Composer, "ctrl+v", ComposerPasteImage},
		{Composer, "ctrl+x ctrl+k", AgentsStopAll},
		{Footer, "ctrl+p", FooterUp},
		{Footer, "x", FooterClose},
		{Select, "pgdown", SelectPageDown},
		{Select, "home", SelectFirst},
		{Tabs, "tab", TabsNext},
		{Tabs, "shift+tab", TabsPrev},
		{ModelPicker, "left", ModelPickerDecreaseEffort},
		{EffortSlider, "tab", EffortSliderToggleUltra},
		{ThemePicker, "ctrl+t", ThemeToggleSyntax},
		{Transcript, "ctrl+b", TranscriptPageUp},
		{Transcript, "end", TranscriptBottom},
		{DiffPanel, "ctrl+x b", AppCycleDiffBase},
		{Attachments, "backspace", AttachmentsRemove},
	} {
		keys, err := ParseKeys(tc.keys)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, c := range k.chain([]Context{tc.ctx}) {
			if b, ok := k.lookup(c, keys); ok {
				if b.Action != tc.want {
					t.Errorf("%s %q = %s, want %s", tc.ctx, tc.keys, b.Action, tc.want)
				}
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s %q is not bound", tc.ctx, tc.keys)
		}
	}
}

// Claude Code's action and context names are accepted in a user's file.
func TestClaudeCodeNamesInUserFile(t *testing.T) {
	k := Default()
	diags := k.ApplyJSON([]byte(`{"bindings": [
	  {"context": "Chat", "bindings": {"alt+m": "chat:cycleMode", "f5": "chat:stash", "space": "voice:pushToTalk"}},
	  {"context": "Footer", "bindings": {"k": "footer:up"}},
	  {"context": "ThemePicker", "bindings": {"f6": "theme:toggleSyntaxHighlighting"}},
	  {"context": "Transcript", "bindings": {"u": "scroll:halfPageUp"}},
	  {"context": "FeedbackSurvey", "bindings": {"f7": "feedbackSurvey:good"}}
	]}`))
	for _, d := range diags {
		t.Errorf("diagnostic: %s", d)
	}
	for _, tc := range []struct {
		ctx  Context
		keys string
		want Action
	}{
		{Composer, "alt+m", AppCycleMode},
		{Composer, "f5", ComposerStash},
		{Footer, "k", FooterUp},
		{ThemePicker, "f6", ThemeToggleSyntax},
		{Transcript, "u", TranscriptHalfPageUp},
	} {
		keys, _ := ParseKeys(tc.keys)
		if b, ok := k.lookup(tc.ctx, keys); !ok || b.Action != tc.want {
			t.Errorf("%s %q = %v %v, want %s", tc.ctx, tc.keys, b.Action, ok, tc.want)
		}
	}
	// A dropped action binds nothing: space still types.
	if _, ok := k.lookup(Composer, "space"); ok {
		t.Error("voice:pushToTalk bound the space key")
	}
	// A name that is neither sxh's nor Claude Code's is still refused.
	if d := k.ApplyJSON([]byte(`{"bindings": [{"context": "Chat", "bindings": {"f8": "chat:noSuch"}}]}`)); len(d) != 1 || d[0].Kind != DiagUnknownAction {
		t.Errorf("unknown action: %v", d)
	}
}
