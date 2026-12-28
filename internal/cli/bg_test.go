package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

func bgParsed(t *testing.T, c *cmdline.Command, args ...string) *cmdline.Parsed {
	t.Helper()
	p, err := c.Parse(args)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// CONF-51: the sessions `sxh --bg` marks are listed by `sxh agents
// --json` until `sxh rm`; stop marks them stopped (listed with --all);
// logs, stop and rm find a session by short id or name, with Claude
// Code's messages.
func TestBackgroundSessionCommands(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := c.SessionCreate(ctx, "bg", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := s["id"].(string)
	if _, err := c.SessionCreate(ctx, "plain", ws, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": sid, "name": "fix the tests", "metadata": map[string]string{MetaBackground: BackgroundRunning}}, nil); err != nil {
		t.Fatal(err)
	}
	short := runtimedir.SessionShort(sid)
	// While a client shows them: the session a terminal started is
	// "interactive" and has no id and no state; the --bg one stays a
	// background session with both (Claude Code 2.1.358, live).
	plain, err := c.SessionCreate(ctx, "shown", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := plain["id"].(string)
	if _, err := c.SessionAttach(ctx, pid, "controller"); err != nil {
		t.Fatal(err)
	}
	shown, err := agentSessions(ctx, c, false, "")
	if err != nil || len(shown) != 2 {
		t.Fatalf("attached sessions: %+v %v", shown, err)
	}
	for _, a := range shown {
		switch a.SessionID {
		case pid:
			b, _ := json.Marshal(a)
			if a.Kind != "interactive" || strings.Contains(string(b), `"id"`) || strings.Contains(string(b), `"state"`) {
				t.Fatalf("an interactive session's entry: %s", b)
			}
		case sid:
			if a.Kind != "background" || a.ID != short || a.State != "working" {
				t.Fatalf("an attached background session's entry: %+v", a)
			}
		}
	}
	if err := c.Do(ctx, "session.detach", map[string]any{"session_id": pid}, nil); err != nil {
		t.Fatal(err)
	}
	// The listing's own client, as `sxh agents --json` is.
	_ = c.Close()
	c = d.Client(t)
	waitDetached(t, ctx, c, sid)
	list, err := agentSessions(ctx, c, false, "")
	if err != nil || len(list) != 1 || list[0].SessionID != sid || list[0].ID != short || list[0].Kind != "background" || list[0].Name != "fix the tests" {
		t.Fatalf("agents --json: %+v %v", list, err)
	}
	if list[0].Status != "idle" || list[0].WaitingFor != "" {
		t.Fatalf("an idle session: status %q waitingFor %q", list[0].Status, list[0].WaitingFor)
	}
	if l, _ := agentSessions(ctx, c, false, filepath.Join(d.Dir, "elsewhere")); len(l) != 0 {
		t.Fatalf("--cwd elsewhere: %+v", l)
	}
	e, err := MatchSession(ctx, c, "the tests", true)
	if err != nil || e.SessionID != sid {
		t.Fatalf("match by name part: %v %v", e, err)
	}
	if _, err := MatchSession(ctx, c, "nope", true); err == nil || err.Error() != "No session matching 'nope'. Run 'sxh agents' to list running sessions." {
		t.Fatalf("no match: %v", err)
	}
	var out bytes.Buffer
	if err := logsCmd(ctx, c, &out, bgParsed(t, logsCommand(), short)); err != nil {
		t.Fatalf("logs: %v", err)
	}
	out.Reset()
	// stop runs in its own process: its client leaves when it is done.
	sc := d.Client(t)
	if err := stopCmd(ctx, sc, &out, bgParsed(t, stopCommand(), short)); err != nil || out.String() != "stopped "+short+"\n" {
		t.Fatalf("stop: %q %v", out.String(), err)
	}
	_ = sc.Close()
	waitDetached(t, ctx, c, sid)
	if l, _ := agentSessions(ctx, c, false, ""); len(l) != 0 {
		t.Fatalf("a stopped session is listed without --all: %+v", l)
	}
	if l, _ := agentSessions(ctx, c, true, ""); len(l) != 1 || l[0].State != "stopped" {
		t.Fatalf("--all: %+v", l)
	}
	out.Reset()
	rm := &cmdline.Command{Name: "rm", Args: []cmdline.Arg{{Name: "<id>"}}, AnyArgs: true, Options: rmOptions, Text: rmCommand().Text}
	if err := rmCmd(ctx, c, &out, bgParsed(t, rm, short)); err != nil || out.String() != "removed "+short+"\n" {
		t.Fatalf("rm: %q %v", out.String(), err)
	}
	if l, _ := agentSessions(ctx, c, true, ""); len(l) != 0 {
		t.Fatalf("listed after rm: %+v", l)
	}
	if err := rmCmd(ctx, c, &out, bgParsed(t, rm)); err == nil || !strings.HasPrefix(err.Error(), "Usage: sxh rm <id>") {
		t.Fatalf("rm without id: %v", err)
	}
}

func waitDetached(t *testing.T, ctx context.Context, c *client.Client, sid string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if l, err := listed(ctx, c, false); err == nil {
			for _, e := range l {
				if e.SessionID == sid && e.AttachedClients == 0 {
					return
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the setup client is still attached")
}

// CONF-55: doctor lists the invalid settings the daemon's validation
// finds, as Claude Code's "Invalid settings" list, and exits 0 with
// warnings only.
func TestDoctorListsInvalidSettings(t *testing.T) {
	isolate(t)
	t.Setenv("SXH_SOCKET_PATH", filepath.Join(t.TempDir(), "none.sock"))
	old := doctorSettingsView
	t.Cleanup(func() { doctorSettingsView = old })
	doctorSettingsView = func(context.Context, string) (*doctorView, error) {
		var v doctorView
		err := json.Unmarshal([]byte(`{"files":[{"scope":"project","path":"/w/.sxh/settings.json","exists":true,"loaded":false,"skipped":"invalid","fatal":1}],
			"lines":["- /w/.sxh/settings.json › permissions.defaultMode: Invalid value \"x\"","  Suggested fix: Use one of: default, plan","- /h/settings.json: Invalid JSON"]}`), &v)
		return &v, err
	}
	var out bytes.Buffer
	doctor(context.Background(), &out)
	for _, want := range []string{"sxh doctor\n", "Daemon: not running", "- project: /w/.sxh/settings.json · not loaded (invalid)",
		"Invalid settings\n- /w/.sxh/settings.json › permissions.defaultMode: Invalid value \"x\"\n  Suggested fix: Use one of: default, plan\n- /h/settings.json: Invalid JSON\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

// doctor reports the problems of the terminal client's keybindings.json
// (the TUI's /doctor did before /doctor became the bundled skill).
func TestDoctorKeybindings(t *testing.T) {
	isolate(t)
	t.Setenv("SXH_SOCKET_PATH", filepath.Join(t.TempDir(), "none.sock"))
	if err := os.MkdirAll(sxhhome.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	kpath := filepath.Join(sxhhome.Dir(), "keybindings.json")
	if err := os.WriteFile(kpath, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	doctor(context.Background(), &out)
	if !strings.Contains(out.String(), "- "+kpath+": ") || !strings.Contains(out.String(), "delete it to use the default keys") {
		t.Fatalf("doctor output:\n%s", out.String())
	}
}

// `sxh agents --json` has Claude Code's status values and waitingFor
// (2.1.337: busy, waiting, idle; "permission prompt", "worker request",
// "input needed"); waitingFor is left out unless the session waits.
func TestAgentsJSONStatusAndWaitingFor(t *testing.T) {
	for _, tc := range []struct {
		e               client.OverviewEntry
		status, waiting string
	}{
		{client.OverviewEntry{Status: "running"}, "busy", ""},
		{client.OverviewEntry{Status: "queued"}, "busy", ""},
		{client.OverviewEntry{Status: "idle"}, "idle", ""},
		{client.OverviewEntry{Status: "failed"}, "idle", ""},
		{client.OverviewEntry{Status: "needs_input", NeedsInput: true, PendingApprovals: 2}, "waiting", "permission prompt"},
		{client.OverviewEntry{Status: "needs_input", NeedsInput: true, PendingInteractions: 1}, "waiting", "input needed"},
		{client.OverviewEntry{Status: "needs_input", NeedsInput: true, PendingApprovals: 1, Activity: "waiting for approval: SandboxNetworkAccess"}, "waiting", "sandbox request"},
		{client.OverviewEntry{Status: "needs_input", NeedsInput: true, PendingApprovals: 1, Activity: "approve SandboxNetworkAccess"}, "waiting", "sandbox request"},
		{client.OverviewEntry{Status: "needs_input", NeedsInput: true, PendingApprovals: 1, Activity: "allow network: example.com"}, "waiting", "sandbox request"},
		{client.OverviewEntry{Status: "needs_input", NeedsInput: true, ChildrenNeedInput: 1}, "waiting", "worker request"},
		{client.OverviewEntry{Status: "needs_input", NeedsInput: true}, "waiting", "input needed"},
		// A command replied from an agents view waits for a client:
		// Claude Code's session with the command's panel open.
		{client.OverviewEntry{Status: "needs_input", PendingCommand: "/effort"}, "waiting", "dialog open"},
	} {
		if st, w := jsonStatus(tc.e); st != tc.status || w != tc.waiting {
			t.Errorf("%+v: got %q %q, want %q %q", tc.e.Status, st, w, tc.status, tc.waiting)
		}
	}
	b, _ := json.Marshal(AgentSession{Status: "idle"})
	if strings.Contains(string(b), "waitingFor") {
		t.Fatalf("waitingFor of an idle session: %s", b)
	}
	b, _ = json.Marshal(AgentSession{Status: "waiting", WaitingFor: "permission prompt"})
	if !strings.Contains(string(b), `"waitingFor":"permission prompt"`) {
		t.Fatalf("waitingFor: %s", b)
	}
}

// Claude Code 2.1.346 (D346-07): `sxh rm` never removes a worktree that
// another session uses; it removes it once no other session does.
func TestRmKeepsAWorktreeAnotherSessionUses(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	repo, wt := filepath.Join(d.Dir, "repo"), filepath.Join(d.Dir, "wt")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q")
	git(repo, "commit", "-q", "--allow-empty", "-m", "first")
	git(repo, "worktree", "add", "-q", wt)
	// The worktree has work on no remote: a removal would need
	// --discard-unpushed. While another session uses it, it is not even
	// attempted.
	mk := func(name string) string {
		t.Helper()
		s, err := c.SessionCreate(ctx, name, wt, "")
		if err != nil {
			t.Fatal(err)
		}
		id := s["id"].(string)
		if _, err := c.SessionAttach(ctx, id, "controller"); err != nil {
			t.Fatal(err)
		}
		if err := c.Do(ctx, "session.update", map[string]any{"session_id": id, "name": name,
			"metadata": map[string]string{MetaBackground: BackgroundRunning, "worktree_path": wt, "worktree_repo": repo}}, nil); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := mk("first one"), mk("second one")
	_ = c.Close()
	c = d.Client(t)
	waitDetached(t, ctx, c, a)
	waitDetached(t, ctx, c, b)
	rm := &cmdline.Command{Name: "rm", Args: []cmdline.Arg{{Name: "<id>"}}, AnyArgs: true, Options: rmOptions, Text: rmCommand().Text}
	var out bytes.Buffer
	short := runtimedir.SessionShort(a)
	want := "removed " + short + "\nThe worktree " + wt + " stays: another session uses it.\n"
	if err := rmCmd(ctx, c, &out, bgParsed(t, rm, short)); err != nil || out.String() != want {
		t.Fatalf("rm of a session that shares its worktree: %q %v", out.String(), err)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the shared worktree was removed: %v", err)
	}
	// The last session of the worktree: the usual protection applies.
	out.Reset()
	short = runtimedir.SessionShort(b)
	if err := rmCmd(ctx, c, &out, bgParsed(t, rm, short)); err == nil || !strings.Contains(err.Error(), "--discard-unpushed") {
		t.Fatalf("rm of the last session of a worktree with unpushed work: %q %v", out.String(), err)
	}
}

// OWN-122, Claude Code 2.1.358 (live: `--bg` sessions, then SIGKILL of
// the background service and of the sessions' processes): the sessions
// read `state: failed` with no status and no pid, with --all only. In
// sxh a turn outlives a crash (it is resumed), so the case is a
// background session whose turn the daemon lost and gave up on: it read
// `state: working, status: idle`. A turn cut by `sxh daemon stop` reads
// "stopped" as before (Claude Code's `daemon stop`), and one the user
// interrupted stays "working".
func TestAgentsJSONLostTurnIsFailed(t *testing.T) {
	lost := client.OverviewEntry{SessionID: "ses_0123456789abcdef01234567", Name: "job", Status: "failed", TurnStatus: "INTERRUPTED"}
	if _, ok := agentSessionOf(lost, BackgroundRunning, false, 42); ok {
		t.Fatal("a failed job is listed without --all")
	}
	s, ok := agentSessionOf(lost, BackgroundRunning, true, 42)
	if !ok || s.State != "failed" || s.Status != "" || s.PID != 0 || s.WaitingFor != "" || s.Kind != "background" || s.ID == "" {
		t.Fatalf("lost turn: %+v %v", s, ok)
	}
	b, _ := json.Marshal(s)
	if strings.Contains(string(b), `"pid"`) || strings.Contains(string(b), `"status"`) {
		t.Fatalf("a failed job has no pid and no status: %s", b)
	}
	for name, e := range map[string]client.OverviewEntry{
		"cut by daemon stop":       {SessionID: lost.SessionID, Status: "stopped", TurnStatus: "INTERRUPTED"},
		"interrupted by the user":  {SessionID: lost.SessionID, Status: "idle", TurnStatus: "INTERRUPTED"},
		"a turn that ended failed": {SessionID: lost.SessionID, Status: "failed", TurnStatus: "FAILED"},
		"open in a terminal":       {SessionID: lost.SessionID, Status: "failed", TurnStatus: "INTERRUPTED", AttachedClients: 1},
	} {
		s, ok := agentSessionOf(e, BackgroundRunning, false, 42)
		if !ok || s.State == "failed" || s.PID != 42 {
			t.Errorf("%s: %+v %v", name, s, ok)
		}
	}
	if s, _ := agentSessionOf(client.OverviewEntry{SessionID: lost.SessionID, Status: "stopped", TurnStatus: "INTERRUPTED"}, BackgroundRunning, false, 42); s.State != "stopped" {
		t.Errorf("cut by daemon stop: state %q, want stopped", s.State)
	}
	// A session that is no background job is not listed as one.
	if _, ok := agentSessionOf(lost, "", true, 42); ok {
		t.Error("a session that was never in the background is listed as a failed job")
	}
}

// OWN-050: a background session that failed before it started is, as
// Claude Code 2.1.346 has its failed job (live): left out of `sxh agents
// --json`, listed with --all as state "failed" without pid and status;
// `sxh logs` cannot read it; `sxh attach` refuses it with Claude Code's
// text.
func TestStartFailedSession(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	s, err := c.SessionCreate(ctx, "hello", d.Dir, "")
	if err != nil {
		t.Fatal(err)
	}
	id := s["id"].(string)
	if _, err := c.SessionAttach(ctx, id, "controller"); err != nil {
		t.Fatal(err)
	}
	detail := "exit 1 before init — error: unknown option '--hard-fail'"
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": id, "name": "hello",
		"metadata": map[string]string{MetaBackground: BackgroundRunning, "start_error": detail, "start_prompt": "hello"}}, nil); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	c = d.Client(t)
	waitDetached(t, ctx, c, id)
	list, err := agentSessions(ctx, c, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.SessionID == id {
			t.Fatalf("listed without --all: %+v", a)
		}
	}
	list, err = agentSessions(ctx, c, true, "")
	if err != nil {
		t.Fatal(err)
	}
	var got *AgentSession
	for i := range list {
		if list[i].SessionID == id {
			got = &list[i]
		}
	}
	if got == nil || got.State != "failed" || got.Name != "hello" {
		t.Fatalf("--all: %+v", list)
	}
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), `"pid"`) || strings.Contains(string(b), `"status"`) {
		t.Fatalf("a failed job has no pid and no status: %s", b)
	}
	short := runtimedir.SessionShort(id)
	logs := &cmdline.Command{Name: "logs", Args: []cmdline.Arg{{Name: "<id|name>"}}, AnyArgs: true, Text: logsCommand().Text}
	var out bytes.Buffer
	if err := logsCmd(ctx, c, &out, bgParsed(t, logs, short)); err == nil ||
		err.Error() != "Couldn't read logs for "+short+" — session not found — it may have already ended" {
		t.Fatalf("logs: %v", err)
	}
	e, err := MatchSession(ctx, c, short, true)
	if err != nil || e.StartError != detail {
		t.Fatalf("match: %+v %v", e, err)
	}
	if got := StartFailedText(short, detail); got != "Session "+short+" can't start — exit 1 before init — error: unknown option '--hard-fail'" {
		t.Fatalf("attach refusal: %q", got)
	}
}
