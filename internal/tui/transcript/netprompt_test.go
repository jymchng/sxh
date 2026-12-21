package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Claude Code 2.1.353 (D353-100, captures/cc-2.1.353/sandbox-site-prompt):
// the sites the sandbox blocked show under the call, collapsed or not;
// the question about one site is two rows there, and an allowed site
// has a green row.
func TestSandboxSiteRowsUnderTheCall(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "probe")
	f.call("T1", "c1", "Bash", map[string]any{"command": "curl -sS http://example.org/; curl -sS http://example.net/; curl -sS http://example.com/"})
	f.toolStarted("T1", "c1", "Bash")
	f.resultWith("T1", "c1", "Connection blocked by network allowlist", false, map[string]any{"exit_code": 0, "sandboxed": true, "cwd": "/home/dev/src/calc",
		"sandbox_blocked_hosts": []string{"example.org:80", "example.net", "example.com"}})
	f.toolEnded("T1", "c1", "Bash", false)
	o := opts()
	o.Auto = NewAutoRows()
	th := o.Theme

	// Nothing asked: every site is blocked.
	scr := screenText(m, f.s, 120, 30, o)
	if !strings.Contains(scr, "  Ran 1 shell command\n  ⎿ \u00a0Blocked example.org, example.net, example.com\n") {
		t.Fatalf("blocked row:\n%s", scr)
	}

	// The newest site is asked about; the others stay in the row.
	o.Auto.SetNet("c1", NetState{Asking: "example.com", KeyAlways: "ctrl+x y", KeyOnce: "ctrl+x o", KeyDeny: "ctrl+x d"})
	scr = screenText(m, f.s, 120, 30, o)
	want := "  Ran 1 shell command\n" +
		"  ⎿ \u00a0Blocked example.org, example.net\n" +
		"  ╭ Allow example.com in the sandbox?\n" +
		"  ╰ ctrl+x y always · ctrl+x o this session · ctrl+x d deny · https://code.claude.com/docs/en/sandboxing\n"
	if !strings.Contains(scr, want) {
		t.Fatalf("prompt rows:\n%s\nwant\n%s", scr, want)
	}
	// Colours: the blocked row in the error colour, the question in the
	// warning colour, the keys dim, the link an OSC 8 link.
	o.Hyperlinks = true
	raw := strings.Join(m.View(f.s, 120, 30, o), "\n")
	for _, part := range []string{
		th.Render(theme.Error, "Blocked example.org, example.net"),
		th.Render(theme.Subtle, "╭") + " " + th.Render(theme.Warning, "Allow example.com in the sandbox?"),
		"\x1b]8;;" + SandboxDocsURL,
	} {
		if !strings.Contains(raw, part) {
			t.Fatalf("missing styled %q in\n%q", part, raw)
		}
	}
	o.Hyperlinks = false

	// One allowed for the session, one denied, the last asked about.
	o.Auto.SetNet("c1", NetState{Asking: "example.org", KeyAlways: "ctrl+x y", KeyOnce: "ctrl+x o", KeyDeny: "ctrl+x d",
		Allowed: []NetAllowed{{Host: "example.net"}}})
	scr = screenText(m, f.s, 120, 30, o)
	want = "  ⎿ \u00a0Blocked example.com\n" +
		"  ⎿ \u00a0✔ Allowed example.net for this session\n" +
		"  ╭ Allow example.org in the sandbox?\n"
	if !strings.Contains(scr, want) {
		t.Fatalf("after an answer:\n%s", scr)
	}
	o.Auto.SetNet("c1", NetState{Allowed: []NetAllowed{{Host: "example.net"}, {Host: "example.org", Always: true}}})
	scr = screenText(m, f.s, 120, 30, o)
	want = "  ⎿ \u00a0Blocked example.com\n" +
		"  ⎿ \u00a0✔ Allowed example.net for this session\n" +
		"  ⎿ \u00a0✔ Always allowed example.org in this project\n"
	if !strings.Contains(scr, want) || strings.Contains(scr, "in the sandbox?") {
		t.Fatalf("all answered:\n%s", scr)
	}
	if raw := strings.Join(m.View(f.s, 120, 30, o), "\n"); !strings.Contains(raw, th.Render(theme.Success, "✔ Always allowed example.org in this project")) {
		t.Fatalf("the allowed row is not green:\n%q", raw)
	}
	// The expanded view has the same rows under the command's result.
	o.Detailed = true
	if scr = screenText(m, f.s, 120, 40, o); !strings.Contains(scr, want) {
		t.Fatalf("detailed:\n%s", scr)
	}
}

// With one blocked site the confirmation does not name it.
func TestSandboxSiteRowsOneSite(t *testing.T) {
	for _, c := range []struct {
		always bool
		want   string
	}{
		{false, "  Ran 1 shell command\n  ⎿ \u00a0✔ Allowed for this session\n"},
		{true, "  Ran 1 shell command\n  ⎿ \u00a0✔ Always allowed in this project\n"},
	} {
		m := New()
		f := newFx(t).withModel(m)
		f.at = t0.Add(-time.Minute)
		f.startTurn("T1", "probe")
		f.call("T1", "c1", "Bash", map[string]any{"command": "curl -sS http://example.org/"})
		f.toolStarted("T1", "c1", "Bash")
		f.resultWith("T1", "c1", "Connection blocked by network allowlist", false, map[string]any{"exit_code": 0, "sandboxed": true, "cwd": "/home/dev/src/calc",
			"sandbox_blocked_hosts": []string{"example.org"}})
		f.toolEnded("T1", "c1", "Bash", false)
		o := opts()
		o.Auto = NewAutoRows()
		o.Auto.SetNet("c1", NetState{Allowed: []NetAllowed{{Host: "example.org", Always: c.always}}})
		if scr := screenText(m, f.s, 120, 30, o); !strings.Contains(scr, c.want) || strings.Contains(scr, "Blocked") {
			t.Fatalf("always=%v:\n%s", c.always, scr)
		}
	}
}
