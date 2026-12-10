// Package e2e runs the real daemon (control plane + transports) and
// drives complete coding-agent workflows through the public protocol with
// the fake provider and deterministic tools. No external API keys.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/pkg/client"
)

type daemon struct {
	app    *application.Services
	socket string
	dir    string
	cfg    *config.Config
}

type rule struct {
	tools  string
	effect string
}

func startDaemon(t *testing.T, rules ...rule) *daemon {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "e2e.db")
	cfg.Socket.Path = filepath.Join(dir, "e2e.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	cfg.Workers.Embedded = 2
	cfg.Workers.ApprovalWaitTimeout = config.Duration(10 * time.Second)
	for _, r := range rules {
		cfg.Permissions.Rules = append(cfg.Permissions.Rules, config.RuleConfig{
			Tools: []string{r.tools}, Effect: r.effect,
		})
	}

	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	srv := server.New(app, &cfg)
	unixT := server.NewUnixTransport(srv, cfg.Socket.Path)
	if err := unixT.Start(); err != nil {
		t.Fatalf("unix transport: %v", err)
	}
	t.Cleanup(func() {
		_ = unixT.Stop(context.Background())
		srv.Close()
		_ = app.Close(context.Background())
	})
	return &daemon{app: app, socket: cfg.Socket.Path, dir: dir, cfg: &cfg}
}

func dial(t *testing.T, d *daemon, id string) *client.Client {
	t.Helper()
	c, err := client.DialUnix(context.Background(), d.socket, client.Options{ClientID: id})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func waitFor(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func keys(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestCompleteCodingAgentWorkflow(t *testing.T) {
	// File writes ask by default; this workflow runs unattended.
	d := startDaemon(t, rule{tools: "Write", effect: "allow"})
	ctx := context.Background()

	// Script: agent writes a file, reads it back, then answers.
	fk, err := d.app.Providers().Get("fake")
	if err != nil {
		t.Fatal(err)
	}
	fakeProv := fk.(*fake.Fake)
	fakeProv.SetSteps(
		fake.ToolCallStep{
			CallID: "c1", Tool: "Write",
			Args:     []byte(`{"path":"hello.txt","content":"hello sxh"}`),
			Thinking: "writing the file",
		},
		fake.ToolCallStep{
			CallID: "c2", Tool: "Read",
			Args: []byte(`{"path":"hello.txt"}`),
		},
		fake.TextStep{Chunks: []string{"the file says ", "hello sxh"}},
	)

	c := dial(t, d, "controller-1")
	created, err := c.SessionCreate(ctx, "e2e", filepath.Join(d.dir, "ws"), "")
	if err != nil {
		t.Fatalf("session create: %v", err)
	}
	sessID := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sessID, "controller"); err != nil {
		t.Fatalf("attach: %v", err)
	}

	// Subscribe BEFORE submitting so the turn's events stream live.
	sub, err := c.Subscribe(ctx, sessID, 0, 512)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer sub.Unsubscribe()

	tr, err := c.TurnSubmit(ctx, sessID, "please write hello.txt then read it", "e2e-turn-1")
	if err != nil {
		t.Fatalf("turn submit: %v", err)
	}
	turnID := tr["id"].(string)

	// Observe lifecycle: deltas, tool execution events, completion.
	seen := map[string]bool{}
	deadline := time.After(10 * time.Second)
	for !seen[event.TurnCompleted] {
		select {
		case env := <-sub.C:
			seen[env.Type] = true
		case <-deadline:
			t.Fatalf("turn did not complete; seen=%v", keys(seen))
		}
	}
	for _, required := range []string{
		event.SessionCreated, event.TurnStarted, event.MessageCreated,
		event.ToolExecutionStarted, event.ToolExecutionCompleted,
		event.AgentStarted, event.AgentCompleted, event.TurnCompleted,
	} {
		if !seen[required] {
			t.Fatalf("missing event %s; seen=%v", required, keys(seen))
		}
	}
	// Ephemeral frames ride their own pump (server/subscribe.go: the two
	// channels may interleave), so the deltas can reach the client after
	// turn.completed: keep reading for a while.
	grace := time.After(5 * time.Second)
	for !seen[event.MessageDelta] {
		select {
		case env := <-sub.C:
			seen[env.Type] = true
		case <-grace:
			t.Fatalf("no ephemeral deltas observed; seen=%v", keys(seen))
		}
	}

	// Final state: turn COMPLETED with the scripted result.
	waitFor(t, 3*time.Second, "turn result", func() bool {
		var got map[string]any
		if err := c.Do(ctx, "turn.get", map[string]any{"session_id": sessID, "turn_id": turnID}, &got); err != nil {
			return false
		}
		return got["status"] == "COMPLETED" && strings.Contains(fmt.Sprint(got["result"]), "hello sxh")
	})

	// The workspace holds the tool-written file.
	data, err := os.ReadFile(filepath.Join(d.dir, "ws", "hello.txt"))
	if err != nil || string(data) != "hello sxh" {
		t.Fatalf("tool did not write the file: %v %s", err, data)
	}

	// Conversation history has user + assistant + tool items.
	var hist struct {
		Items []map[string]any `json:"items"`
	}
	if err := c.Do(ctx, "conversation.history", map[string]any{"session_id": sessID}, &hist); err != nil {
		t.Fatal(err)
	}
	if len(hist.Items) < 5 {
		t.Fatalf("history too short: %d", len(hist.Items))
	}

	// Disconnect, reconnect, replay: durable history intact, sequences ordered.
	var page struct {
		Events []events.Envelope `json:"events"`
		Cursor int64             `json:"cursor"`
	}
	if err := c.Do(ctx, "events.replay", map[string]any{"session_id": sessID, "after": 0, "limit": 0}, &page); err != nil {
		t.Fatal(err)
	}
	if page.Cursor < 6 {
		t.Fatalf("replay cursor too low: %d", page.Cursor)
	}
	prev := int64(0)
	for _, env := range page.Events {
		if env.Sequence <= prev {
			t.Fatalf("sequence order violated: %d after %d", env.Sequence, prev)
		}
		prev = env.Sequence
	}
	_ = c.Close()

	// Reconnect and verify final state through a fresh client.
	c2 := dial(t, d, "controller-2")
	var sess map[string]any
	if err := c2.Do(ctx, "session.get", map[string]any{"session_id": sessID}, &sess); err != nil {
		t.Fatal(err)
	}
	if sess["status"] != "IDLE" {
		t.Fatalf("session status after turn = %v", sess["status"])
	}
	_ = turnID
	_ = json.Marshal
}

func TestApprovalFlowEndToEnd(t *testing.T) {
	d := startDaemon(t, rule{tools: "Bash", effect: "ask"})
	ctx := context.Background()

	fk, _ := d.app.Providers().Get("fake")
	fakeProv := fk.(*fake.Fake)
	fakeProv.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: []byte(`{"command":"env echo blocked-until-approved"}`)},
		fake.TextStep{Chunks: []string{"ran it"}},
	)

	controller := dial(t, d, "controller")
	created, err := controller.SessionCreate(ctx, "approval-e2e", filepath.Join(d.dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sessID := created["id"].(string)

	// The approver attaches before the turn starts.
	approver := dial(t, d, "approver")
	if _, err := approver.SessionAttach(ctx, sessID, "approver"); err != nil {
		t.Fatalf("approver attach: %v", err)
	}

	if _, err := controller.SessionAttach(ctx, sessID, "controller"); err != nil {
		t.Fatal(err)
	}
	_, err = controller.TurnSubmit(ctx, sessID, "run echo", "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	// The approval request appears durably and blocks the tool.
	var approvalID string
	waitFor(t, 5*time.Second, "permission.requested", func() bool {
		var out struct {
			Approvals []map[string]any `json:"approvals"`
		}
		if err := approver.Do(ctx, "permission.list", map[string]any{"session_id": sessID, "state": "PENDING"}, &out); err != nil {
			return false
		}
		if len(out.Approvals) == 1 {
			approvalID = out.Approvals[0]["id"].(string)
			return true
		}
		return false
	})

	// An observer cannot approve; the approver can.
	observer := dial(t, d, "observer")
	if _, err := observer.SessionAttach(ctx, sessID, "observer"); err != nil {
		t.Fatal(err)
	}
	err = observer.Do(ctx, "permission.approve", map[string]any{"approval_id": approvalID}, &struct{}{})
	if err != nil {
		t.Logf("observer approve err (expected path): %v", err)
	} else {
		var got map[string]any
		_ = observer.Do(ctx, "permission.get", map[string]any{"approval_id": approvalID}, &got)
		t.Logf("observer approve SUCCEEDED: %+v", got)
	}
	if err == nil || !strings.Contains(err.Error(), "approver role required") {
		t.Fatalf("observer approve must be denied, got %v", err)
	}

	if _, err := approver.Approve(ctx, approvalID, "looks safe"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	// Duplicate decision is rejected.
	if err := approver.Do(ctx, "permission.approve", map[string]any{"approval_id": approvalID}, &struct{}{}); err == nil {
		t.Fatal("duplicate approval must fail")
	}

	// The turn completes after the approval.
	waitFor(t, 5*time.Second, "turn completion after approval", func() bool {
		var out struct {
			Turns []map[string]any `json:"turns"`
		}
		if err := controller.Do(ctx, "turn.list", map[string]any{"session_id": sessID}, &out); err != nil {
			return false
		}
		return len(out.Turns) == 1 && out.Turns[0]["status"] == "COMPLETED"
	})

	// The durable log records requested + approved.
	var page struct {
		Events []events.Envelope `json:"events"`
	}
	if err := controller.Do(ctx, "events.replay", map[string]any{"session_id": sessID, "after": 0, "limit": 0}, &page); err != nil {
		t.Fatal(err)
	}
	types := map[string]bool{}
	for _, env := range page.Events {
		types[env.Type] = true
	}
	if !types[event.PermissionRequested] || !types[event.PermissionApproved] {
		t.Fatalf("permission events missing: %v", types)
	}
}

func TestCancelRunningTurn(t *testing.T) {
	d := startDaemon(t, rule{tools: "Read", effect: "ask"})
	ctx := context.Background()

	fk, _ := d.app.Providers().Get("fake")
	fakeProv := fk.(*fake.Fake)
	// The gate blocks inside the loop until cancelled (no approver).
	fakeProv.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: []byte(`{"path":"x.txt"}`)},
	)

	c := dial(t, d, "controller")
	created, err := c.SessionCreate(ctx, "cancel-e2e", filepath.Join(d.dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sessID := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sessID, "controller"); err != nil {
		t.Fatal(err)
	}
	tr, err := c.TurnSubmit(ctx, sessID, "stuck on approval", "")
	if err != nil {
		t.Fatal(err)
	}
	turnID := tr["id"].(string)

	waitFor(t, 3*time.Second, "approval wait", func() bool {
		var out map[string]any
		if err := c.Do(ctx, "turn.get", map[string]any{"session_id": sessID, "turn_id": turnID}, &out); err != nil {
			t.Logf("turn.get err: %v", err)
			return false
		}
		t.Logf("turn status: %v result: %v error: %v", out["status"], out["result"], out["error"])
		var appr struct {
			Approvals []map[string]any `json:"approvals"`
		}
		_ = c.Do(ctx, "permission.list", map[string]any{"session_id": sessID}, &appr)
		var evts struct {
			Events []events.Envelope `json:"events"`
		}
		_ = c.Do(ctx, "events.replay", map[string]any{"session_id": sessID, "after": 0}, &evts)
		names := []string{}
		for _, e := range evts.Events {
			names = append(names, e.Type)
		}
		t.Logf("approvals=%d events=%v", len(appr.Approvals), names)
		return out["status"] == "WAITING_FOR_APPROVAL"
	})

	if _, err := c.TurnCancel(ctx, sessID, turnID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	waitFor(t, 5*time.Second, "turn cancellation", func() bool {
		var out map[string]any
		if err := c.Do(ctx, "turn.get", map[string]any{"session_id": sessID, "turn_id": turnID}, &out); err != nil {
			return false
		}
		return out["status"] == "CANCELLED"
	})

	// The session returns to idle and accepts another turn.
	fakeProv.SetSteps(fake.TextStep{Chunks: []string{"fresh"}})
	tr2, err := c.TurnSubmit(ctx, sessID, "try again", "")
	if err != nil {
		t.Fatalf("resubmit after cancel: %v", err)
	}
	t2 := tr2["id"].(string)
	waitFor(t, 5*time.Second, "second turn completion", func() bool {
		var out map[string]any
		if err := c.Do(ctx, "turn.get", map[string]any{"session_id": sessID, "turn_id": t2}, &out); err != nil {
			return false
		}
		return out["status"] == "COMPLETED"
	})
}
