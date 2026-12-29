package main

import (
	"bytes"
	"context"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func TestParseFlags(t *testing.T) {
	cases := []struct {
		args          []string
		resume, id    string
		print, cont   bool
		rest          []string
		set           bool
		linear        bool
		theme, socket string
	}{
		{args: []string{"-r"}, set: true},
		{args: []string{"-r", "ses-1"}, set: true, id: "ses-1"},
		{args: []string{"--resume=ses-2"}, set: true, id: "ses-2"},
		{args: []string{"-c", "--theme", "light"}, cont: true, theme: "light"},
		// commander: -r [value] takes the next argument that is not an option.
		{args: []string{"-p", "-r", "ses-9", "list files"}, set: true, id: "ses-9", print: true, rest: []string{"list files"}},
		{args: []string{"-p", "-r", "--", "list files"}, set: true, print: true, rest: []string{"list files"}},
		{args: []string{"--screen-reader", "--socket", "/tmp/s.sock"}, linear: true, socket: "/tmp/s.sock"},
	}
	for _, c := range cases {
		o, err := parseFlags(c.args, io.Discard)
		if err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		if o.resume.set != c.set || o.resume.val != c.id || o.print != c.print || o.cont != c.cont ||
			o.linear != c.linear || o.theme != c.theme || o.socket != c.socket || strings.Join(o.args, "|") != strings.Join(c.rest, "|") {
			t.Fatalf("%v: got %+v", c.args, o)
		}
	}
	if _, err := parseFlags([]string{"--nope"}, io.Discard); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

func fakeWithSessions() *daemonlink.FakeLink {
	f := daemonlink.NewFake()
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	f.List = []state.SessionInfo{
		{ID: "ses-aaa1", Name: "old", WorkspacePath: "/w/calc", Status: "ACTIVE", UpdatedAt: at.Add(-time.Hour)},
		{ID: "ses-aaa2", Name: "new", WorkspacePath: "/w/calc/", Status: "IDLE", UpdatedAt: at},
		{ID: "ses-bbb1", Name: "archived", WorkspacePath: "/w/calc", Status: "ARCHIVED", UpdatedAt: at.Add(time.Hour)},
		{ID: "ses-ccc1", Name: "other", WorkspacePath: "/w/other", Status: "ACTIVE", UpdatedAt: at},
	}
	return f
}

func TestSelectSession(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		sel   selection
		input string
		want  string
		code  int
	}{
		{"continue picks the newest live session of the workspace", selection{cont: true, workspace: "/w/calc"}, "", "ses-aaa2", exitOK},
		{"continue with no session", selection{cont: true, workspace: "/w/none"}, "", "", exitNotFound},
		{"resume by full id", selection{resume: true, id: "ses-ccc1"}, "", "ses-ccc1", exitOK},
		{"resume by unique prefix", selection{resume: true, id: "ses-b"}, "", "ses-bbb1", exitOK},
		{"resume by name", selection{resume: true, id: "other"}, "", "ses-ccc1", exitOK},
		{"ambiguous prefix", selection{resume: true, id: "ses-aaa"}, "", "", exitNotFound},
		{"picker default", selection{resume: true, workspace: "/w/calc"}, "\n", "ses-aaa2", exitOK},
		{"picker second", selection{resume: true, workspace: "/w/calc"}, "2\n", "ses-aaa1", exitOK},
		{"picker invalid", selection{resume: true, workspace: "/w/calc"}, "9\n", "", exitError},
		{"new session", selection{name: "x", workspace: "/w/calc"}, "", "ses-fake", exitOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			got, code, err := selectSession(ctx, fakeWithSessions(), c.sel, strings.NewReader(c.input), &out)
			if got != c.want || code != c.code || (code == exitOK) != (err == nil) {
				t.Fatalf("got %q code %d err %v\n%s", got, code, err, out.String())
			}
		})
	}
	var out bytes.Buffer
	_, _, _ = selectSession(ctx, fakeWithSessions(), selection{resume: true, workspace: "/w/calc"}, strings.NewReader("\n"), &out)
	if !strings.Contains(out.String(), " 1. new") || strings.Contains(out.String(), "archived") {
		t.Fatalf("picker:\n%s", out.String())
	}
}

// LAUNCH-13, LAUNCH-14: the exit line names the reattach command, says
// when a turn is still running and counts the background work.
func TestPrintExitLine(t *testing.T) {
	// A launch without flags (an earlier test's launch may have set them).
	defer func(v string) { launchResumeFlags = v }(launchResumeFlags)
	launchResumeFlags = ""
	for _, tc := range []struct {
		info app.ExitInfo
		want string
	}{
		{app.ExitInfo{SessionID: "ses-1"}, "\nResume this session with:\nsxh --resume ses-1\n\n"},
		{app.ExitInfo{SessionID: "ses-1", Name: "calc\x1b[31m", Active: true}, "\nResume this session with:\nsxh --resume ses-1 (still running)\n\n"},
		{app.ExitInfo{SessionID: "ses-1", Shells: 2, Agents: 1}, "\nResume this session with:\nsxh --resume ses-1\n2 processes and 1 agent keep running in sxh-daemon\n\n"},
		{app.ExitInfo{SessionID: "ses-1", Active: true, Monitors: 1}, "\nResume this session with:\nsxh --resume ses-1 (still running)\n1 monitor keeps running in sxh-daemon\n\n"},
		{app.ExitInfo{SessionID: "ses-1", Shells: 1, Monitors: 2, Agents: 3}, "\nResume this session with:\nsxh --resume ses-1\n1 process, 2 monitors and 3 agents keep running in sxh-daemon\n\n"},
		{app.ExitInfo{}, ""},
		// /background: Claude Code's block in place of the resume line.
		{app.ExitInfo{SessionID: "93132ea8-0000", Active: true, Backgrounded: true}, backgroundedText(runtimedir.SessionShort("93132ea8-0000"))},
		// HUB-12: removed from the agents view, then Esc (Claude Code
		// 2.1.341's line, plain); left from the agents view: nothing.
		{app.ExitInfo{SessionID: "ses-1", Removed: true}, "\nYour session moved to the background. Resume it with: sxh --resume ses-1\n"},
		{app.ExitInfo{SessionID: "ses-1", NoResume: true}, ""},
	} {
		var b bytes.Buffer
		printExitLine(&b, tc.info)
		if b.String() != tc.want {
			t.Fatalf("%+v: got %q want %q", tc.info, b.String(), tc.want)
		}
	}
}

func TestDaemonPathsFollowDataDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SXH_DAEMON_SETTINGS", filepath.Join(dir, "missing.json"))
	t.Setenv("SXH_DATA_DIR", dir)
	t.Setenv("SXH_SOCKET_PATH", "")
	// Without a configured socket: the runtime directory decides, in a
	// folder of its own for this data dir (ARCH-12).
	rt := filepath.Join(dir, "rt")
	t.Setenv("SXH_RUNTIME_DIR", rt)
	socket, data, _ := daemonPaths("", "")
	if data != dir || filepath.Dir(filepath.Dir(socket)) != rt || filepath.Base(socket) != "sxh.sock" {
		t.Fatalf("socket %q data %q", socket, data)
	}
	if fi, err := os.Stat(filepath.Dir(socket)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("runtime dir: %v %v", fi, err)
	}
	t.Setenv("SXH_SOCKET_PATH", filepath.Join(dir, "explicit.sock"))
	if socket, _, _ = daemonPaths("", ""); socket != filepath.Join(dir, "explicit.sock") {
		t.Fatalf("SXH_SOCKET_PATH ignored: %q", socket)
	}
	if socket, _, _ = daemonPaths("", "/tmp/flag.sock"); socket != "/tmp/flag.sock" {
		t.Fatalf("flag ignored: %q", socket)
	}
}

// CONF-120: the start-up preferences come from the settings files and
// ~/.sxh.json; a tui.json of an older sxh is not read, only named in a
// warning, as is the daemon's old config.json.
func TestConfigFromSettings(t *testing.T) {
	c := configFrom(prefsOf(t, `{"theme":"light","timeFormat":"24-hour","prefersReducedMotion":true,"sxhTui":{"spinnerVerbs":"plain","mouse":false}}`), noEnv)
	if c.Theme != "light" || c.Motion != "reduced" || !c.Clock24 || c.SpinnerVerbs != "plain" || c.Mouse == nil || *c.Mouse || c.Title != nil {
		t.Fatalf("got %+v", c)
	}
	if c := configFrom(prefsOf(t, `{"sxhTui":{"motion":"off"},"prefersReducedMotion":true}`), noEnv); c.Motion != "off" {
		t.Fatalf("sxhTui.motion wins: %q", c.Motion)
	}
	dir := t.TempDir()
	if !autostartPref(dir) {
		t.Fatal("autostart is on by default")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"sxhTui":{"autostart":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if autostartPref(dir) {
		t.Fatal("sxhTui.autostart false ignored")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"sxhTui":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !autostartPref(dir) {
		t.Fatal("a broken file is the default")
	}
	// tui.json is named, never read.
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(`{"autostart":false,"theme":"light"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := formerFileNotes(dir, filepath.Dir(dir))
	if len(notes) == 0 || !strings.Contains(notes[0], "tui.json is not read any more: preferences are in ~/") || !strings.Contains(notes[0], "Set them again with /config") {
		t.Fatalf("notes %q", notes)
	}
	if formerFileNotes(t.TempDir(), "") != nil && len(formerFileNotes(t.TempDir(), "")) > 0 && strings.Contains(formerFileNotes(t.TempDir(), "")[0], "tui.json") {
		t.Fatal("a note without tui.json")
	}
}

// runHeadless drives headlessRun against a FakeLink with scripted events.
func runHeadless(t *testing.T, script func(f *daemonlink.FakeLink)) (int, string, string) {
	t.Helper()
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "calc"}}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "list files", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	script(f)
	select {
	case code := <-done:
		return code, out.String(), errw.String()
	case <-time.After(5 * time.Second):
		t.Fatal("headless run did not finish")
		return 0, "", ""
	}
}

func turnEvent(f *daemonlink.FakeLink, typ string, status string) state.Event {
	e := f.Event(typ, map[string]any{"turn_id": "turn-1", "status": status})
	e.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: status}
	return e
}

func assistant(f *daemonlink.FakeLink, text string) state.Event {
	e := f.Event("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemAssistant})
	e.Item = &state.Item{ID: "it-2", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemAssistant, Content: []byte(`{"text":"` + text + `"}`), Seq: e.Sequence}
	return e
}

func TestHeadlessPrintsReply(t *testing.T) {
	code, out, _ := runHeadless(t, func(f *daemonlink.FakeLink) {
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning), assistant(f, "calc.py and README.md"))
		f.Emit(turnEvent(f, "turn.completed", state.TurnCompleted))
	})
	if code != exitOK || out != "calc.py and README.md\n" {
		t.Fatalf("code %d out %q", code, out)
	}
}

// Claude Code's text output is the turn's final answer: the text after
// the last tool call, not every text of the turn (finding 15).
func TestHeadlessPrintsLastText(t *testing.T) {
	code, out, _ := runHeadless(t, func(f *daemonlink.FakeLink) {
		item := func(id, typ, content string) state.Event {
			e := f.Event("message.created", map[string]any{"item_id": id, "turn_id": "turn-1", "type": typ})
			e.Item = &state.Item{ID: id, SessionID: "ses-1", TurnID: "turn-1", Type: typ, Seq: e.Sequence, Content: []byte(content)}
			return e
		}
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning), item("it-2", state.ItemAssistant, `{"text":"I will create it."}`),
			item("it-3", state.ItemToolCall, `{"call_id":"c1","name":"Bash","arguments":{"command":"touch x"}}`),
			item("it-4", state.ItemAssistant, `{"text":"The marker file is there."}`))
		f.Emit(turnEvent(f, "turn.completed", state.TurnCompleted))
	})
	if code != exitOK || out != "The marker file is there.\n" {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestHeadlessLeavesApprovalPending(t *testing.T) {
	var fake *daemonlink.FakeLink
	code, _, errw := runHeadless(t, func(f *daemonlink.FakeLink) {
		fake = f
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning),
			f.Event("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"}))
	})
	if code != exitNeedsApprov || !strings.Contains(errw, "approval needed") || !strings.Contains(errw, "sxh --resume ses-1") {
		t.Fatalf("code %d stderr %q", code, errw)
	}
	if len(fake.CallsTo("permission.decide")) != 0 || len(fake.CallsTo("turn.cancel")) != 0 {
		t.Fatal("headless mode must leave the approval for another client")
	}
}

// A failure that is not the provider's: Claude Code's "Execution
// error" result on stdout, exit 1; the reason on stderr.
func TestHeadlessTurnFailed(t *testing.T) {
	code, out, errw := runHeadless(t, func(f *daemonlink.FakeLink) {
		started := turnEvent(f, "turn.started", state.TurnRunning)
		failed := turnEvent(f, "turn.completed", state.TurnFailed)
		failed.Turn.Error = "provider unavailable"
		f.Emit(started, failed)
	})
	if code != 1 || out != "Execution error" || !strings.Contains(errw, "provider unavailable") {
		t.Fatalf("code %d stdout %q stderr %q", code, out, errw)
	}
}

// A provider failure is printed as Claude Code 2.1.339 prints it: its
// text as the result on stdout (not the raw error), exit 1, nothing on
// stderr.
func TestHeadlessTurnFailedAPIErrorText(t *testing.T) {
	code, out, errw := runHeadless(t, func(f *daemonlink.FakeLink) {
		started := turnEvent(f, "turn.started", state.TurnRunning)
		failed := turnEvent(f, "turn.failed", state.TurnFailed)
		failed.Turn.Error = `agent: provider anthropic: provider anthropic: bad_request: 400 {"type":"error"} (request id: req_1)`
		failed.Turn.ErrorMessage = "Credit balance is too low"
		f.Emit(started, failed)
	})
	if code != 1 || out != "Credit balance is too low\n" || errw != "" {
		t.Fatalf("code %d stdout %q stderr %q", code, out, errw)
	}
}

// SIGINT ends the turn as Claude Code's print mode does: "Execution
// error" on stdout and status 0; SIGTERM ends the run with 143 and
// prints nothing.
func TestHeadlessSignals(t *testing.T) {
	for _, c := range []struct {
		sig  os.Signal
		code int
		out  string
	}{{os.Interrupt, 0, "Execution error"}, {syscall.SIGTERM, 143, ""}} {
		f := daemonlink.NewFake()
		f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw}
		sigs := make(chan os.Signal, 1)
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "list files", sigs) }()
		for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
			time.Sleep(time.Millisecond)
		}
		sigs <- c.sig
		select {
		case code := <-done:
			if code != c.code || out.String() != c.out || errw.String() != "" || len(f.CallsTo("turn.cancel")) != 1 {
				t.Errorf("%v: code %d stdout %q stderr %q", c.sig, code, out.String(), errw.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%v: the run did not end", c.sig)
		}
	}
}

// CONF-177: axScreenReader from the user settings selects the linear
// layout.
func TestAXScreenReaderSetting(t *testing.T) {
	if c := configFrom(prefsOf(t, `{"axScreenReader":true}`), noEnv); !c.ScreenReader {
		t.Fatalf("axScreenReader ignored: %+v", c)
	}
	if c := configFrom(prefsOf(t, `{}`), noEnv); c.ScreenReader {
		t.Fatal("screen reader on by default")
	}
}
