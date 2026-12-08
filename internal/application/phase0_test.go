package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

func newServicesWith(t *testing.T, mutate func(*config.Config), mods ...application.Module) *application.Services {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.DataDir = dir
	cfg.DerivePaths()
	cfg.HTTP.Enabled = false
	cfg.Log.Level = "error"
	if mutate != nil {
		mutate(&cfg)
	}
	app, err := application.NewWithOptions(context.Background(), &cfg, observability.NewNopLogger(), application.Options{Modules: mods})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	return app
}

func fakeOf(t *testing.T, app *application.Services) *fake.Fake {
	t.Helper()
	p, err := app.Providers().Get("fake")
	if err != nil {
		t.Fatal(err)
	}
	return p.(*fake.Fake)
}

func waitHeld(t *testing.T, f *fake.Fake, gate string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.WaitHeld(ctx, gate); err != nil {
		t.Fatalf("gate %s never held: %v", gate, err)
	}
}

func eventsOf(t *testing.T, app *application.Services, sessionID string, types ...string) []map[string]any {
	t.Helper()
	envs, err := app.EventsReplay(context.Background(), sessionID, 0, 10000, types)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]map[string]any, 0, len(envs))
	for _, e := range envs {
		m := map[string]any{}
		_ = json.Unmarshal(e.Payload, &m)
		m["_type"] = e.Type
		out = append(out, m)
	}
	return out
}

func userMessages(t *testing.T, app *application.Services, sessionID string) []string {
	t.Helper()
	items, err := app.ConversationList(context.Background(), sessionID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if it.Type == conversation.UserMessage {
			var c struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(it.Content, &c)
			out = append(out, c.Text)
		}
	}
	return out
}

// Queue core + B5: a busy session rejects a plain submit without touching
// history, queues with queue=true (FIFO, durable turn.queued), supports
// list/remove, and drains automatically when the running turn finishes.
func TestTurnQueueFIFOAndRejectedSubmitLeavesNoTrace(t *testing.T) {
	app := newServicesWith(t, nil)
	ctx := context.Background()
	f := fakeOf(t, app)
	f.SetSteps(
		fake.ScriptStep{Text: []string{"one"}, Hold: "g1"},
		fake.TextStep{Chunks: []string{"two"}},
	)
	sess, err := app.SessionCreate(ctx, "queue", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	t1, err := app.TurnSubmit(ctx, sess.ID, "first", "")
	if err != nil || t1.Status != turn.Running {
		t.Fatalf("first submit: %v %+v", err, t1)
	}
	waitHeld(t, f, "g1")

	// B5: rejected while busy, and no user_message is written for it.
	if _, err := app.TurnSubmit(ctx, sess.ID, "rejected", ""); !errors.Is(err, application.ErrConflict) {
		t.Fatalf("busy submit must conflict: %v", err)
	}
	if got := userMessages(t, app, sess.ID); len(got) != 1 || got[0] != "first" {
		t.Fatalf("rejected submit corrupted history: %v", got)
	}

	t2, err := app.TurnSubmitWith(ctx, application.SubmitOptions{SessionID: sess.ID, Input: "second", Queue: true})
	if err != nil || t2.Status != turn.Queued {
		t.Fatalf("queued submit: %v %+v", err, t2)
	}
	t3, err := app.EnqueueInput(ctx, sess.ID, "from monitor", application.SourceMonitor, map[string]string{"monitor_id": "m1"})
	if err != nil || t3.Status != turn.Queued || t3.Metadata["source"] != "monitor" || t3.Metadata["monitor_id"] != "m1" {
		t.Fatalf("enqueue input: %v %+v", err, t3)
	}
	q, err := app.TurnQueueList(ctx, sess.ID)
	if err != nil || len(q) != 2 || q[0].ID != t2.ID || q[1].ID != t3.ID {
		t.Fatalf("queue order: %v %+v", err, q)
	}
	queuedEvs := eventsOf(t, app, sess.ID, event.TurnQueued)
	if len(queuedEvs) != 2 || queuedEvs[0]["position"] != float64(1) || queuedEvs[1]["position"] != float64(2) || queuedEvs[1]["source"] != "monitor" {
		t.Fatalf("turn.queued events: %+v", queuedEvs)
	}
	// Queued inputs are not in history yet.
	if got := userMessages(t, app, sess.ID); len(got) != 1 {
		t.Fatalf("queued input entered history early: %v", got)
	}

	removed, err := app.TurnQueueRemove(ctx, t3.ID)
	if err != nil || removed.Status != turn.Cancelled {
		t.Fatalf("queue remove: %v %+v", err, removed)
	}
	if _, err := app.TurnQueueRemove(ctx, t1.ID); !errors.Is(err, application.ErrConflict) {
		t.Fatalf("removing a running turn must conflict: %v", err)
	}

	f.Release("g1")
	waitForApp(t, 5*time.Second, "queued turn drained and completed", func() bool {
		got, err := app.TurnGet(ctx, sess.ID, t2.ID)
		return err == nil && got.Status == turn.Completed
	})
	if got := userMessages(t, app, sess.ID); strings.Join(got, "|") != "first|second" {
		t.Fatalf("history order = %v", got)
	}
	waitForApp(t, 5*time.Second, "session idle", func() bool {
		s, err := app.SessionGet(ctx, sess.ID)
		return err == nil && s.Status == session.Idle && s.CurrentTurnID == ""
	})
	if q, _ := app.TurnQueueList(ctx, sess.ID); len(q) != 0 {
		t.Fatalf("queue not empty: %+v", q)
	}
}

// Cancelling a queued turn through turn.cancel works without a worker.
func TestCancelQueuedTurn(t *testing.T) {
	app := newServicesWith(t, nil)
	ctx := context.Background()
	f := fakeOf(t, app)
	f.SetSteps(fake.ScriptStep{Text: []string{"one"}, Hold: "g"})
	sess, _ := app.SessionCreate(ctx, "qc", filepath.Join(t.TempDir(), "ws"), "")
	if _, err := app.TurnSubmit(ctx, sess.ID, "first", ""); err != nil {
		t.Fatal(err)
	}
	waitHeld(t, f, "g")
	q, err := app.TurnSubmitWith(ctx, application.SubmitOptions{SessionID: sess.ID, Input: "later", Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	c, err := app.TurnCancel(ctx, sess.ID, q.ID)
	if err != nil || c.Status != turn.Cancelled {
		t.Fatalf("cancel queued: %v %+v", err, c)
	}
	f.ReleaseAll()
}

// B1: entering/leaving the approval window emits turn.status_changed,
// never a premature turn.completed.
func TestApprovalWindowEmitsStatusChanged(t *testing.T) {
	app := newServicesWith(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Write"}, Effect: "ask"}}
	})
	ctx := context.Background()
	f := fakeOf(t, app)
	f.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: []byte(`{"path":"a.txt","content":"x"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	sess, _ := app.SessionCreate(ctx, "b1", filepath.Join(t.TempDir(), "ws"), "")
	tr, err := app.TurnSubmit(ctx, sess.ID, "write", "")
	if err != nil {
		t.Fatal(err)
	}
	var approvalID string
	waitForApp(t, 5*time.Second, "approval", func() bool {
		list, _ := app.ApprovalsList(ctx, sess.ID, "PENDING")
		if len(list) == 1 {
			approvalID = list[0].ID
			return true
		}
		return false
	})
	waitForApp(t, 5*time.Second, "waiting status", func() bool {
		got, _ := app.TurnGet(ctx, sess.ID, tr.ID)
		return got != nil && got.Status == turn.WaitingForApproval
	})
	if evs := eventsOf(t, app, sess.ID, event.TurnCompleted); len(evs) != 0 {
		t.Fatalf("turn.completed emitted while waiting: %+v", evs)
	}
	if _, err := app.ApprovalDecide(ctx, approvalID, "me", true, ""); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, 5*time.Second, "completed", func() bool {
		got, _ := app.TurnGet(ctx, sess.ID, tr.ID)
		return got != nil && got.Status == turn.Completed
	})
	evs := eventsOf(t, app, sess.ID, event.TurnStatusChanged)
	if len(evs) != 2 || evs[0]["from"] != "RUNNING" || evs[0]["to"] != "WAITING_FOR_APPROVAL" ||
		evs[1]["from"] != "WAITING_FOR_APPROVAL" || evs[1]["to"] != "RUNNING" || evs[0]["turn_id"] != tr.ID {
		t.Fatalf("turn.status_changed events: %+v", evs)
	}
	if evs := eventsOf(t, app, sess.ID, event.TurnCompleted); len(evs) != 1 {
		t.Fatalf("exactly one turn.completed expected: %+v", evs)
	}
}

// B11: checkpoint.taken carries the checkpoint id.
func TestCheckpointEventCarriesID(t *testing.T) {
	app := newServicesWith(t, nil)
	ctx := context.Background()
	fakeOf(t, app).SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	sess, _ := app.SessionCreate(ctx, "b11", filepath.Join(t.TempDir(), "ws"), "")
	tr, err := app.TurnSubmit(ctx, sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForApp(t, 5*time.Second, "done", func() bool {
		got, _ := app.TurnGet(ctx, sess.ID, tr.ID)
		return got != nil && got.Status == turn.Completed
	})
	evs := eventsOf(t, app, sess.ID, event.CheckpointTaken)
	if len(evs) == 0 {
		t.Fatal("no checkpoints")
	}
	for _, e := range evs {
		if id, _ := e["checkpoint_id"].(string); id == "" {
			t.Fatalf("checkpoint without id: %+v", e)
		}
	}
}

// session.configure: validation, durable event, effect from the next
// model call (also mid-turn), clearing.
func TestSessionConfigureAppliesFromNextModelCall(t *testing.T) {
	app := newServicesWith(t, nil)
	ctx := context.Background()
	f := fakeOf(t, app)
	sess, _ := app.SessionCreate(ctx, "cfg", filepath.Join(t.TempDir(), "ws"), "")

	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"effort": "extreme"}, "me"); !errors.Is(err, application.ErrInvalidConfig) {
		t.Fatalf("bad effort accepted: %v", err)
	}
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"provider": "ghost"}, "me"); !errors.Is(err, application.ErrInvalidConfig) {
		t.Fatalf("unknown provider accepted: %v", err)
	}
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"permission_mode": "automatic"}, "me"); !errors.Is(err, application.ErrInvalidConfig) {
		t.Fatalf("unregistered permission mode accepted: %v", err)
	}
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"bogus_key": "x"}, "me"); !errors.Is(err, application.ErrInvalidConfig) {
		t.Fatalf("unknown key accepted: %v", err)
	}
	got, err := app.SessionConfigure(ctx, sess.ID, map[string]string{
		"model": "m-one", "effort": "high", "system_prompt": "be terse", "permission_mode": "default",
	}, "me")
	if err != nil || got.Config["model"] != "m-one" || got.Config["effort"] != "high" {
		t.Fatalf("configure: %v %+v", err, got)
	}
	evs := eventsOf(t, app, sess.ID, event.SessionConfigChanged)
	if len(evs) != 1 || evs[0]["by"] != "me" {
		t.Fatalf("config_changed: %+v", evs)
	}
	changed, _ := evs[0]["changed"].(map[string]any)
	if changed["model"] != "m-one" || changed["system_prompt"] != "be terse" {
		t.Fatalf("changed payload: %+v", changed)
	}
	// No-op configure writes nothing.
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"model": "m-one"}, "me"); err != nil {
		t.Fatal(err)
	}
	if evs := eventsOf(t, app, sess.ID, event.SessionConfigChanged); len(evs) != 1 {
		t.Fatalf("no-op configure emitted an event: %+v", evs)
	}

	// Mid-turn: the first call runs with m-one; while it is held we switch
	// to m-two, and the next model call of the same turn uses m-two.
	f.SetSteps(
		fake.ScriptStep{Text: []string{"looking"}, ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Read", Args: json.RawMessage(`{"file_path":"."}`)}}, Hold: "mid"},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr, err := app.TurnSubmit(ctx, sess.ID, "go", "")
	if err != nil {
		t.Fatal(err)
	}
	waitHeld(t, f, "mid")
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"model": "m-two", "effort": ""}, "me"); err != nil {
		t.Fatal(err)
	}
	f.Release("mid")
	waitForApp(t, 5*time.Second, "turn done", func() bool {
		got, _ := app.TurnGet(ctx, sess.ID, tr.ID)
		return got != nil && got.Status == turn.Completed
	})
	reqs := f.Requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	first, second := reqs[len(reqs)-2], reqs[len(reqs)-1]
	if first.Model != "m-one" || first.Effort != "high" || !strings.Contains(first.System, "be terse") {
		t.Fatalf("first call settings: model=%q effort=%q", first.Model, first.Effort)
	}
	if second.Model != "m-two" || second.Effort != "" {
		t.Fatalf("second call must use the new settings: model=%q effort=%q", second.Model, second.Effort)
	}
	if s, _ := app.SessionGet(ctx, sess.ID); s.Config["effort"] != "" {
		t.Fatalf("cleared key still present: %+v", s.Config)
	}
}

// probeModule exercises the module seams.
type probeModule struct {
	mu       sync.Mutex
	calls    []string
	before   int
	initErr  error
	services *application.Services
}

func (m *probeModule) Name() string { return "probe" }
func (m *probeModule) record(s string) {
	m.mu.Lock()
	m.calls = append(m.calls, s)
	m.mu.Unlock()
}
func (m *probeModule) Init(s *application.Services) error {
	m.record("init")
	m.services = s
	s.RegisterPermissionMode("plan")
	s.RegisterToolProvider(func(*workspace.Workspace, builtin.SessionInfo) ([]tools.Tool, error) {
		return []tools.Tool{probeTool{}}, nil
	})
	s.AddHooks(&agent.Hooks{BeforeModelCall: []func(context.Context, *agent.CallState) error{
		func(context.Context, *agent.CallState) error {
			m.mu.Lock()
			m.before++
			m.mu.Unlock()
			return nil
		},
	}})
	return m.initErr
}
func (m *probeModule) Recover(context.Context) error { m.record("recover"); return nil }
func (m *probeModule) Close(context.Context) error   { m.record("close"); return nil }

type probeTool struct{}

func (probeTool) Definition() tools.Definition {
	return tools.Definition{Name: "probe_tool", Description: "probe", InputSchema: json.RawMessage(`{"type":"object"}`), Effects: []tools.Effect{tools.EffectRead}}
}
func (probeTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	return tools.Result{Output: "probed"}, nil
}

func TestModuleLifecycleAndSeams(t *testing.T) {
	mod := &probeModule{}
	dir := t.TempDir()
	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.DataDir = dir
	cfg.DerivePaths()
	cfg.HTTP.Enabled = false
	app, err := application.NewWithOptions(context.Background(), &cfg, observability.NewNopLogger(), application.Options{Modules: []application.Module{mod}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if app.Module("probe") != mod || app.Module("nope") != nil {
		t.Fatal("Module lookup")
	}
	if _, ok := app.ToolDefinition("probe_tool"); !ok {
		t.Fatal("module tool provider not visible in tools.list")
	}
	sess, _ := app.SessionCreate(ctx, "mods", filepath.Join(t.TempDir(), "ws"), "")
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"permission_mode": "plan"}, "me"); err != nil {
		t.Fatalf("registered permission mode rejected: %v", err)
	}
	f := fakeOf(t, app)
	f.SetSteps(
		fake.ToolCallStep{CallID: "p1", Tool: "probe_tool", Args: []byte(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr, err := app.TurnSubmit(ctx, sess.ID, "probe", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForApp(t, 5*time.Second, "done", func() bool {
		got, _ := app.TurnGet(ctx, sess.ID, tr.ID)
		return got != nil && got.Status == turn.Completed
	})
	items, _ := app.ConversationList(ctx, sess.ID, 0, 0)
	var probed bool
	for _, it := range items {
		if it.Type == conversation.ToolResult && strings.Contains(string(it.Content), "probed") {
			probed = true
		}
	}
	mod.mu.Lock()
	before := mod.before
	mod.mu.Unlock()
	if !probed || before < 2 {
		t.Fatalf("module tool/hook not used: probed=%v before=%d", probed, before)
	}
	// RunInSession runs serialized in the session actor and returns.
	res, err := app.RunInSession(ctx, sess.ID, func(context.Context) (any, error) { return "inside", nil })
	if err != nil || res != "inside" {
		t.Fatalf("RunInSession: %v %v", res, err)
	}
	if _, err := app.RunInSession(ctx, "ses_missing", func(context.Context) (any, error) { return nil, nil }); err == nil {
		t.Fatal("RunInSession on unknown session must fail")
	}
	_ = app.Close(ctx)
	mod.mu.Lock()
	defer mod.mu.Unlock()
	if strings.Join(mod.calls, ",") != "init,recover,close" {
		t.Fatalf("module lifecycle = %v", mod.calls)
	}
}

func TestModuleInitFailureAbortsStartup(t *testing.T) {
	mod := &probeModule{initErr: errors.New("boom")}
	dir := t.TempDir()
	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.DataDir = dir
	cfg.DerivePaths()
	cfg.HTTP.Enabled = false
	if _, err := application.NewWithOptions(context.Background(), &cfg, observability.NewNopLogger(), application.Options{Modules: []application.Module{mod}}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("init failure must abort startup: %v", err)
	}
}

func TestSessionLineageAndListFilters(t *testing.T) {
	app := newServicesWith(t, nil)
	ctx := context.Background()
	wsDir := filepath.Join(t.TempDir(), "ws")
	parent, err := app.SessionCreate(ctx, "parent", wsDir, "")
	if err != nil || parent.Kind != session.KindPrimary {
		t.Fatalf("primary: %v %+v", err, parent)
	}
	child, err := app.SessionCreateWith(ctx, application.CreateOptions{
		Name: "child", WorkspacePath: wsDir,
		Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID, ParentTurnID: "trn_x", ParentCallID: "call_1"},
		Config:  map[string]string{"model": "small"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.SessionCreateWith(ctx, application.CreateOptions{
		Name: "orphan", WorkspacePath: wsDir, Lineage: session.Lineage{Kind: session.KindSubagent},
	}); err == nil {
		t.Fatal("subagent without parent must be rejected")
	}
	subs, err := app.SessionListFiltered(ctx, application.SessionFilter{Kind: "subagent"})
	if err != nil || len(subs) != 1 || subs[0].ID != child.ID || subs[0].ParentCallID != "call_1" || subs[0].Config["model"] != "small" {
		t.Fatalf("kind filter: %v %+v", err, subs)
	}
	byParent, _ := app.SessionListFiltered(ctx, application.SessionFilter{ParentSessionID: parent.ID})
	if len(byParent) != 1 || byParent[0].ID != child.ID {
		t.Fatalf("parent filter: %+v", byParent)
	}
	byWS, _ := app.SessionListFiltered(ctx, application.SessionFilter{WorkspacePath: wsDir + "/"})
	if len(byWS) != 2 {
		t.Fatalf("workspace filter: %+v", byWS)
	}
	if _, err := app.SessionListFiltered(ctx, application.SessionFilter{Kind: "weird"}); err == nil {
		t.Fatal("bad kind filter must fail")
	}
	evs := eventsOf(t, app, child.ID, event.SessionCreated)
	if len(evs) != 1 || evs[0]["kind"] != "subagent" || evs[0]["parent_session_id"] != parent.ID || evs[0]["parent_turn_id"] != "trn_x" {
		t.Fatalf("session.created payload: %+v", evs)
	}
}

// B15 at the service level: with one worker slot, a second session's
// submit returns immediately instead of blocking on the semaphore.
func TestSubmitDoesNotBlockOnWorkerCapacity(t *testing.T) {
	app := newServicesWith(t, func(c *config.Config) { c.Workers.Embedded = 1 })
	ctx := context.Background()
	f := fakeOf(t, app)
	f.SetSteps(fake.ScriptStep{Text: []string{"hold"}, Hold: "cap"}, fake.TextStep{Chunks: []string{"b"}})
	a, _ := app.SessionCreate(ctx, "a", filepath.Join(t.TempDir(), "wa"), "")
	b, _ := app.SessionCreate(ctx, "b", filepath.Join(t.TempDir(), "wb"), "")
	if _, err := app.TurnSubmit(ctx, a.ID, "x", ""); err != nil {
		t.Fatal(err)
	}
	waitHeld(t, f, "cap")
	start := time.Now()
	tb, err := app.TurnSubmit(ctx, b.ID, "y", "")
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("submit blocked on worker capacity for %s", d)
	}
	f.Release("cap")
	waitForApp(t, 5*time.Second, "b completes", func() bool {
		got, _ := app.TurnGet(ctx, b.ID, tb.ID)
		return got != nil && got.Status == turn.Completed
	})
}
