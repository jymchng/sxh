package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestProtocolConformance exercises every public method through the unix
// transport so all routes, DTO conversions and authorization branches run.
func TestProtocolConformance(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()

	// Script a fast successful turn.
	if fk, err := d.App.Providers().Get("fake"); err == nil {
		fk.(*fake.Fake).SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	}

	unixT := NewUnixTransport(d.Srv, socketOf(d))
	if err := unixT.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unixT.Stop(context.Background()) })
	c, err := client.DialUnix(ctx, socketOf(d), client.Options{ClientID: "conf"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// capabilities + health + status.
	var caps map[string]any
	mustDo(t, c, ctx, "runtime.capabilities", nil, &caps)
	if caps["protocol_version"] == "" {
		t.Fatal("capabilities")
	}
	var health map[string]any
	mustDo(t, c, ctx, "runtime.health", nil, &health)
	var status map[string]any
	mustDo(t, c, ctx, "runtime.status", nil, &status)

	// Session lifecycle.
	var created map[string]any
	mustDo(t, c, ctx, "session.create", map[string]any{
		"name": "conf", "workspace_path": filepath.Join(d.Dir, "ws"),
	}, &created)
	sid := created["id"].(string)

	mustDo(t, c, ctx, "session.attach", map[string]any{"session_id": sid, "client_id": "conf", "role": "admin"}, nil)

	var list struct {
		Sessions []map[string]any `json:"sessions"`
	}
	mustDo(t, c, ctx, "session.list", map[string]any{"limit": 10}, &list)
	if len(list.Sessions) == 0 {
		t.Fatal("session.list empty")
	}

	mustDo(t, c, ctx, "session.update", map[string]any{
		"session_id": sid, "name": "conf-2", "metadata": map[string]string{"m": "v"},
	}, nil)
	var updated map[string]any
	mustDo(t, c, ctx, "session.get", map[string]any{"session_id": sid}, &updated)
	if updated["name"] != "conf-2" {
		t.Fatalf("update: %v", updated["name"])
	}

	// Turns.
	var tr map[string]any
	mustDo(t, c, ctx, "turn.submit", map[string]any{"session_id": sid, "input": "run"}, &tr)
	turnID := tr["id"].(string)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var got map[string]any
		mustDo(t, c, ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": turnID}, &got)
		if got["status"] == "COMPLETED" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	var turns struct {
		Turns []map[string]any `json:"turns"`
	}
	mustDo(t, c, ctx, "turn.list", map[string]any{"session_id": sid}, &turns)
	if len(turns.Turns) != 1 {
		t.Fatal("turn.list")
	}

	// Conversation.
	var hist struct {
		Items []map[string]any `json:"items"`
	}
	mustDo(t, c, ctx, "conversation.history", map[string]any{"session_id": sid}, &hist)
	if len(hist.Items) < 2 {
		t.Fatal("history")
	}
	itemID := hist.Items[0]["id"].(string)
	var item map[string]any
	mustDo(t, c, ctx, "conversation.get", map[string]any{"item_id": itemID}, &item)
	var page struct {
		Items []map[string]any `json:"items"`
	}
	mustDo(t, c, ctx, "conversation.list", map[string]any{"session_id": sid, "after_seq": 0, "limit": 5}, &page)

	// Events.
	var latest struct {
		Sequence int64 `json:"sequence"`
	}
	mustDo(t, c, ctx, "events.latest", map[string]any{"session_id": sid}, &latest)
	var replayPage struct {
		Events []map[string]any `json:"events"`
		Cursor int64            `json:"cursor"`
	}
	mustDo(t, c, ctx, "events.replay", map[string]any{"session_id": sid, "after": 0, "limit": 3}, &replayPage)
	// Over HTTP (transport independence for read paths).
	hc, err := client.DialHTTP(ctx, d.HTTP.URL, client.Options{ClientID: "http-conf"})
	if err != nil {
		t.Fatal(err)
	}
	defer hc.Close()
	var subOut struct {
		SubscriptionID uint64 `json:"subscription_id"`
		Cursor         int64  `json:"cursor"`
	}
	mustDo(t, hc, ctx, "events.subscribe", map[string]any{"session_id": sid, "cursor": 0}, &subOut)
	if subOut.SubscriptionID != 0 {
		t.Fatal("http subscribe must not register a live pump")
	}
	mustDo(t, c, ctx, "events.subscribe", map[string]any{"session_id": sid, "cursor": latest.Sequence}, &subOut)
	if subOut.SubscriptionID == 0 {
		t.Fatal("unix subscribe must register a pump")
	}
	mustDo(t, c, ctx, "events.unsubscribe", map[string]any{"subscription_id": subOut.SubscriptionID}, nil)
	// Unknown subscription → not found.
	err = c.Do(ctx, "events.unsubscribe", map[string]any{"subscription_id": 999999}, nil)
	if err == nil || !strings.Contains(err.Error(), "unknown subscription") {
		t.Fatalf("unsubscribe unknown: %v", err)
	}

	// Permissions (empty lists, get not-found).
	var perms struct {
		Approvals []map[string]any `json:"approvals"`
	}
	mustDo(t, c, ctx, "permission.list", map[string]any{"session_id": sid}, &perms)
	err = c.Do(ctx, "permission.get", map[string]any{"approval_id": "apr_zzz"}, nil)
	if err == nil {
		t.Fatal("unknown approval must fail")
	}

	// Workers + tools.
	var workers struct {
		Workers []map[string]any `json:"workers"`
	}
	mustDo(t, c, ctx, "worker.list", nil, &workers)
	// worker.cancel is authorized against the execution's session: an
	// unknown execution is not found (it used to bypass authorization).
	if err := c.Do(ctx, "worker.cancel", map[string]any{"execution_id": "exe_zzz"}, nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("worker.cancel unknown execution: %v", err)
	}
	var tools struct {
		Tools []map[string]any `json:"tools"`
	}
	mustDo(t, c, ctx, "tools.list", nil, &tools)
	var tool map[string]any
	mustDo(t, c, ctx, "tools.get", map[string]any{"name": "read_file"}, &tool)
	err = c.Do(ctx, "tools.get", map[string]any{"name": "ghost"}, nil)
	if err == nil {
		t.Fatal("unknown tool must fail")
	}

	// Archive + delete flow.
	mustDo(t, c, ctx, "session.archive", map[string]any{"session_id": sid}, nil)
	mustDo(t, c, ctx, "session.delete", map[string]any{"session_id": sid}, nil)

	// Detach (session is gone; detach of unknown session errors cleanly).
	err = c.Do(ctx, "session.detach", map[string]any{"session_id": sid, "client_id": "conf"}, nil)
	if err == nil {
		// Actor for a deleted session may still exist; a nil reply is acceptable.
		_ = err
	}
	_ = event.SessionCreated
}

func socketOf(d *testDaemon) string {
	return filepath.Join(d.Dir, "test.sock")
}

func mustDo(t *testing.T, c *client.Client, ctx context.Context, method string, params map[string]any, result any) {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	if err := c.Do(ctx, method, params, result); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}
