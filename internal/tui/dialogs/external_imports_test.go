package dialogs

import (
	"strings"
	"testing"
)

// Claude Code 2.1.354 (live, captures cc-2.1.354/external-imports): No is
// focused, Enter confirms, Esc is No, a digit answers nothing.
func TestExternalImportsAsClaudeCode(t *testing.T) {
	e := env(nil)
	d := NewExternalImports([]string{"/o/x.md", "/o/y\x1b[31m.md"})
	got := plain(d.View(e, 110, 30))
	want := "  Allow external CLAUDE.md file imports?\n\n" +
		"  This project's CLAUDE.md or .claude/rules imports files outside the current working directory. Never allow\n  this for third-party repositories.\n\n" +
		"  External imports:\n    /o/x.md\n    /o/y"
	if !strings.Contains(got, want) || strings.Contains(got, "\x1b[31m.md") {
		t.Fatalf("got\n%s", got)
	}
	want = "https://code.claude.com/docs/en/security\n\n  ❯ No, disable external imports\n    Yes, allow external imports\n\n  enter to confirm · esc to disable"
	if !strings.Contains(got, want) {
		t.Fatalf("missing\n%s\nin\n%s", want, got)
	}
	if m, ok := act(t, e, d, key("enter")).(ExternalImportsMsg); !ok || m.Approved {
		t.Fatalf("enter = %+v", m)
	}
	d = NewExternalImports([]string{"/o/x.md"})
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("enter")).(ExternalImportsMsg); !ok || !m.Approved {
		t.Fatalf("yes = %+v", m)
	}
	d = NewExternalImports([]string{"/o/x.md"})
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("esc")).(ExternalImportsMsg); !ok || m.Approved {
		t.Fatalf("esc = %+v", m)
	}
}
