package keymap

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// designPanel is the ? panel of design §2.4.6 in column-major order.
var designPanel = []string{
	"/ for commands",
	"@ for file paths",
	"pgup/pgdn to scroll",
	"ctrl+r to search prompts",
	"ctrl+end to jump to bottom",
	"esc esc to clear input",
	"ctrl+o to see full transcript",
	"ctrl+t to toggle tasks",
	`\ then enter for newline`,
	"ctrl+s to stash prompt",
	"ctrl+shift+_ to undo",
	"ctrl+z to suspend",
	"alt+p to switch model",
	"ctrl+g to edit in $EDITOR",
	"/keybindings to customize",
}

func render(hs []Hint) []string {
	out := make([]string, 0, len(hs))
	for _, h := range hs {
		out = append(out, h.Keys+" "+h.Text)
	}
	return out
}

// designAvail is what sxh supports today: everything but the gaps.
func designAvail(f string) bool { return f != FeatureShellMode && f != FeaturePasteImages }

func TestHintsDesignOrder(t *testing.T) {
	if got := render(Default().Hints(designAvail)); !reflect.DeepEqual(got, designPanel) {
		t.Errorf("Hints =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(designPanel, "\n"))
	}
	// With every feature available the gated gaps appear in place.
	all := render(Default().Hints(nil))
	if len(all) != len(designPanel)+2 || all[0] != "! for shell mode" {
		t.Errorf("Hints(nil) = %q", all)
	}
	idx := map[string]int{}
	for i, h := range all {
		idx[h] = i
	}
	if i := idx["ctrl+v to paste images"]; i != idx["ctrl+z to suspend"]+1 {
		t.Errorf("paste images hint at %d: %q", i, all)
	}
}

func TestHintsFeatureFilter(t *testing.T) {
	off := map[string]bool{FeatureTodos: true, FeatureFileList: true}
	got := render(Default().Hints(func(f string) bool { return designAvail(f) && !off[f] }))
	for _, h := range got {
		if strings.Contains(h, "toggle tasks") || strings.Contains(h, "file paths") {
			t.Errorf("gated hint shown: %q", h)
		}
	}
	if len(got) != len(designPanel)-2 {
		t.Errorf("got %d hints: %q", len(got), got)
	}
	// Client features (history search, stash, $EDITOR, /keybindings) are
	// never gated: a filter that refuses everything keeps them.
	none := render(Default().Hints(func(string) bool { return false }))
	for _, want := range []string{"ctrl+r to search prompts", "ctrl+s to stash prompt", "ctrl+g to edit in $EDITOR", "/keybindings to customize"} {
		if !slices.Contains(none, want) {
			t.Errorf("client hint %q gated: %q", want, none)
		}
	}
	if slices.Contains(none, "! for shell mode") || slices.Contains(none, "@ for file paths") {
		t.Errorf("daemon hints shown without gates: %q", none)
	}
}

func TestHintsFollowRebinding(t *testing.T) {
	k := Default()
	diags := k.ApplyJSON([]byte(`{"bindings": [
	  {"context": "global", "bindings": {
	    "ctrl+o": null, "alt+o": "app:toggleTranscript",
	    "ctrl+z": null,
	    "pgdown": null,
	    "ctrl+end": null, "alt+G": "scroll:bottom"
	  }},
	  {"context": "composer", "bindings": {"alt+u": "composer:undo", "ctrl+g": "command:diff"}}
	]}`))
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	got := render(k.Hints(designAvail))
	want := map[string]bool{
		"alt+o to see full transcript": true,
		"alt+u to undo":                true, // user key first
		"alt+g to jump to bottom":      true, // "alt+G": case-insensitive with alt
	}
	for _, h := range got {
		delete(want, h)
		switch {
		case strings.HasSuffix(h, "to suspend"):
			t.Errorf("unbound action still hinted: %q", h)
		case strings.HasSuffix(h, "to scroll"):
			t.Errorf("multi-key hint with an unbound action still shown: %q", h)
		case strings.HasSuffix(h, "in $EDITOR") && h != "ctrl+x ctrl+e to edit in $EDITOR":
			// ctrl+g went to /diff; the chord still opens the editor.
			t.Errorf("rebound key still hinted for the old action: %q", h)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing hints %v in %q", slicesOf(want), got)
	}
}

// A composer override of a global key hides the global hint: the ? panel
// describes the keys that work while typing.
func TestHintsComposerShadowsGlobal(t *testing.T) {
	k := Default()
	if diags := k.ApplyJSON([]byte(`{"bindings": [{"context": "composer", "bindings": {"ctrl+o": "command:status"}}]}`)); len(diags) != 0 {
		t.Fatal(diags)
	}
	for _, h := range render(k.Hints(nil)) {
		if strings.HasSuffix(h, "to see full transcript") {
			t.Errorf("shadowed global hint shown: %q", h)
		}
	}
}

func slicesOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range maps.Keys(m) {
		out = append(out, k)
	}
	return out
}
