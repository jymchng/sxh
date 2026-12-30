package server_test

// L3 tests of the overview's intent and prompt (feature overview_intent)
// and of generated session names (feature session_auto_name), as Claude
// Code 2.1.337 labels and names the jobs of its agents view
// (docs/cc-parity/agents-hub-parity.md §10).

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// titleRequests are the fake model's session title requests.
func titleRequests(reqs []providers.Request) []providers.Request {
	var out []providers.Request
	for _, r := range reqs {
		if strings.HasSuffix(r.System, ccprompt.SessionTitleSystem) {
			out = append(out, r)
		}
	}
	return out
}

func titleRequestText(r providers.Request) string {
	var b strings.Builder
	for _, m := range r.Messages {
		for _, blk := range m.Blocks {
			if t, ok := blk.(providers.TextBlock); ok {
				b.WriteString(t.Text)
			}
		}
	}
	return b.String()
}

// HUB-29: the overview carries the session's first prompt as intent, a
// running turn without an activity reads its prompt, and a shell job
// session is marked.
func TestOverviewIntentAndPrompt(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if e := overviewOf(t, c, sid); e.Intent != "" || e.ShellJob {
		t.Fatalf("a fresh session: intent %q shell_job %v", e.Intent, e.ShellJob)
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{
		// The rule matches the input as typed (spaces and a line break):
		// "say pong" missed it, and the turn answered at once, so the
		// running row was seen only when the poll was quick enough.
		{Match: `say\s+pong`, Steps: []fakeStep{{Text: []string{"pong"}, Hold: "first"}}},
		{Match: "and again", Steps: []fakeStep{{Text: []string{"pong 2"}}}},
	}})
	tr, err := c.TurnSubmitWith(ctx, sid, "say   pong\nand nothing else", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the running row reading its prompt", func() bool {
		e := overviewOf(t, c, sid)
		return e.Status == "running" && e.Activity == "say pong and nothing else"
	})
	if e := overviewOf(t, c, sid); e.Intent != "say pong and nothing else" {
		t.Fatalf("intent %q", e.Intent)
	}
	d.Fake().Release("first")
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	// A later prompt does not change the intent.
	submitAndWait(t, d, c, sid, "and again", "COMPLETED")
	// The turn reads COMPLETED before its job state (the end-of-turn
	// verdict) is recorded; until then the row reads the job's detail,
	// the prompt. Wait for the result, as TestFailedTurnCarriesErrorCodeAndRetryable.
	waitFor(t, "the row reading the second turn's result", func() bool { return overviewOf(t, c, sid).Activity == "pong 2" })
	if e := overviewOf(t, c, sid); e.Intent != "say pong and nothing else" {
		t.Fatalf("after a second prompt: intent %q activity %q", e.Intent, e.Activity)
	}

	// A shell job session is marked; a session that only ran a command
	// is not.
	job := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if _, err := c.SessionShell(ctx, job, "echo hi", client.ShellOptions{Async: true, Job: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the job's end", func() bool { e := overviewOf(t, c, job); return e.Shell != nil && e.Shell.State == "done" })
	if e := overviewOf(t, c, job); !e.ShellJob || e.Intent != "" {
		t.Fatalf("job session: shell_job %v intent %q", e.ShellJob, e.Intent)
	}
	// The mark survives a metadata update that does not name it.
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": job, "metadata": map[string]string{"tag": "x"}}, nil); err != nil {
		t.Fatal(err)
	}
	if !overviewOf(t, c, job).ShellJob {
		t.Fatal("a metadata update dropped shell_job")
	}
	plain := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if _, err := c.SessionShell(ctx, plain, "echo hi", client.ShellOptions{Async: true}); err != nil {
		t.Fatal(err)
	}
	if overviewOf(t, c, plain).ShellJob {
		t.Fatal("an async command without job marked the session")
	}
	if _, err := c.SessionShell(ctx, plain, "echo hi", client.ShellOptions{Job: true}); rpcCode(err) != -32602 {
		t.Fatalf("job without async: %v, want invalid params", err)
	}
}

// HUB-31, PROMPT-19: a session is titled at its first user prompt with
// Claude Code's title request (system prompt, <session> message, JSON
// schema); the title is its name, name_source "auto". A short prompt
// asks nothing, a renamed session keeps its name, and a titled session
// is not asked again.
func TestSessionAutoName(t *testing.T) {
	d, _ := startWS(t, func(c *configT) { on := true; c.Agents.AutoName = &on })
	ctx := context.Background()
	c := d.Client(t)
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{
		{Match: "<session>", Steps: []fakeStep{{Text: []string{`{"title":"calc.py bug"}`}}}, Then: "repeat_last"},
		{Match: "hi", Steps: []fakeStep{{Text: []string{"hello"}}}, Then: "repeat_last"},
		{Match: "calc.py", Steps: []fakeStep{{Text: []string{"done"}}}, Then: "repeat_last"},
	}})
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	// "hi" is too short for a title.
	submitAndWait(t, d, c, sid, "hi", "COMPLETED")
	const prompt = "Read calc.py and tell me the bug in one sentence."
	submitAndWait(t, d, c, sid, prompt, "COMPLETED")
	waitFor(t, "the title", func() bool {
		s, err := c.SessionGet(ctx, sid)
		return err == nil && s.Name == "calc.py bug"
	})
	if e := overviewOf(t, c, sid); e.NameSource != "auto" {
		t.Fatalf("name source %q", e.NameSource)
	}
	reqs := titleRequests(d.Fake().Requests())
	if len(reqs) != 1 {
		t.Fatalf("%d title requests, want 1", len(reqs))
	}
	// The short prompt is not in it either (Claude Code 2.1.358, live,
	// probe tt5 of 2026-12-30: "tt5 go" and a longer second prompt).
	if got, want := titleRequestText(reqs[0]), ccprompt.SessionTitleUser(prompt, ""); got != want {
		t.Fatalf("title request:\n%s\nwant:\n%s", got, want)
	}
	if string(reqs[0].OutputSchema) != ccprompt.SessionTitleSchema || len(reqs[0].Tools) != 0 || reqs[0].Thinking != providers.ThinkingDisabled {
		t.Fatalf("title request: %+v", reqs[0])
	}
	// Titled once.
	submitAndWait(t, d, c, sid, "and calc.py again please", "COMPLETED")
	if n := len(titleRequests(d.Fake().Requests())); n != 1 {
		t.Fatalf("%d title requests after the title was set", n)
	}
	// A renamed session keeps its name.
	renamed := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": renamed, "name": "mine"}, nil); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, renamed, prompt, "COMPLETED")
	if e := overviewOf(t, c, renamed); e.Name != "mine" || e.NameSource != "user" {
		t.Fatalf("renamed session: %q (%s)", e.Name, e.NameSource)
	}
	if n := len(titleRequests(d.Fake().Requests())); n != 1 {
		t.Fatalf("%d title requests for a renamed session", n)
	}
}

// HUB-31, PROMPT-19 (Claude Code 2.1.351, harness a-title-twice): an
// answer that is not a title is asked again at the end of the turn, the
// same request byte for byte; the next turn's end asks with both
// prompts; three requests in all.
func TestSessionAutoNameRefusesNonLabels(t *testing.T) {
	d, _ := startWS(t, func(c *configT) { on := true; c.Agents.AutoName = &on })
	c := d.Client(t)
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{
		{Match: "<session>", Steps: []fakeStep{{Text: []string{"I'm sorry, I cannot do that."}}}, Then: "repeat_last"},
		{Match: ".", Steps: []fakeStep{{Text: []string{"pong"}}}, Then: "repeat_last"},
	}})
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	submitAndWait(t, d, c, sid, "tell me about the parser module", "COMPLETED")
	waitFor(t, "the title request again after the turn", func() bool { return len(titleRequests(d.Fake().Requests())) == 2 })
	reqs := titleRequests(d.Fake().Requests())
	if a, b := titleRequestText(reqs[0]), titleRequestText(reqs[1]); a != b || a != ccprompt.SessionTitleUser("tell me about the parser module", "") {
		t.Fatalf("the second title request differs:\n%s\n%s", a, b)
	}
	// A turn that brings no new prompt (here a slash command line; in
	// the parity harness bgbashtui, a task notification) asks nothing:
	// the third request waits for the next prompt.
	submitAndWait(t, d, c, sid, "/no-such-command at all", "COMPLETED")
	time.Sleep(200 * time.Millisecond)
	if n := len(titleRequests(d.Fake().Requests())); n != 2 {
		t.Fatalf("%d title requests after a turn without a new prompt, want 2", n)
	}
	submitAndWait(t, d, c, sid, "and the lexer too", "COMPLETED")
	waitFor(t, "the third title request", func() bool { return len(titleRequests(d.Fake().Requests())) == 3 })
	reqs = titleRequests(d.Fake().Requests())
	if got, want := titleRequestText(reqs[2]), ccprompt.SessionTitleUser("tell me about the parser module\n\nand the lexer too", ""); got != want {
		t.Fatalf("third title request:\n%s\nwant:\n%s", got, want)
	}
	for i := 0; i < 2; i++ {
		submitAndWait(t, d, c, sid, "one more prompt here", "COMPLETED")
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(titleRequests(d.Fake().Requests())); n != 3 {
		t.Fatalf("%d title requests, want 3 at most", n)
	}
	if e := overviewOf(t, c, sid); e.Name != "l3" || e.NameSource != "" {
		t.Fatalf("name %q (%s) after unusable answers", e.Name, e.NameSource)
	}
}

// With agents.auto_name off (the test daemon's default) nothing is named.
func TestSessionAutoNameOff(t *testing.T) {
	d, _ := startWS(t)
	c := d.Client(t)
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "say pong", Steps: []fakeStep{{Text: []string{"pong"}}}}}})
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	submitAndWait(t, d, c, sid, "say pong please, now", "COMPLETED")
	for i := 0; i < 3; i++ {
		overviewOf(t, c, sid)
	}
	if n := len(titleRequests(d.Fake().Requests())); n != 0 {
		t.Fatalf("%d title requests with auto_name off", n)
	}
}

// Claude Code 2.1.339 makes no title request in -p: a session driven as
// by -p (entrypoint sdk-cli) is not titled.
func TestSessionAutoNameNotInPrintMode(t *testing.T) {
	d, _ := startWS(t, func(c *configT) { on := true; c.Agents.AutoName = &on })
	ctx := context.Background()
	c := d.Client(t)
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{
		{Match: "<session>", Steps: []fakeStep{{Text: []string{`{"title":"calc.py bug"}`}}}, Then: "repeat_last"},
		{Match: "calc.py", Steps: []fakeStep{{Text: []string{"done"}}}, Then: "repeat_last"},
	}})
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "Read calc.py and tell me the bug in one sentence.", "COMPLETED")
	time.Sleep(300 * time.Millisecond)
	if n := len(titleRequests(d.Fake().Requests())); n != 0 {
		t.Fatalf("%d title requests in print mode", n)
	}
}

// While a turn nobody typed runs (a background task's notice), the
// overview's row keeps the session's last answer, as Claude Code
// 2.1.358's agents view does (live, 2026-12-28): sxh showed the raw
// `<task-notification> <task-id>…` there.
func TestOverviewNoticeTurnKeepsTheLastAnswer(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{
		{Match: "task-notification", Steps: []fakeStep{{Text: []string{"the job finished"}, Hold: "notice"}}},
		{Match: "run the job", Steps: []fakeStep{{Text: []string{"started it"}}}},
	}})
	submitAndWait(t, d, c, sid, "run the job", "COMPLETED")
	waitFor(t, "the row reading the first answer", func() bool { return overviewOf(t, c, sid).Activity == "started it" })
	notice := "<task-notification>\n<task-id>prc_1</task-id>\n<status>completed</status>\n<summary>Background command \"job\" completed (exit code 0)</summary>\n</task-notification>"
	tr, err := c.TurnSubmitWith(ctx, sid, notice, client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the notice turn running", func() bool { return overviewOf(t, c, sid).Status == "running" })
	if e := overviewOf(t, c, sid); e.Activity != "started it" {
		t.Fatalf("the row of a running notice turn reads %q, want the last answer", e.Activity)
	}
	d.Fake().Release("notice")
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	waitFor(t, "the row reading the notice turn's answer", func() bool { return overviewOf(t, c, sid).Activity == "the job finished" })
}

// Feature hub_commands: the slash commands in session metadata
// hub_commands make the session need input, its row reading the oldest,
// until the metadata is cleared (by the client that runs them).
func TestOverviewPendingHubCommand(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	var caps struct {
		Features []string `json:"features"`
	}
	if err := c.Do(ctx, "runtime.capabilities", nil, &caps); err != nil || !strings.Contains(strings.Join(caps.Features, " "), "hub_commands") {
		t.Fatalf("hub_commands not advertised: %v", err)
	}
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": sid, "metadata": map[string]string{"hub_commands": `["/effort","/model"]`}}, nil); err != nil {
		t.Fatal(err)
	}
	if e := overviewOf(t, c, sid); e.Status != "needs_input" || e.Activity != "/effort" || e.PendingCommand != "/effort" {
		t.Fatalf("with commands waiting: status %q activity %q pending %q", e.Status, e.Activity, e.PendingCommand)
	}
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": sid, "metadata": map[string]string{"hub_commands": ""}}, nil); err != nil {
		t.Fatal(err)
	}
	if e := overviewOf(t, c, sid); e.Status == "needs_input" || e.PendingCommand != "" {
		t.Fatalf("after the commands were taken: status %q pending %q", e.Status, e.PendingCommand)
	}
}
