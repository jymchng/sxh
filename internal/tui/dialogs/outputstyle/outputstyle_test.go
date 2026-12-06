package outputstyle

import (
	"encoding/json"
	"testing"
)

func testList(t *testing.T) List {
	t.Helper()
	var l List
	if err := json.Unmarshal([]byte(`{"styles": [
	    {"name": "default", "description": "The standard voice", "source": "builtin"},
	    {"name": "explanatory", "description": "Explains\nat length", "source": "builtin"},
	    {"name": "Terse Mode", "description": "Short \u001b[31manswers", "source": "user", "path": "/home/u/.config/sxh/output-styles/terse.md"},
	    {"name": "plain", "source": "user"}],
	  "current": "terse-mode",
	  "problems": [{"path": "/home/u/project/.sxh/output-styles/bad.md", "message": "no frontmatter"}]}`), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNormalizeAndFind(t *testing.T) {
	for in, want := range map[string]string{"": "default", "  ": "default", "Terse Mode": "terse-mode", "terse-mode": "terse-mode", " A  b ": "a-b"} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	l := testList(t)
	if s, ok := l.Find("terse mode"); !ok || s.Name != "Terse Mode" {
		t.Fatalf("Find: %+v %v", s, ok)
	}
	if _, ok := l.Find("nope"); ok {
		t.Fatal("found a style that is not listed")
	}
	if got := l.Names(); got != "default, explanatory, Terse Mode, plain" {
		t.Fatalf("Names %q", got)
	}
}

// TOOL-65: Claude Code's /output-style output without an argument.
func TestListingIsClaudeCodesText(t *testing.T) {
	want := "Output style: Terse Mode\n\nAvailable styles:\n" +
		"- default: The standard voice\n" +
		"- explanatory: Explains\n" +
		"- Terse Mode (current): Short answers\n" +
		"- plain\n\n" +
		"Skipped style files:\n- /home/u/project/.sxh/output-styles/bad.md: no frontmatter\n\n" +
		"Usage: /output-style <style>"
	if got := testList(t).Listing(); got != want {
		t.Fatalf("Listing:\n%s\nwant:\n%s", got, want)
	}
	none := List{Styles: []Style{{Name: "default"}}}
	if got := none.Listing(); got != "Output style: default\n\nAvailable styles:\n- default (current)\n\nUsage: /output-style <style>" {
		t.Fatalf("no style set:\n%s", got)
	}
	gone := List{Styles: []Style{{Name: "default"}}, Current: "terse", CurrentMissing: true}
	if got := gone.Listing(); got != "Output style: terse (missing: its file was removed, so no style is applied)\n\nAvailable styles:\n- default\n\nUsage: /output-style <style>" {
		t.Fatalf("missing style:\n%s", got)
	}
}
