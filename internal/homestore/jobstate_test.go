package homestore_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/homestore"
	"github.com/sxh-io/sxh/internal/jobstate"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

// jobFile reads jobs/<short>/state.json of the test session.
func (e *env) jobFile(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.m.Layout().Job(runtimedir.SessionShort(e.sid)), "state.json"))
	if err != nil {
		return nil
	}
	var js map[string]any
	if json.Unmarshal(b, &js) != nil {
		return nil
	}
	return js
}

// jobIs waits for the state file to have the given values.
func (e *env) jobIs(t *testing.T, what string, want map[string]string) map[string]any {
	t.Helper()
	var js map[string]any
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		js = e.jobFile(t)
		ok := js != nil
		for k, v := range want {
			got, _ := js[k].(string)
			ok = ok && got == v
		}
		if ok {
			return js
		}
		time.Sleep(20 * time.Millisecond)
	}
	b, _ := json.Marshal(js)
	t.Fatalf("%s: state.json = %s, want %v", what, b, want)
	return nil
}

// Knowledge 06:220 (OWN-036): state.json has Claude Code's states. A
// session without a prompt waits for its user ("blocked"); a finished
// turn is "done" (sxh wrote "idle"), with tempo "idle"; an explicit
// marker in the answer decides the state; a session that is not a
// background session costs no model request.
func TestJobStateOfASession(t *testing.T) {
	e := setup(t, nil)
	e.status(t)
	js := e.jobIs(t, "no prompt yet", map[string]string{"state": "blocked", "tempo": "blocked"})
	if _, has := js["spare"]; has {
		t.Fatalf("sxh has no pre-warmed sessions, so no spare key: %v", js)
	}

	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"I read the file.\n\nIt has three functions."}})
	e.turn(t, "what is in a.go?")
	js = e.jobIs(t, "a finished turn", map[string]string{"state": "done", "tempo": "idle", "detail": "It has three functions."})
	if out, _ := js["output"].(map[string]any); out == nil || out["result"] != "I read the file.\n\nIt has three functions." {
		t.Fatalf("output.result: %v", js)
	}
	if _, has := js["needs"]; has {
		t.Fatalf("needs without a block: %v", js)
	}
	if n := len(e.d.Fake().Requests()); n != 1 {
		t.Fatalf("a session that is not a background session asked the model %d times, want 1 (the turn)", n)
	}

	// A marker decides without the model.
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"I could not go on.\n\nBLOCKED: the deploy key is missing from the vault"}})
	e.turn(t, "deploy it")
	js = e.jobIs(t, "a blocked marker", map[string]string{"state": "blocked", "tempo": "blocked"})
	if needs, _ := js["needs"].(string); !strings.Contains(needs, "the deploy key is missing") {
		t.Fatalf("needs: %v", js)
	}

	// A turn that failed at the API.
	e.d.Fake().SetSteps(fake.ErrorStep{Err: errors.New("boom")})
	e.turn(t, "again")
	// Claude Code reads an API error it cannot place as something the
	// user can look at: blocked, with the error as the detail.
	e.jobIs(t, "a failed turn", map[string]string{"state": "blocked", "tempo": "blocked", "needs": "API error — see detail · agent: stream: boom", "detail": "agent: stream: boom"})

	// The timeline has the states in order.
	rows := readRows(t, filepath.Join(e.m.Layout().Job(runtimedir.SessionShort(e.sid)), "timeline.jsonl"))
	var states []string
	for _, r := range rows {
		s, _ := r["state"].(string)
		if len(states) == 0 || states[len(states)-1] != s {
			states = append(states, s)
		}
	}
	if got := strings.Join(states, " "); !strings.HasPrefix(got, "blocked working done working blocked working blocked") {
		t.Fatalf("timeline states: %s", got)
	}
}

// A pending permission prompt makes the tempo "blocked" and says what
// is needed, the state staying "working" (Claude Code 2.1.337).
func TestJobStateWaitingForAPermission(t *testing.T) {
	e := setup(t, nil)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "b1", Tool: "Bash", Args: json.RawMessage(`{"command":"touch made.txt"}`)},
		fake.TextStep{Chunks: []string{"RESULT: made the file"}},
	)
	tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, "make the file", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.jobIs(t, "a pending permission", map[string]string{"state": "working", "tempo": "blocked", "needs": "approve Bash: touch made.txt"})
	if _, err := e.d.App.TurnCancel(context.Background(), e.sid, tr.ID); err != nil {
		t.Fatal(err)
	}
	js := e.jobIs(t, "after the cancel", map[string]string{"state": "working", "tempo": "idle"})
	if _, has := js["needs"]; has {
		t.Fatalf("needs after the prompt is gone: %v", js)
	}
}

// OWN-036: the detail of a background session is written by the
// session's model (the fake provider is no Anthropic one), with Claude Code 2.1.351's request: its two system
// blocks, its user prompt, 3072 output tokens, no thinking, no effort. During a long turn the
// model is asked for the detail alone.
func TestJobStateOfABackgroundSessionIsWrittenByTheModel(t *testing.T) {
	defer homestore.SetJobTimings(30*time.Millisecond, 200*time.Millisecond, time.Hour)()
	on := true
	e := setup(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
		c.Agents.JobStateDetail = &on // daemontest turns it off
	})
	if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "background": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "end", MatchSystem: "HANDED OVER FOR THE USER'S OWN MERGE OR REVIEW", Then: "repeat_last", Steps: []fake.ScriptStep{
			{Text: []string{"```json\n{\"state\":\"done\",\"detail\":\"suite fixed, 12 tests pass\",\"tempo\":\"idle\",\"output\":{\"result\":\"All 12 tests pass.\"}}\n```"}},
		}},
		{Name: "mid", MatchSystem: "A user kicked off a", Then: "repeat_last", Steps: []fake.ScriptStep{
			{Text: []string{`{"state":"done","detail":"reading the failing tests","tempo":"active"}`}},
		}},
		{Name: "turn", Match: "fix the tests", Steps: []fake.ScriptStep{
			{Text: []string{"Three cases in the parser package are red."}, ToolCalls: []fake.ToolCall{{ID: "s1", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 2"}`)}}},
			{Text: []string{"I changed the fixture and ran the suite again; everything is green on my side."}},
		}},
	}})
	tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, "fix the tests", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Mid-turn: only the model's detail is taken, the state stays working.
	e.jobIs(t, "the mid-turn detail", map[string]string{"state": "working", "tempo": "active", "detail": "reading the failing tests"})
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if got, err := e.d.App.TurnGet(context.Background(), e.sid, tr.ID); err == nil && got.Status.Terminal() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	js := e.jobIs(t, "the model's verdict", map[string]string{"state": "done", "tempo": "idle", "detail": "suite fixed, 12 tests pass"})
	if out, _ := js["output"].(map[string]any); out == nil || out["result"] != "All 12 tests pass." {
		t.Fatalf("output.result: %v", js)
	}

	text := func(r providers.Request) string {
		var b strings.Builder
		for _, blk := range r.Messages[len(r.Messages)-1].Blocks {
			if tb, ok := blk.(providers.TextBlock); ok {
				b.WriteString(tb.Text)
			}
		}
		return b.String()
	}
	end := e.d.Fake().RequestsFor("end")
	if len(end) != 1 {
		t.Fatalf("%d end-of-turn requests, want 1", len(end))
	}
	r := end[0]
	if r.System != strings.Join(jobstate.SystemPrompt(false), "") || len(r.SystemBlocks) != 2 || r.MaxTokens != 3072 || r.Thinking != providers.ThinkingDisabled || r.Effort != "" || r.Helper || len(r.Tools) != 0 {
		t.Fatalf("end request: max %d thinking %v effort %q helper %v tools %d blocks %d system %.80q", r.MaxTokens, r.Thinking, r.Effort, r.Helper, len(r.Tools), len(r.SystemBlocks), r.System)
	}
	if turnReqs := e.d.Fake().RequestsFor("turn"); len(turnReqs) == 0 || r.Model != turnReqs[0].Model {
		t.Fatalf("end request model %q, want the session's model", r.Model)
	}
	want := "Current state: working (for 0m)\nTool calls so far: Bash\nUser's most recent ask: \"fix the tests\"\n\nAssistant message tail (last 121 chars):\nThree cases in the parser package are red.\nI changed the fixture and ran the suite again; everything is green on my side."
	if got := text(r); got != want {
		t.Fatalf("end prompt:\n%s\nwant:\n%s", got, want)
	}
	mid := e.d.Fake().RequestsFor("mid")
	if len(mid) == 0 {
		t.Fatal("no mid-turn request")
	}
	if mid[0].System != strings.Join(jobstate.SystemPrompt(true), "\n\n") || !strings.Contains(text(mid[0]), "Assistant message tail (last 42 chars):\nThree cases in the parser package are red.") {
		t.Fatalf("mid-turn request: %.80q / %s", mid[0].System, text(mid[0]))
	}
}

// Knowledge 02:47/02:48 (OWN-039): CLAUDE_CODE_PROJECT_DIR_NAME in a
// session's own environment names the project's folder under projects/
// (transcript, side files, memory), as in Claude Code only together
// with the configuration directory variable; an invalid name, or a name
// set by the project's own settings file, is not used.
func TestProjectDirNameFromTheSessionEnvironment(t *testing.T) {
	e := setup(t, nil)
	l := e.m.Layout()
	session := func(env map[string]any) string {
		t.Helper()
		var created struct {
			ID string `json:"id"`
		}
		params := map[string]any{"name": "named", "workspace_path": e.ws}
		if env != nil {
			params["settings"] = map[string]any{"env": env}
		}
		if err := e.c.Do(ctx(t), "session.create", params, &created); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.SessionAttach(ctx(t), created.ID, "admin"); err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	transcript := func(sid string) string {
		t.Helper()
		e.sid = sid
		e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
		e.turn(t, "hi")
		return e.status(t).Session.TranscriptPath
	}
	dflt := l.Project(e.ws)

	sid := session(map[string]any{"CLAUDE_CODE_PROJECT_DIR_NAME": "my-proj", "CLAUDE_CONFIG_DIR": filepath.Join(e.d.Dir, "cfg")})
	want := filepath.Join(l.Projects(), "my-proj", sid+".jsonl")
	if got := transcript(sid); got != want || !exists(want) {
		t.Fatalf("transcript %s, want %s", got, want)
	}
	if _, err := e.d.App.SessionUpdate(ctx(t), sid, "Named work", nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "custom-title.json in the named folder", func() bool {
		return exists(filepath.Join(l.Projects(), "my-proj", sid, "custom-title.json"))
	})
	if _, _, err := e.d.App.MemoryPut(ctx(t), sid, "project", "note.md", "---\nname: note\ndescription: a note\nmetadata:\n  type: project\n---\n\nKept.\n", false, "test"); err != nil {
		t.Fatal(err)
	}
	if p := filepath.Join(l.Projects(), "my-proj", "memory", "note.md"); !exists(p) {
		t.Fatalf("the project's memory is not in the named folder (%s)", p)
	}

	// The SXH_ name of the pair, with sxh's own directory variable.
	sid = session(map[string]any{"SXH_PROJECT_DIR_NAME": "other_1", "SXH_CONFIG_DIR": e.d.Dir})
	if got, want := transcript(sid), filepath.Join(l.Projects(), "other_1", sid+".jsonl"); got != want {
		t.Fatalf("transcript %s, want %s", got, want)
	}

	// Without the directory variable, or with an invalid name, the
	// folder is named after the path.
	for _, env := range []map[string]any{
		{"CLAUDE_CODE_PROJECT_DIR_NAME": "alone"},
		{"CLAUDE_CODE_PROJECT_DIR_NAME": "../up", "CLAUDE_CONFIG_DIR": e.d.Dir},
		{"CLAUDE_CODE_PROJECT_DIR_NAME": "con", "CLAUDE_CONFIG_DIR": e.d.Dir},
	} {
		sid = session(env)
		if got, want := transcript(sid), filepath.Join(dflt, sid+".jsonl"); got != want {
			t.Fatalf("%v: transcript %s, want %s", env, got, want)
		}
	}

	// The project's own settings file may not name the folder.
	if err := os.MkdirAll(filepath.Dir(settings.ProjectPath(e.ws)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.ProjectPath(e.ws), []byte(`{"env":{"CLAUDE_CODE_PROJECT_DIR_NAME":"stolen","CLAUDE_CONFIG_DIR":"/x"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sid = session(nil)
	if got, want := transcript(sid), filepath.Join(dflt, sid+".jsonl"); got != want {
		t.Fatalf("project settings: transcript %s, want %s", got, want)
	}
	if exists(filepath.Join(l.Projects(), "stolen")) {
		t.Fatal("the project's settings named the folder")
	}
}

// OWN-050: a session `sxh --bg` failed before it started (metadata
// start_error) is "failed" in state.json, with the detail as given and
// the prompt as the intent, as Claude Code 2.1.346 writes its job (live).
func TestJobStateOfASessionThatFailedBeforeStart(t *testing.T) {
	e := setup(t, nil)
	e.status(t)
	detail := "exit 1 before init — error: unknown option '--hard-fail'"
	if err := e.c.Do(ctx(t), "session.update", map[string]any{"session_id": e.sid,
		"metadata": map[string]string{"background": "1", "start_error": detail, "start_prompt": "hello"}}, nil); err != nil {
		t.Fatal(err)
	}
	e.jobIs(t, "failed before start", map[string]string{"state": "failed", "tempo": "idle", "detail": detail, "intent": "hello"})
}

// OWN-122: a fork's history is copied after its session.created, so its
// first state.json could say "no prompt yet" (blocked) and nothing wrote
// it again: a branch left behind with /branch sat under Needs input as
// `answer question`, `sxh agents --json` called it waiting for input,
// and the footer of other sessions counted it as an agent. The
// session.forked event, appended with the copied history, writes the
// state again: that of the last turn the fork was given.
func TestJobStateOfAForkIsItsLastCopiedTurn(t *testing.T) {
	e := setup(t, nil)
	e.status(t)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"OK."}})
	e.turn(t, "hello one")
	e.jobIs(t, "the source", map[string]string{"state": "done", "tempo": "idle"})

	fork, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{})
	if err != nil {
		t.Fatalf("fork: %v", err)
	}
	src := e.sid
	e.sid = fork.ID
	defer func() { e.sid = src }()
	e.jobIs(t, "a fork nothing ran in", map[string]string{"state": "done", "tempo": "idle"})

	// The file as session.created wrote it when the history was not
	// copied yet (the order the daemon had when it was seen live).
	path := filepath.Join(e.m.Layout().Job(runtimedir.SessionShort(fork.ID)), "state.json")
	js := e.jobFile(t)
	js["state"], js["tempo"] = "blocked", "blocked"
	b, _ := json.Marshal(js)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	e.m.OnEvent(ctx(t), "session.forked", fork.ID)
	if js := e.jobFile(t); js["state"] != "done" || js["tempo"] != "idle" {
		t.Fatalf("after session.forked: %v", js)
	}
}
