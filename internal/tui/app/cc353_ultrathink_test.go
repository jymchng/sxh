package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Claude Code 2.1.353 (D353-62), measured on the composer's rainbow
// mark: the first word of a text that starts with "/" is a file path
// for the keyword only with two or more segments and an extension.
func TestUltrathinkTextPathRule(t *testing.T) {
	for text, want := range map[string]bool{
		"please ultrathink":           true,
		"see /src/x.go ultrathink":    true,
		"/src/x.go ultrathink please": true,
		"/a/b.c ultrathink":           true,
		"/A/b.c ultrathink":           true,
		"/a/b/c/d.go ultrathink":      true,
		"/a/.env ultrathink":          true,
		"/home/u/.bashrc ultrathink":  true,
		"/a_b/c.d ultrathink":         true,
		"/a.b/c.d ultrathink":         true,
		"/a+b/c.d ultrathink":         true,
		"/é/b.c ultrathink":           true,
		"/a/b..c ultrathink":          true,
		"/a/b.c_d ultrathink":         true,
		"/a/b.1 ultrathink":           true,
		"/a/b.c, ultrathink":          true,
		"/a/b.c: ultrathink":          true,
		"/a/b.c:12 ultrathink":        true,
		"/a/b.c:12:3 ultrathink":      true,
		"/a/b.c:12, ultrathink":       true,
		"/a/b.c\nultrathink":          true,
		"/model ultrathink":           false,
		"/foo ultrathink":             false,
		"/tmp ultrathink":             false,
		"/x.go ultrathink":            false,
		"/a/b ultrathink":             false,
		"/etc/hosts ultrathink":       false,
		"/x.go/y ultrathink":          false,
		"/a/b:c ultrathink":           false,
		"/a/b.go/c ultrathink":        false,
		"/a.b/c ultrathink":           false,
		"/a/b. ultrathink":            false,
		"/a/b.c-d ultrathink":         false,
		"/a b/c.go ultrathink":        false,
		"/a/b.cé ultrathink":          false,
		"/a/b.é ultrathink":           false,
		"/a/b.c; ultrathink":          false,
		"/a/b.c) ultrathink":          false,
		"/a/b.c. ultrathink":          false,
		"/a/b.c? ultrathink":          false,
		"/a/b.c:x ultrathink":         false,
		"/a/b.c:: ultrathink":         false,
		"/a/b.c,, ultrathink":         false,
		"/a/b.c:, ultrathink":         false,
		"/a//b.c ultrathink":          false,
		"//a/b.c ultrathink":          false,
		"/a/b.c/ ultrathink":          false,
		"/a/b.c#L1 ultrathink":        false,
		"/ ultrathink":                false,
	} {
		if got := ultrathinkText(text); got != want {
			t.Errorf("ultrathinkText(%q) = %v, want %v", text, got, want)
		}
	}
}

// A prompt that starts with a file path is sent as typed, with the
// keyword's effort and its rainbow mark; a slash-leading text that is
// no path by the keyword's rule is sent at the session's effort; an
// unknown command name is still reported.
func TestUltrathinkAfterLeadingPath(t *testing.T) {
	submitted := func(f *fixture) (string, string, bool) {
		calls := f.link.CallsTo("turn.submit")
		if len(calls) == 0 {
			return "", "", false
		}
		return calls[0].Args[1].(string), calls[0].Args[2].(daemonlink.SubmitOptions).Effort, true
	}
	f := modelFixture(t)
	f.typeText("/src/x.go ultrathink please")
	lines, _ := f.m.Render(f.m.w, f.m.h)
	marked := false
	for _, l := range lines {
		if strings.Contains(ansi.Strip(l), "/src/x.go ultrathink") {
			marked = strings.Contains(l, f.m.th.Render(rainbow[1], "l")+f.m.th.Render(rainbow[2], "t"))
		}
	}
	if !marked {
		t.Fatalf("no rainbow mark after a leading path:\n%s", f.screen())
	}
	f.key("enter")
	text, effort, ok := submitted(f)
	if !ok || text != "/src/x.go ultrathink please" || effort != "xhigh" {
		t.Fatalf("submitted %q effort %q (sent %v), want the text at xhigh\n%s", text, effort, ok, f.screen())
	}

	// A real slash command: no mark.
	g := modelFixture(t)
	g.typeText("/model ultrathink")
	lines, _ = g.m.Render(g.m.w, g.m.h)
	for _, l := range lines {
		if strings.Contains(ansi.Strip(l), "/model ultrathink") && strings.Contains(l, g.m.th.Render(rainbow[1], "l")) {
			t.Fatalf("rainbow mark on a slash command's argument:\n%s", g.screen())
		}
	}

	// Sent as a prompt (the name has a "/"), without the keyword.
	h := modelFixture(t)
	h.typeText("/a/b ultrathink four")
	h.key("enter")
	if text, effort, ok := submitted(h); !ok || text != "/a/b ultrathink four" || effort != "" {
		t.Fatalf("submitted %q effort %q (sent %v), want the text with no effort", text, effort, ok)
	}

	// A path that exists is a prompt too.
	p := modelFixture(t)
	p.typeText("/tmp is full")
	p.key("enter")
	if text, _, ok := submitted(p); !ok || text != "/tmp is full" {
		t.Fatalf("submitted %q (sent %v), want the text", text, ok)
	}

	// A name of command characters that is no path: unknown command.
	u := modelFixture(t)
	u.typeText("/nosuchzz ultrathink five")
	u.key("enter")
	if _, _, ok := submitted(u); ok {
		t.Fatal("an unknown command was sent as a prompt")
	}
	if s := u.screen(); !strings.Contains(s, "Unknown command: /nosuchzz") {
		t.Fatalf("no unknown-command notice:\n%s", s)
	}
}
