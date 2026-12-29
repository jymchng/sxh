package history_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// L3 tests: a real daemon (daemontest) over the Unix socket, the SDK and
// the scripted fake provider.

type env struct {
	d   *daemontest.Daemon
	c   *client.Client
	sid string
	ws  string
}

func setup(t *testing.T, opts daemontest.Options) *env {
	t.Helper()
	// Writes run without approval here (the shipped default asks); the
	// shell still asks.
	configure := opts.Configure
	opts.Configure = func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
		if configure != nil {
			configure(c)
		}
		// These tests size conversations against small windows from the
		// request's estimate (system prompt + tool definitions +
		// messages). Dynamic workflows (on by default, as in Claude
		// Code) add the Workflow tool and the bundled workflow-authoring
		// skill to every request; they are turned off here so the
		// overhead stays the one the tests were sized for (no Workflow tool,
		// no bundled skills).
		sys := map[string]any{}
		if len(c.SystemSettings) > 0 {
			if err := json.Unmarshal(c.SystemSettings, &sys); err != nil {
				t.Fatal(err)
			}
		}
		if _, set := sys["enableWorkflows"]; !set {
			sys["enableWorkflows"] = false
		}
		if _, set := sys["disableBundledSkills"]; !set {
			sys["disableBundledSkills"] = true
		}
		c.SystemSettings, _ = json.Marshal(sys)
	}
	d := daemontest.Start(t, opts)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	e := &env{d: d, ws: ws}
	e.connect(t)
	created, err := e.c.SessionCreate(ctx(t), "l3", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	e.sid = created["id"].(string)
	e.attach(t)
	return e
}

func (e *env) connect(t *testing.T) { e.c = e.d.Client(t) }

func (e *env) attach(t *testing.T) {
	t.Helper()
	if _, err := e.c.SessionAttach(ctx(t), e.sid, "controller"); err != nil {
		t.Fatal(err)
	}
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func (e *env) submit(t *testing.T, input string) string {
	t.Helper()
	tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, input, client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return tr.ID
}

func (e *env) wait(t *testing.T, turnID, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		tr, err := e.d.App.TurnGet(context.Background(), e.sid, turnID)
		if err == nil {
			last = tr.Status.String()
			if last == want {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	tr, _ := e.d.App.TurnGet(context.Background(), e.sid, turnID)
	t.Fatalf("turn %s is %s, want %s (%s)", turnID, last, want, tr.Error)
}

func (e *env) run(t *testing.T, input string) string {
	t.Helper()
	id := e.submit(t, input)
	e.wait(t, id, "COMPLETED")
	return id
}

func (e *env) items(t *testing.T, includeRewound bool) []client.ConversationItem {
	t.Helper()
	items, err := e.c.ConversationListWith(ctx(t), e.sid, 0, 0, includeRewound)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func (e *env) events(t *testing.T, sid string) []string {
	t.Helper()
	evs, err := e.d.App.EventsReplay(context.Background(), sid, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.Type)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// requestText flattens a provider request's messages.
func requestText(req providers.Request) string {
	var b strings.Builder
	for _, m := range req.Messages {
		for _, blk := range m.Blocks {
			switch v := blk.(type) {
			case providers.TextBlock:
				b.WriteString(v.Text + "\n")
			case providers.ToolResultBlock:
				b.WriteString(v.Content + "\n")
			}
		}
	}
	return b.String()
}

// hasLine reports whether text has a line that is exactly line.
func hasLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l == line {
			return true
		}
	}
	return false
}

func lastRequest(t *testing.T, f *fake.Fake) providers.Request {
	t.Helper()
	reqs := f.Requests()
	if len(reqs) == 0 {
		t.Fatal("no provider request")
	}
	return reqs[len(reqs)-1]
}

func rpcCode(err error) int {
	var re *client.RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeArgs(path, content string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"path": path, "content": content})
	return b
}

// Steering is delivered at the next tool-round boundary: after the
// round's tool results, before the next model call.
func TestL3SteerDrainedAfterToolResults(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Write", Args: writeArgs("a.txt", "one")}}},
		fake.TextStep{Chunks: []string{"done"}},
		fake.TextStep{Chunks: []string{"queued answer"}},
	)
	turnID := e.submit(t, "start the work")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	res, err := e.c.TurnSteer(ctx(t), e.sid, turnID, "also do B", "k1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "pending" || res.InputID == "" {
		t.Fatalf("steer = %+v", res)
	}
	// Idempotent retry.
	again, err := e.c.TurnSteer(ctx(t), e.sid, turnID, "also do B", "k1")
	if err != nil || again.InputID != res.InputID {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	snap, err := e.c.SessionSnapshotGet(ctx(t), e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingSteers) != 1 || snap.PendingSteers[0].Input != "also do B" {
		t.Fatalf("pending steers = %+v", snap.PendingSteers)
	}
	f.Release("g1")
	e.wait(t, turnID, "COMPLETED")

	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if text := requestText(reqs[1]); !strings.Contains(text, "also do B") {
		t.Fatalf("steer not in second request:\n%s", text)
	}
	if strings.Contains(requestText(reqs[0]), "also do B") {
		t.Fatal("steer reached the model before the tool round ended")
	}
	// Order in the request: the tool result comes before the steer.
	resIdx, steerIdx := -1, -1
	for i, m := range reqs[1].Messages {
		for _, blk := range m.Blocks {
			switch v := blk.(type) {
			case providers.ToolResultBlock:
				if v.CallID == "c1" {
					resIdx = i
				}
			case providers.TextBlock:
				if strings.Contains(v.Text, "also do B") {
					steerIdx = i
				}
			}
		}
	}
	if resIdx < 0 || steerIdx < resIdx {
		t.Fatalf("tool result at %d, steer at %d", resIdx, steerIdx)
	}
	// Order in the stored conversation.
	var types []string
	for _, it := range e.items(t, false) {
		types = append(types, it.Type)
	}
	got := strings.Join(types, ",")
	if !strings.Contains(got, "tool_result,user_message,assistant_message") {
		t.Fatalf("items = %s", got)
	}
	evs := e.events(t, e.sid)
	if !contains(evs, "turn.steer_accepted") || !contains(evs, "turn.steered") {
		t.Fatalf("events = %v", evs)
	}

	// Steering a finished turn queues the input as a new turn.
	late, err := e.c.TurnSteer(ctx(t), e.sid, turnID, "one more thing", "")
	if err != nil {
		t.Fatal(err)
	}
	if late.Outcome != "queued" || late.QueuedTurnID == "" {
		t.Fatalf("late steer = %+v", late)
	}
	e.wait(t, late.QueuedTurnID, "COMPLETED")
	if !strings.Contains(requestText(lastRequest(t, f)), "one more thing") {
		t.Fatal("queued steer input not sent")
	}
}

// Manual compaction (full and ranged) replaces the summarised range in
// every later request, including after a restart.
func TestL3CompactionRoundTrip(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}},
		fake.TextStep{Chunks: []string{"second answer"}},
		fake.TextStep{Chunks: []string{"<summary>RANGE-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"third answer"}},
		fake.TextStep{Chunks: []string{"<summary>FULL-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"fourth answer"}},
	)
	e.run(t, "first question")
	t2 := e.run(t, "second question")

	// Ranged: everything before turn 2's prompt.
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{UpToTurnID: t2, Instructions: "keep names"})
	if err != nil {
		t.Fatal(err)
	}
	if ct.Metadata["kind"] != "compaction" {
		t.Fatalf("compaction turn metadata = %v", ct.Metadata)
	}
	e.wait(t, ct.ID, "COMPLETED")
	sumReq := lastRequest(t, f)
	// The range opens the conversation: the call forks it (the
	// conversation's system prompt, its messages, the compaction prompt
	// last) and writes nothing to the prompt cache, as Claude Code's
	// /compact (docs/cc-parity/prompt-caching.md).
	if !strings.Contains(requestText(sumReq), history.ForkSummaryMarker) || !strings.Contains(requestText(sumReq), "keep names") ||
		!strings.Contains(sumReq.System, "You are sxh") || !sumReq.Cache.SkipWrite {
		t.Fatalf("summary request system=%q cache=%+v", sumReq.System, sumReq.Cache)
	}
	if !strings.Contains(requestText(sumReq), "first question") || strings.Contains(requestText(sumReq), "second question") {
		t.Fatalf("ranged summary input wrong:\n%s", requestText(sumReq))
	}
	e.run(t, "third question")
	text := requestText(lastRequest(t, f))
	if strings.Contains(text, "first question") || !strings.Contains(text, "RANGE-SUMMARY") || !strings.Contains(text, "second question") {
		t.Fatalf("after ranged compaction:\n%s", text)
	}

	// Full.
	ct2, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct2.ID, "COMPLETED")
	// /compact reads the conversation up to its last round and keeps
	// that one, the last answer, after the summary (Claude Code 2.1.358;
	// 2.1.339 read everything and kept nothing).
	if full := requestText(lastRequest(t, f)); !strings.Contains(full, "third question") || strings.Contains(full, "third answer") ||
		!strings.Contains(full, history.ForkSummaryMarker) {
		t.Fatalf("full summary input wrong:\n%s", full)
	}
	rep, err := e.c.SessionContext(ctx(t), e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Compactions < 1 || rep.ContextWindow <= 0 || rep.EstimatedTokens <= 0 {
		t.Fatalf("context = %+v", rep)
	}
	if !contains(e.events(t, e.sid), "session.compacted") {
		t.Fatal("no session.compacted")
	}

	// Resume: the compaction survives a restart.
	e.d.Restart(t)
	e.connect(t)
	e.attach(t)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"after restart"}})
	e.run(t, "fourth question")
	text = requestText(lastRequest(t, e.d.Fake()))
	if !strings.Contains(text, "third answer") {
		t.Fatalf("the round /compact kept is gone after a restart:\n%s", text)
	}
	for _, gone := range []string{"first question", "second question", "third question"} {
		if strings.Contains(text, gone) {
			t.Fatalf("%q still in context after full compaction:\n%s", gone, text)
		}
	}
	if !strings.Contains(text, "FULL-SUMMARY") {
		t.Fatalf("summary missing after restart:\n%s", text)
	}

	// Nothing left to compact on an empty session.
	created, err := e.c.SessionCreate(ctx(t), "empty", e.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	empty := created["id"].(string)
	if _, err := e.c.SessionAttach(ctx(t), empty, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionCompact(ctx(t), empty, client.CompactOptions{}); rpcCode(err) != jsonrpc.CodeConflict {
		t.Fatalf("empty compaction: %v", err)
	}
}

// Automatic compaction triggers from the provider-reported usage.
func TestL3AutoCompactionFromUsage(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
	}})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 47000, OutputTokens: 10}},
		fake.TextStep{Chunks: []string{"<summary>AUTO-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"second answer"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	reqs := f.Requests()
	if len(reqs) != 3 {
		for i, r := range reqs {
			t.Logf("request %d: system %.60q text %.200q", i, r.System, requestText(r))
		}
		t.Fatalf("requests = %d", len(reqs))
	}
	if !strings.Contains(requestText(reqs[1]), history.ForkSummaryMarker) || reqs[1].System != reqs[2].System {
		t.Fatal("second request is not a summary call forking the conversation")
	}
	text := requestText(reqs[2])
	if strings.Contains(text, "first question") || !strings.Contains(text, "AUTO-SUMMARY") || !strings.Contains(text, "second question") {
		t.Fatalf("after auto compaction:\n%s", text)
	}
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, []string{"session.compacted"})
	if err != nil || len(evs) != 1 {
		t.Fatalf("compacted events = %d, %v", len(evs), err)
	}
	var p map[string]any
	_ = json.Unmarshal(evs[0].Payload, &p)
	if p["automatic"] != true {
		t.Fatalf("payload = %v", p)
	}

	// Disabled per session.
	if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "auto_compact": "false"}, nil); err != nil {
		t.Fatal(err)
	}
	// Over the threshold, under the blocking limit (27000).
	f.SetSteps(fake.TextStep{Chunks: []string{"third"}, Usage: providers.Usage{InputTokens: 24000}}, fake.TextStep{Chunks: []string{"fourth"}})
	e.run(t, "third question")
	e.run(t, "fourth question")
	if n := len(f.Requests()); n != 5 {
		for i, r := range f.Requests() {
			t.Logf("request %d: system %.60q text %.200q", i, r.System, requestText(r))
		}
		t.Fatalf("requests = %d (auto compaction should be off)", n)
	}
}

// Rewind (conversation and code), conflicts, force, unrewind and fork.
func TestL3RewindAndFork(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: writeArgs("a.txt", "v1\n")},
		fake.TextStep{Chunks: []string{"ok1"}},
		fake.ToolCallStep{CallID: "w2", Tool: "Write", Args: writeArgs("a.txt", "v2\n")},
		fake.TextStep{Chunks: []string{"ok2"}},
		fake.TextStep{Chunks: []string{"ok3"}},
	)
	t1 := e.run(t, "write v1")
	t2 := e.run(t, "write v2")
	file := filepath.Join(e.ws, "a.txt")

	cps, err := e.c.SessionCheckpoints(ctx(t), e.sid)
	if err != nil || len(cps) != 2 || cps[1].TurnID != t2 || len(cps[1].FilesChanged) != 1 {
		t.Fatalf("checkpoints = %+v, %v", cps, err)
	}
	changes, err := e.c.SessionChanges(ctx(t), e.sid, client.ChangesOptions{TurnID: t2, Diff: true})
	if err != nil || len(changes) != 1 || len(changes[0].Files) != 1 {
		t.Fatalf("changes = %+v, %v", changes, err)
	}
	if d := changes[0].Files[0].Diff; !strings.Contains(d, "-v1") || !strings.Contains(d, "+v2") {
		t.Fatalf("diff = %q", d)
	}

	// Dry run changes nothing.
	dry, err := e.c.SessionRewind(ctx(t), e.sid, t2, client.RewindOptions{DryRun: true})
	if err != nil || !dry.DryRun || readFile(t, file) != "v2\n" || len(e.items(t, false)) == 0 {
		t.Fatalf("dry run = %+v, %v", dry, err)
	}

	// A file changed outside the session is a conflict.
	if err := os.WriteFile(file, []byte("external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = e.c.SessionRewind(ctx(t), e.sid, t2, client.RewindOptions{})
	var re *client.RPCError
	if !errors.As(err, &re) || re.Code != jsonrpc.CodeConflict || !strings.Contains(re.Message+toJSON(re.Data), "rewind_conflict") {
		t.Fatalf("conflict = %v", err)
	}
	if readFile(t, file) != "external\n" {
		t.Fatal("conflicting rewind touched the file")
	}
	before := len(e.items(t, false))

	res, err := e.c.SessionRewind(ctx(t), e.sid, t2, client.RewindOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Prompt != "write v2" || res.ItemsHidden == 0 || !res.Forced || res.RewindID == "" {
		t.Fatalf("rewind = %+v", res)
	}
	if got := readFile(t, file); got != "v1\n" {
		t.Fatalf("file after rewind = %q", got)
	}
	visible := e.items(t, false)
	if len(visible) != before-int(res.ItemsHidden) {
		t.Fatalf("visible = %d, before %d, hidden %d", len(visible), before, res.ItemsHidden)
	}
	all := e.items(t, true)
	rewound := 0
	for _, it := range all {
		if it.Rewound {
			rewound++
			if it.TurnID != t2 {
				t.Fatalf("rewound item of turn %s", it.TurnID)
			}
		}
	}
	if rewound != int(res.ItemsHidden) {
		t.Fatalf("rewound flags = %d", rewound)
	}

	// Unrewind brings the conversation back (files stay).
	n, err := e.c.SessionUnrewind(ctx(t), e.sid, res.RewindID)
	if err != nil || n != res.ItemsHidden || len(e.items(t, false)) != before {
		t.Fatalf("unrewind = %d, %v", n, err)
	}

	// Conversation-only rewind after turn 1 leaves the file alone.
	conv, err := e.c.SessionRewind(ctx(t), e.sid, t1, client.RewindOptions{Mode: "conversation", Position: "after"})
	if err != nil || conv.Prompt != "" || readFile(t, file) != "v1\n" {
		t.Fatalf("conversation rewind = %+v, %v", conv, err)
	}
	e.run(t, "next")
	text := requestText(lastRequest(t, f))
	if strings.Contains(text, "write v2") || !strings.Contains(text, "write v1") {
		t.Fatalf("rewound items reached the model:\n%s", text)
	}
	// Unrewind now diverges.
	if _, err := e.c.SessionUnrewind(ctx(t), e.sid, conv.RewindID); rpcCode(err) != jsonrpc.CodeConflict {
		t.Fatalf("diverged unrewind = %v", err)
	}

	// Fork at turn 1.
	fork, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{AtTurnID: t1, Name: "forked"})
	if err != nil {
		t.Fatal(err)
	}
	forkItems, err := e.c.ConversationListWith(ctx(t), fork.ID, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(forkItems) == 0 {
		t.Fatal("fork has no items")
	}
	for _, it := range forkItems {
		if strings.Contains(string(it.Content), "write v2") || strings.Contains(string(it.Content), "next") && it.Type == "user_message" {
			t.Fatalf("fork copied a later item: %s", it.Content)
		}
	}
	if !contains(e.events(t, e.sid), "session.forked") || !contains(e.events(t, fork.ID), "session.forked") {
		t.Fatal("session.forked missing")
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// File snapshots persist across a restart and restore the pre-image.
func TestL3SnapshotRestoreAfterRestart(t *testing.T) {
	e := setup(t, daemontest.Options{})
	file := filepath.Join(e.ws, "b.txt")
	if err := os.WriteFile(file, []byte("original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"path":"b.txt"}`)},
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: writeArgs("b.txt", "changed\n")},
		fake.ToolCallStep{CallID: "w2", Tool: "Write", Args: writeArgs("new.txt", "fresh\n")},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	t1 := e.run(t, "change files")
	if readFile(t, file) != "changed\n" {
		t.Fatal("write did not happen")
	}
	e.d.Restart(t)
	e.connect(t)
	e.attach(t)

	snap, err := e.c.SessionSnapshotGet(ctx(t), e.sid)
	if err != nil {
		t.Fatal(err)
	}
	latest, _, _ := e.d.App.EventsLatest(context.Background(), e.sid)
	if snap.Session.ID != e.sid || snap.Cursor != latest || snap.ActiveTurn != nil || len(snap.QueuedTurns) != 0 || snap.LastSeq == 0 {
		t.Fatalf("snapshot = %+v (latest %d)", snap, latest)
	}

	changes, err := e.c.SessionChanges(ctx(t), e.sid, client.ChangesOptions{Diff: true})
	if err != nil || len(changes) != 1 || len(changes[0].Files) != 2 {
		t.Fatalf("changes = %+v, %v", changes, err)
	}
	for _, fc := range changes[0].Files {
		switch fc.Path {
		case "b.txt":
			if fc.Status != "modified" || !strings.Contains(fc.Diff, "-original") {
				t.Fatalf("b.txt change = %+v", fc)
			}
		case "new.txt":
			if fc.Status != "added" || !strings.Contains(fc.Diff, "+fresh") {
				t.Fatalf("new.txt change = %+v", fc)
			}
		}
	}
	res, err := e.c.SessionRewind(ctx(t), e.sid, t1, client.RewindOptions{Mode: "code"})
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, file) != "original\n" {
		t.Fatal("pre-image not restored")
	}
	if _, err := os.Stat(filepath.Join(e.ws, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("created file not removed: %v (%+v)", err, res.Files)
	}
	if res.ItemsHidden != 0 || len(e.items(t, false)) == 0 {
		t.Fatal("code-only rewind hid conversation items")
	}
}

// session.snapshot carries the live state of a busy session.
func TestL3SessionSnapshotWhileBusy(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "s1", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo hi"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	t1 := e.submit(t, "run shell")
	deadline := time.Now().Add(10 * time.Second)
	var snap *client.SessionSnapshot
	for time.Now().Before(deadline) {
		var err error
		snap, err = e.c.SessionSnapshotGet(ctx(t), e.sid)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.PendingApprovals) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if snap.ActiveTurn == nil || snap.ActiveTurn.ID != t1 || len(snap.PendingApprovals) != 1 {
		t.Fatalf("busy snapshot = %+v", snap)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "queued one", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	t2 := q.ID
	if _, err := e.c.TurnSteer(ctx(t), e.sid, t1, "steer while waiting", ""); err != nil {
		t.Fatal(err)
	}
	snap, err = e.c.SessionSnapshotGet(ctx(t), e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.QueuedTurns) != 1 || snap.QueuedTurns[0].ID != t2 || len(snap.PendingSteers) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	// An observer may read the snapshot but cannot steer.
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx(t), e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.SessionSnapshotGet(ctx(t), e.sid); err != nil {
		t.Fatal(err)
	}
	var appr struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(snap.PendingApprovals[0], &appr)
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx(t), e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := apr.Approve(ctx(t), appr.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.wait(t, t1, "COMPLETED")
	// The queued prompt was taken by turn 1 at its tool round (mid-turn
	// delivery, COMP-31) instead of running as a turn of its own.
	e.wait(t, t2, "CANCELLED")
	// The steer and the queued prompt reached turn 1 (after the shell
	// result), the steer first.
	second := requestText(f.Requests()[1])
	si, qi := strings.Index(second, "steer while waiting"), strings.Index(second, "while you were working:\nqueued one")
	if si < 0 || qi < si {
		t.Fatalf("steer at %d, queued prompt at %d:\n%s", si, qi, second)
	}
	if n := len(f.Requests()); n != 2 {
		t.Fatalf("requests = %d, want 2", n)
	}
	tail, err := e.c.ToolOutputTailGet(ctx(t), e.sid, "s1")
	if err != nil || !tail.Done || !strings.Contains(tail.Data, "hi") {
		t.Fatalf("tail = %+v, %v", tail, err)
	}
}

// Side questions answer from the session but are never stored.
func TestL3SideQueryNotPersisted(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"main answer"}},
		fake.TextStep{Chunks: []string{"side ", "answer"}, Usage: providers.Usage{InputTokens: 40, OutputTokens: 2}},
	)
	e.run(t, "main question")
	items := len(e.items(t, false))
	latest, _, _ := e.d.App.EventsLatest(context.Background(), e.sid)
	stream, err := e.c.Subscribe(ctx(t), e.sid, latest, 64)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.c.SessionSideQuery(ctx(t), e.sid, "what file was that?", "q1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Answer != "side answer" || res.QueryID != "q1" {
		t.Fatalf("side query = %+v", res)
	}
	req := lastRequest(t, f)
	if !strings.Contains(requestText(req), "main question") || !strings.Contains(requestText(req), "what file was that?") || !strings.Contains(requestText(req), "This is a side question from the user.") ||
		!req.Cache.SkipWrite {
		t.Fatalf("side request = %s / %s", req.System, requestText(req))
	}
	deltas := ""
	timeout := time.After(5 * time.Second)
	for deltas != "side answer" {
		select {
		case ev, ok := <-stream.C:
			if !ok {
				t.Fatal("stream closed")
			}
			if ev.Type == "side_query.delta" {
				var p map[string]any
				_ = json.Unmarshal(ev.Payload, &p)
				deltas += p["delta"].(string)
			}
		case <-timeout:
			t.Fatalf("deltas = %q", deltas)
		}
	}
	// Nothing is stored but the request's usage (CMD-26): one
	// usage.recorded with the side question's purpose, so the session's
	// totals and cost count it.
	if len(e.items(t, false)) != items {
		t.Fatal("side query persisted items")
	}
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, latest, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	usages := 0
	for _, ev := range evs {
		if ev.Type != "usage.recorded" {
			t.Fatalf("side query stored %s", ev.Type)
		}
		var p map[string]any
		_ = json.Unmarshal(ev.Payload, &p)
		if p["purpose"] != "side_question" || p["query_id"] != "q1" {
			t.Fatalf("usage.recorded = %v", p)
		}
		usages++
	}
	if usages != 1 {
		t.Fatalf("usage.recorded events: %d", usages)
	}

	// Cancellation.
	f.SetSteps(fake.ScriptStep{Hold: "sq", Text: []string{"never"}})
	var wg sync.WaitGroup
	wg.Add(1)
	var qerr error
	go func() {
		defer wg.Done()
		_, qerr = e.c.SessionSideQuery(ctx(t), e.sid, "slow?", "q2")
	}()
	if err := f.WaitHeld(ctx(t), "sq"); err != nil {
		t.Fatal(err)
	}
	// The connection stays usable while the side query runs.
	if _, err := e.c.SessionGet(ctx(t), e.sid); err != nil {
		t.Fatal(err)
	}
	ok, err := e.c.SessionSideQueryCancel(ctx(t), e.sid, "q2")
	if err != nil || !ok {
		t.Fatalf("cancel = %v, %v", ok, err)
	}
	wg.Wait()
	if qerr == nil {
		t.Fatal("cancelled side query succeeded")
	}
}

// An observer cannot steer, compact, rewind, fork or ask side questions.
func TestL3ObserverDenied(t *testing.T) {
	e := setup(t, daemontest.Options{})
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"a"}})
	t1 := e.run(t, "q")
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx(t), e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	c := ctx(t)
	calls := map[string]func() error{
		"turn.steer": func() error { _, err := obs.TurnSteer(c, e.sid, t1, "x", ""); return err },
		"session.compact": func() error {
			_, err := obs.SessionCompact(c, e.sid, client.CompactOptions{})
			return err
		},
		"session.rewind": func() error {
			_, err := obs.SessionRewind(c, e.sid, t1, client.RewindOptions{})
			return err
		},
		"session.fork": func() error { _, err := obs.SessionFork(c, e.sid, client.ForkOptions{}); return err },
		"session.side_query": func() error {
			_, err := obs.SessionSideQuery(c, e.sid, "x", "")
			return err
		},
		"session.unrewind": func() error { _, err := obs.SessionUnrewind(c, e.sid, "rw"); return err },
	}
	for name, call := range calls {
		if code := rpcCode(call()); code != jsonrpc.CodeDenied {
			t.Fatalf("%s as observer: code %d", name, code)
		}
	}
	// Reads are allowed.
	if _, err := obs.SessionContext(c, e.sid); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.SessionCheckpoints(c, e.sid); err != nil {
		t.Fatal(err)
	}
	if out, err := obs.SessionExport(c, e.sid, client.ExportOptions{}); err != nil || !strings.Contains(out, "q") {
		t.Fatalf("export = %q, %v", out, err)
	}
}

// A long history replays over the Unix socket without hangs, gaps or
// duplicates.
func TestL3LongHistoryResume(t *testing.T) {
	if testing.Short() {
		t.Skip("long history")
	}
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	calls := make([]fake.ToolCall, 60)
	for i := range calls {
		calls[i] = fake.ToolCall{Name: "Read", Args: json.RawMessage(`{"file_path":"."}`)}
	}
	var latest int64
	start := time.Now()
	for i := 0; latest < 2000 && i < 40; i++ {
		f.SetSteps(fake.MultiToolCallStep{Calls: calls}, fake.TextStep{Chunks: []string{"ok"}})
		e.run(t, "round")
		latest, _, _ = e.d.App.EventsLatest(context.Background(), e.sid)
	}
	if latest < 2000 {
		t.Fatalf("only %d events", latest)
	}
	t.Logf("generated %d events in %v", latest, time.Since(start))
	start = time.Now()
	e.d.Restart(t)
	c := e.d.Client(t)
	snap, err := c.SessionSnapshotGet(ctx(t), e.sid)
	if err != nil || snap.Cursor != latest {
		t.Fatalf("snapshot cursor = %v, %v (want %d)", snap, err, latest)
	}
	stream, err := c.Subscribe(ctx(t), e.sid, 0, 32)
	if err != nil {
		t.Fatal(err)
	}
	var want int64 = 1
	timeout := time.After(30 * time.Second)
	for want <= latest {
		select {
		case ev, ok := <-stream.C:
			if !ok {
				t.Fatalf("stream ended at %d: %v", want, stream.Err())
			}
			if ev.Sequence == 0 {
				continue // ephemeral
			}
			if ev.Sequence != want {
				t.Fatalf("got sequence %d, want %d", ev.Sequence, want)
			}
			want++
		case <-timeout:
			t.Fatalf("replay hung at %d of %d", want, latest)
		}
	}
	t.Logf("replayed %d events in %v", latest, time.Since(start))
}

// Every BE-B method and feature is advertised, with its role.
func TestL3CapabilitiesAndRoles(t *testing.T) {
	e := setup(t, daemontest.Options{})
	var caps struct {
		Methods  []string `json:"methods"`
		Features []string `json:"features"`
	}
	if err := e.c.Do(ctx(t), "runtime.capabilities", nil, &caps); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{
		"turn_steer", "tool_output_stream", "artifacts_read", "compaction", "auto_compaction", "context_accounting",
		"session_fork", "session_rewind", "file_snapshots", "session_changes", "session_export", "side_query", "session_snapshot",
	} {
		if !contains(caps.Features, f) {
			t.Errorf("feature %s not advertised", f)
		}
	}
	roles := map[string]string{
		"turn.steer": "controller", "tool.output_tail": "observer", "artifact.get": "observer",
		"session.compact": "controller", "session.context": "observer", "session.fork": "controller",
		"session.rewind": "controller", "session.unrewind": "controller", "session.checkpoints": "observer",
		"session.changes": "observer", "session.export": "observer", "session.side_query": "controller",
		"session.side_query.cancel": "controller", "session.snapshot": "observer",
	}
	for m, role := range roles {
		if !contains(caps.Methods, m) {
			t.Errorf("method %s not advertised", m)
			continue
		}
		spec, ok := e.d.Server.Spec(m)
		if !ok || string(spec.Role) != role {
			t.Errorf("%s role = %q, want %s", m, spec.Role, role)
		}
	}
	if spec, _ := e.d.Server.Spec("session.fork"); spec.Transport != "controller" {
		t.Errorf("session.fork transport = %q", spec.Transport)
	}
}

// Oversized tool output is kept whole as an artifact and readable in
// pages through artifact.get.
func TestL3ToolOutputArtifact(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Tools.MaxOutputBytes = 16 << 10 // model-visible tool output
	}})
	if err := os.WriteFile(filepath.Join(e.ws, "big.txt"), []byte(strings.Repeat("x", 40000)), 0o644); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "big", Tool: "Read", Args: json.RawMessage(`{"path":"big.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	e.run(t, "big output")
	var artifactID string
	for _, it := range e.items(t, false) {
		if it.Type != "tool_result" {
			continue
		}
		var c struct {
			Output    string `json:"output"`
			Truncated bool   `json:"truncated"`
			FullSize  int64  `json:"full_size"`
			Artifact  struct {
				ID   string `json:"id"`
				Size int64  `json:"size"`
			} `json:"artifact"`
		}
		if err := json.Unmarshal(it.Content, &c); err != nil {
			t.Fatal(err)
		}
		if !c.Truncated || c.Artifact.ID == "" || c.FullSize != 40002 || c.Artifact.Size != 40002 || !strings.Contains(c.Output, c.Artifact.ID) {
			t.Fatalf("tool result = %.300s", it.Content)
		}
		artifactID = c.Artifact.ID
	}
	page, err := e.c.ArtifactGet(ctx(t), artifactID, 0, 1000)
	if err != nil || page.Length != 1000 || page.EOF || page.Encoding != "text" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	all, err := e.c.ArtifactReadAll(ctx(t), artifactID)
	// Read numbers its lines: "1\t" then the 40000 bytes (TOOL-20).
	if err != nil || len(all) != 40002 || strings.Trim(strings.TrimPrefix(string(all), "1\t"), "x") != "" {
		t.Fatalf("artifact = %d bytes, %v", len(all), err)
	}
	if _, err := e.c.ArtifactGet(ctx(t), "art_missing", 0, 0); rpcCode(err) != jsonrpc.CodeNotFound {
		t.Fatalf("missing artifact = %v", err)
	}
}

// session.delete removes the area's rows (snapshots, steering inputs) and
// rewind/fork state never blocks it.
func TestL3SessionDeleteRemovesHistoryRows(t *testing.T) {
	e := setup(t, daemontest.Options{})
	if _, err := e.c.SessionAttach(ctx(t), e.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g", ToolCalls: []fake.ToolCall{{ID: "w", Name: "Write", Args: writeArgs("c.txt", "x")}}},
		fake.TextStep{Chunks: []string{"ok"}},
		fake.TextStep{Chunks: []string{"steered turn"}},
	)
	t1 := e.submit(t, "write")
	if err := f.WaitHeld(ctx(t), "g"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnSteer(ctx(t), e.sid, t1, "more", ""); err != nil {
		t.Fatal(err)
	}
	f.Release("g")
	e.wait(t, t1, "COMPLETED")
	if _, err := e.c.SessionRewind(ctx(t), e.sid, t1, client.RewindOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{}); err != nil {
		t.Fatal(err)
	}
	count := func(table string) int {
		var n int
		if err := e.d.App.DB().SQL().QueryRow("SELECT COUNT(*) FROM "+table+" WHERE session_id=?", e.sid).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("file_snapshots") == 0 || count("pending_inputs") == 0 {
		t.Fatal("no rows to delete")
	}
	for _, m := range []string{"session.archive", "session.delete"} {
		if err := e.c.Do(ctx(t), m, map[string]any{"session_id": e.sid}, nil); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	if n := count("file_snapshots") + count("pending_inputs"); n != 0 {
		t.Fatalf("%d rows left", n)
	}
}

// A rename reaches other clients through session.updated.
func TestL3RenameBroadcast(t *testing.T) {
	e := setup(t, daemontest.Options{})
	other := e.d.Client(t)
	latest, _, _ := e.d.App.EventsLatest(context.Background(), e.sid)
	stream, err := other.Subscribe(ctx(t), e.sid, latest, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx(t), "session.update", map[string]any{"session_id": e.sid, "name": "renamed"}, nil); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-stream.C:
			if ev.Type != "session.updated" {
				continue
			}
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			if p["name"] != "renamed" || p["status"] == nil {
				t.Fatalf("session.updated = %v", p)
			}
			return
		case <-timeout:
			t.Fatal("no session.updated")
		}
	}
}

// SESS-10: the session key auto_compact_ratio sets the session's own
// threshold (here 50 % of the 30k effective window of a 50k window,
// below Claude Code's 17k: window - 20k for the answer - 13k);
// session.context reports it; an out-of-range value is refused.
func TestL3SessionAutoCompactRatio(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
	}})
	if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "auto_compact_ratio": "1.5"}, nil); err == nil {
		t.Fatal("auto_compact_ratio 1.5 accepted")
	}
	if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "auto_compact_ratio": "50%"}, nil); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Threshold        int64   `json:"threshold"`
		AutoCompactRatio float64 `json:"auto_compact_ratio"`
	}
	if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil || rep.AutoCompactRatio != 0.5 || rep.Threshold != 15000 {
		t.Fatalf("session.context = %+v, %v", rep, err)
	}
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 30000, OutputTokens: 10}},
		fake.TextStep{Chunks: []string{"<summary>AUTO-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"second answer"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, []string{"session.compacted"})
	if err != nil || len(evs) != 1 {
		t.Fatalf("compacted events = %d, %v (30k of 50k is above the session's 50%% threshold)", len(evs), err)
	}
}

// CONF-167/168: side_query purposes run the daemon's own prompts:
// prompt_suggestion cleans and filters the prediction, away_summary
// sends the recap prompt.
func TestL3SideQueryPurposes(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"main answer"}},
		fake.TextStep{Chunks: []string{"<suggestion>run the tests</suggestion>"}},
		fake.TextStep{Chunks: []string{"Let me run the tests."}},
		fake.TextStep{Chunks: []string{"You were fixing the parser; next, run the tests."}},
	)
	e.run(t, "main question")
	var res struct {
		Answer string `json:"answer"`
	}
	ask := func(purpose string) string {
		t.Helper()
		if err := e.c.Do(ctx(t), "session.side_query", map[string]any{"session_id": e.sid, "purpose": purpose}, &res); err != nil {
			t.Fatal(err)
		}
		return res.Answer
	}
	if got := ask("prompt_suggestion"); got != "run the tests" {
		t.Fatalf("suggestion = %q", got)
	}
	if req := lastRequest(t, f); !strings.Contains(requestText(req), "[SUGGESTION MODE") || strings.Contains(req.System, "side question") {
		t.Fatalf("suggestion request = %s", requestText(req))
	}
	if got := ask("prompt_suggestion"); got != "" {
		t.Fatalf("Claude-voice suggestion kept: %q", got)
	}
	if got := ask("away_summary"); !strings.HasPrefix(got, "You were fixing") {
		t.Fatalf("recap = %q", got)
	}
	if !strings.Contains(requestText(lastRequest(t, f)), "The user stepped away and is coming back") {
		t.Fatal("recap prompt not sent")
	}
	if err := e.c.Do(ctx(t), "session.side_query", map[string]any{"session_id": e.sid, "purpose": "nope"}, &res); err == nil {
		t.Fatal("unknown purpose accepted")
	}
}

// Claude Code 2.1.337's default branch title: "<first prompt> (Branch)",
// then "(Branch 2)", "(Branch 3)", … (/branch without a name).
func TestL3ForkDefaultBranchName(t *testing.T) {
	e := setup(t, daemontest.Options{})
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(t, "fix   the\nparser")
	for _, want := range []string{"fix the parser (Branch)", "fix the parser (Branch 2)", "fix the parser (Branch 3)"} {
		fork, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if fork.Name != want {
			t.Fatalf("name %q, want %q", fork.Name, want)
		}
	}
}

// side_query_retry: a retryable failure is sent again and each retry is
// announced (Claude Code's /btw "retrying in Ns · attempt N/M").
func TestL3SideQueryRetries(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	overloaded := &providers.Error{Provider: "fake", Kind: providers.ErrOverloaded, StatusCode: 529, Retryable: true, Msg: "overloaded"}
	f.SetSteps(
		fake.TextStep{Chunks: []string{"main answer"}},
		fake.ErrorStep{Err: overloaded},
		fake.TextStep{Chunks: []string{"side answer"}},
	)
	e.run(t, "main question")
	latest, _, _ := e.d.App.EventsLatest(context.Background(), e.sid)
	stream, err := e.c.Subscribe(ctx(t), e.sid, latest, 64)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.c.SessionSideQuery(ctx(t), e.sid, "what file was that?", "q1")
	if err != nil || res.Answer != "side answer" {
		t.Fatalf("side query = %+v, %v", res, err)
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-stream.C:
			if ev.Type != "side_query.retrying" {
				continue
			}
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			if p["query_id"] != "q1" || p["attempt"] != float64(1) || p["max_retries"] != float64(2) || p["error_status"] != float64(529) || p["retry_delay_ms"] != float64(300) {
				t.Fatalf("retrying %v", p)
			}
			return
		case <-timeout:
			t.Fatal("no side_query.retrying")
		}
	}
}

// D345-06 (Claude Code 2.1.345): an edit that was refused leaves no
// snapshot row, so the file is not listed as changed by the agent and a
// rewind neither reports a conflict for the user's own change to it nor
// restores over it.
func TestL3RefusedEditLeavesNoSnapshot(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Write"}, Effect: "deny"}}
	}})
	file := filepath.Join(e.ws, "mine.txt")
	if err := os.WriteFile(file, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: writeArgs("mine.txt", "agent\n")},
		fake.TextStep{Chunks: []string{"refused"}},
	)
	t1 := e.run(t, "write it")
	if got := readFile(t, file); got != "before\n" {
		t.Fatalf("the refused write ran: %q", got)
	}
	var n int
	if err := e.d.App.DB().SQL().QueryRow("SELECT COUNT(*) FROM file_snapshots WHERE session_id=?", e.sid).Scan(&n); err != nil || n != 0 {
		t.Fatalf("snapshot rows after a refused write = %d, %v", n, err)
	}
	cps, err := e.c.SessionCheckpoints(ctx(t), e.sid)
	if err != nil || len(cps) != 1 || len(cps[0].FilesChanged) != 0 {
		t.Fatalf("checkpoints = %+v, %v", cps, err)
	}
	// The user's own change survives a rewind of that turn.
	if err := os.WriteFile(file, []byte("my own change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionRewind(ctx(t), e.sid, t1, client.RewindOptions{}); err != nil {
		t.Fatalf("rewind = %v", err)
	}
	if got := readFile(t, file); got != "my own change\n" {
		t.Fatalf("rewind overwrote the user's change: %q", got)
	}
}

// D354-133: session.checkpoints names the permission mode each prompt
// ran in, not the session's mode now, also after a restart.
func TestCheckpointsNameThePermissionMode(t *testing.T) {
	e := setup(t, daemontest.Options{})
	want := []string{"acceptEdits", "plan", "default"}
	for _, mode := range want {
		if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "permission_mode": mode}, nil); err != nil {
			t.Fatal(err)
		}
		e.run(t, "hello in "+mode)
	}
	modes := func() string {
		var r struct {
			Checkpoints []struct {
				Mode string `json:"permission_mode"`
			} `json:"checkpoints"`
		}
		if err := e.c.Do(ctx(t), "session.checkpoints", map[string]any{"session_id": e.sid}, &r); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range r.Checkpoints {
			got = append(got, c.Mode)
		}
		return strings.Join(got, " ")
	}
	if got := modes(); got != strings.Join(want, " ") {
		t.Fatalf("modes %q", got)
	}
	e.d.Restart(t)
	e.connect(t)
	e.attach(t)
	if got := modes(); got != strings.Join(want, " ") {
		t.Fatalf("after a restart: %q", got)
	}
}
