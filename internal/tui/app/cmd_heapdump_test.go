package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/heapdump"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// CMD-43: /heapdump is hidden, writes this client's heap profile and
// asks the daemon for its own; the record is in the form of Claude
// Code's (the paths, the memory split, how to open the file).
func TestHeapdumpRecord(t *testing.T) {
	c, ok := commands.Lookup("heapdump")
	if !ok || !c.Hidden {
		t.Fatalf("/heapdump: registered %v, hidden %v", ok, ok && c.Hidden)
	}
	old := heapdumpWrite
	t.Cleanup(func() { heapdumpWrite = old })
	var gotHome, gotName string
	heapdumpWrite = func(home, name, _ string) (heapdump.Result, error) {
		gotHome, gotName = home, name
		return heapdump.Result{HeapPath: "/home/dev/ses-1.heap.pprof", DiagPath: "/home/dev/ses-1-diagnostics.json",
			Diagnostics: heapdump.Diagnostics{RSS: 1 << 30, PeakRSS: 1 << 30, HeapInuse: 3 << 28}}, nil
	}
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("runtime.heapdump", map[string]any{"heap_path": "/srv/ses-1-sxh-daemon.heap.pprof",
			"diag_path": "/srv/ses-1-sxh-daemon-diagnostics.json", "report": "RSS 0.10 GB (peak 0.10 GB)"})
	}), append([]string{"heap_dump"}, recFeatures...)...)
	f.command("/heapdump")
	if gotHome != "/home/dev" || gotName != "ses-1" {
		t.Fatalf("dump of %q in %q", gotName, gotHome)
	}
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	want := "/home/dev/ses-1.heap.pprof\n/home/dev/ses-1-diagnostics.json\n\n" +
		"RSS 1.00 GB (peak 1.00 GB) — most memory is Go heap (inspect the .pprof)\n" +
		"  Go heap            0.75 GB  in profile\n" +
		"  goroutine stacks   0.00 GB  not in profile\n" +
		"  outside the heap   0.25 GB  not in profile (code/runtime/allocator)\n" +
		"  (no obvious leak indicators)\n\n" +
		"sxh-daemon:\n/srv/ses-1-sxh-daemon.heap.pprof\n/srv/ses-1-sxh-daemon-diagnostics.json\n\nRSS 0.10 GB (peak 0.10 GB)\n\n" +
		heapdump.Advice
	if p.Command != "heapdump" || p.out() != want {
		t.Fatalf("record %q:\n%s\nwant:\n%s", p.Command, p.out(), want)
	}
	var hp struct {
		Name string `json:"name"`
	}
	lastParams(t, f.link, "runtime.heapdump", &hp)
	if hp.Name != "ses-1" {
		t.Fatalf("runtime.heapdump name %q", hp.Name)
	}
}

// A failure is Claude Code's "Couldn't create heap dump: <why>"; an
// older daemon is not asked.
func TestHeapdumpFailureAndOldDaemon(t *testing.T) {
	old := heapdumpWrite
	t.Cleanup(func() { heapdumpWrite = old })
	heapdumpWrite = func(string, string, string) (heapdump.Result, error) {
		return heapdump.Result{}, errors.New("permission denied")
	}
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.command("/heapdump")
	wantRecord(t, f, "heapdump", "", "Couldn't create heap dump: permission denied", "", false)
	for _, m := range methodNames(f.link) {
		if m == "runtime.heapdump" {
			t.Fatal("a daemon without heap_dump was asked")
		}
	}
	heapdumpWrite = func(string, string, string) (heapdump.Result, error) {
		return heapdump.Result{HeapPath: "/h/a.heap.pprof", DiagPath: "/h/a-diagnostics.json"}, nil
	}
	f.command("/heapdump")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if !strings.HasPrefix(p.out(), "/h/a.heap.pprof\n/h/a-diagnostics.json\n\nRSS ") || strings.Contains(p.out(), "sxh-daemon") || !strings.HasSuffix(p.out(), heapdump.Advice) {
		t.Fatalf("record:\n%s", p.out())
	}
}

// CMD-49: the commands of Claude Code's availability table answer with
// its "isn't available with <provider>" notice; nothing reaches the
// daemon.
func TestServiceCommandNotice(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	before := len(f.link.Calls())
	f.command("/upgrade")
	scr := strings.Join(strings.Fields(f.screen()), " ")
	if !strings.Contains(scr, "∷ /upgrade isn't available with gateway. See https://code.claude.com/docs/en/feature-availability") {
		t.Fatalf("no notice:\n%s", f.screen())
	}
	if calls := f.link.Calls()[before:]; len(calls) != 0 {
		t.Fatalf("daemon calls: %v", methodNames(f.link)[before:])
	}
	if !f.m.comp.Empty() {
		t.Fatal("the composer keeps the command")
	}
	f.command("/design consent") // its arguments on a second row (2.1.354)
	f.mustContain("∷ /design isn't available with gateway.", "∷ Args from /design: consent")
}

// CMD-76: the commands Claude Code 2.1.339 registers that need
// Anthropic's account, cloud or apps answer the same way
// (docs/cc-parity/commands-audit.md §10).
func TestAnthropicOnlyCommandsNotice(t *testing.T) {
	for _, name := range []string{"login", "mobile", "passes", "setup-vertex"} {
		f := newTUI4Fixture(t, nil)
		f.command("/" + name)
		scr := strings.Join(strings.Fields(f.screen()), " ")
		if !strings.Contains(scr, "∷ /"+name+" isn't available with gateway.") {
			t.Fatalf("/%s:\n%s", name, f.screen())
		}
	}
	// What sxh implements itself is never blamed on the provider: where
	// a session does not offer it, the name is an unknown command.
	for _, name := range []string{"artifacts", "claude-api", "plugin-authoring", "artifact-diagramming", "design-sync"} {
		if ccServiceCommands[name] {
			t.Errorf("/%s is implemented by sxh but listed as an Anthropic-only command", name)
		}
	}
	f := newTUI4Fixture(t, nil)
	f.command("/claude-api")
	if scr := strings.Join(strings.Fields(f.screen()), " "); strings.Contains(scr, "isn't available with") || !strings.Contains(scr, "Unknown command: /claude-api") {
		t.Fatalf("/claude-api without the skill:\n%s", f.screen())
	}
	// Claude Code calls these unknown in such a session; so does sxh.
	for _, name := range []string{"limit-reset", "ultraplan", "version"} {
		f := newTUI4Fixture(t, nil)
		f.command("/" + name)
		if scr := strings.Join(strings.Fields(f.screen()), " "); !strings.Contains(scr, "∷ Unknown command: /"+name) {
			t.Fatalf("/%s:\n%s", name, f.screen())
		}
	}
}

// CMD-76: /workflow-launch-exec is a hidden stub with Claude Code's
// answer when no hand-off is pending.
func TestWorkflowLaunchExecStub(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.command("/workflow-launch-exec")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.out() != workflowLaunchNone {
		t.Fatalf("recorded %q", p.out())
	}
}
