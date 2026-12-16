package server_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/pkg/client"
)

// PERF-WIRE-11 / PERF-WIRE-12 (features event_records_inline,
// event_tool_summary): the events of a turn carry the records a client
// used to fetch (message.created → conversation.get, turn.started →
// turn.get, permission.requested → permission.get), in the same form,
// and tool items carry their summary fields.
func TestEventsCarryRecordsInline(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
	})
	ctx := context.Background()
	caps, err := e.c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"event_records_inline", "event_tool_summary", "concurrent_requests"} {
		if !slices.Contains(caps.Features, f) {
			t.Errorf("feature %s is not advertised", f)
		}
	}
	_, turns0, approvals0 := server.RecordReads()
	col := collect(t, e.c, e.sid)
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "run", Match: "^run it",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_r", "Bash", map[string]any{"command": "exit 3"})}},
			{Text: []string{"ran"}},
		},
	}}})
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "run it", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var pending []client.Approval
	waitUntil(t, 10*time.Second, "the approval request", func() bool {
		pending, _ = e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"})
		return len(pending) == 1
	})
	// The approval as permission.get answers it while pending.
	var wantApproval map[string]any
	if err := e.c.Do(ctx, "permission.get", map[string]any{"approval_id": pending[0].ID}, &wantApproval); err != nil {
		t.Fatal(err)
	}
	// The commits hand their records over (PERF-WIRE-11): the turn and
	// the approval an event carries are, byte for byte, what turn.get
	// and permission.get answer after that commit. While the approval
	// waits, the turn's row stays as its last status change left it.
	getRaw := func(method string, params map[string]any) string {
		t.Helper()
		var raw json.RawMessage
		if err := e.c.Do(ctx, method, params, &raw); err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	var waiting events.Envelope
	waitUntil(t, 10*time.Second, "turn.status_changed to WAITING_FOR_APPROVAL", func() bool {
		for _, env := range envsOf(col, "turn.status_changed") {
			var p struct {
				To string `json:"to"`
			}
			if json.Unmarshal(env.Payload, &p) == nil && p.To == "WAITING_FOR_APPROVAL" {
				waiting = env
				return true
			}
		}
		return false
	})
	turnNow := getRaw("turn.get", map[string]any{"session_id": e.sid, "turn_id": tr.ID})
	if string(waiting.InlineTurn) != turnNow {
		t.Errorf("turn.status_changed carries\n %s\nturn.get answers\n %s", waiting.InlineTurn, turnNow)
	}
	if got := getRaw("permission.get", map[string]any{"approval_id": pending[0].ID}); len(envsOf(col, "permission.requested")) != 1 ||
		string(envsOf(col, "permission.requested")[0].InlineApproval) != got {
		t.Errorf("permission.requested carries\n %s\npermission.get answers\n %s", envsOf(col, "permission.requested")[0].InlineApproval, got)
	}
	// turn.started carries the turn as it started: the same row but for
	// its status and update time.
	if started := envsOf(col, "turn.started"); len(started) != 1 {
		t.Errorf("%d turn.started", len(started))
	} else {
		var got, want map[string]any
		_ = json.Unmarshal(started[0].InlineTurn, &got)
		_ = json.Unmarshal([]byte(turnNow), &want)
		if got["status"] != "RUNNING" {
			t.Errorf("turn.started carries status %v", got["status"])
		}
		delete(got, "status")
		delete(got, "updated_at")
		delete(want, "status")
		delete(want, "updated_at")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("turn.started carries\n %v\nturn.get (but for status) answers\n %v", got, want)
		}
	}
	// A turn queued behind it, then cancelled.
	queued, err := e.c.TurnSubmitWith(ctx, e.sid, "later", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "turn.queued", func() bool { return len(envsOf(col, "turn.queued")) == 1 })
	if got, want := string(envsOf(col, "turn.queued")[0].InlineTurn), getRaw("turn.get", map[string]any{"session_id": e.sid, "turn_id": queued.ID}); got != want {
		t.Errorf("turn.queued carries\n %s\nturn.get answers\n %s", got, want)
	}
	if _, err := e.c.TurnCancel(ctx, e.sid, queued.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "turn.cancelled", func() bool { return len(envsOf(col, "turn.cancelled")) == 1 })
	if got, want := string(envsOf(col, "turn.cancelled")[0].InlineTurn), getRaw("turn.get", map[string]any{"session_id": e.sid, "turn_id": queued.ID}); got != want {
		t.Errorf("turn.cancelled carries\n %s\nturn.get answers\n %s", got, want)
	}
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if err := apr.Do(ctx, "permission.approve", map[string]any{"approval_id": pending[0].ID}, nil); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	waitUntil(t, 10*time.Second, "turn.completed", func() bool { return len(envsOf(col, "turn.completed")) > 0 })

	if got, want := string(envsOf(col, "turn.completed")[0].InlineTurn), getRaw("turn.get", map[string]any{"session_id": e.sid, "turn_id": tr.ID}); got != want {
		t.Errorf("turn.completed carries\n %s\nturn.get answers\n %s", got, want)
	}
	// None of them was read back by id.
	if _, turns, approvals := server.RecordReads(); turns != turns0 || approvals != approvals0 {
		t.Errorf("records read back by id: %d turns, %d approvals", turns-turns0, approvals-approvals0)
	}

	col.mu.Lock()
	envs := append([]events.Envelope(nil), col.envs...)
	col.mu.Unlock()
	seen := map[string]int{}
	var call, result map[string]any
	for _, env := range envs {
		switch env.Type {
		case "message.created", "message.updated":
			seen["item"]++
			var ids struct {
				ItemID string `json:"item_id"`
			}
			_ = json.Unmarshal(env.Payload, &ids)
			if len(env.InlineItem) == 0 {
				t.Errorf("%s %d (item %s) carries no item", env.Type, env.Sequence, ids.ItemID)
				continue
			}
			var got, want map[string]any
			_ = json.Unmarshal(env.InlineItem, &got)
			if err := e.c.Do(ctx, "conversation.get", map[string]any{"item_id": ids.ItemID}, &want); err != nil {
				t.Fatal(err)
			}
			summary := map[string]any{}
			for _, k := range []string{"tool_name", "call_id", "exit_code", "memory_kind"} {
				if v, ok := got[k]; ok {
					summary[k] = v
					delete(got, k)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s item differs from conversation.get:\n got %v\nwant %v", env.Type, got, want)
			}
			switch want["type"] {
			case "tool_call":
				call = summary
			case "tool_result":
				result = summary
			}
		case "turn.started":
			seen["turn"]++
			var tu struct {
				ID     string `json:"id"`
				Input  string `json:"input"`
				Status string `json:"status"`
			}
			if json.Unmarshal(env.InlineTurn, &tu) != nil || tu.ID != tr.ID || tu.Input != "run it" {
				t.Errorf("%s carries turn %s", env.Type, env.InlineTurn)
			}
		case "permission.requested":
			seen["approval"]++
			var got map[string]any
			if json.Unmarshal(env.InlineApproval, &got) != nil || !reflect.DeepEqual(got, wantApproval) {
				t.Errorf("permission.requested carries\n %s\nwant %v", env.InlineApproval, wantApproval)
			}
		case "turn.completed":
			if len(env.InlineTurn) == 0 {
				t.Errorf("turn.completed carries no turn")
			}
		}
	}
	if seen["item"] < 3 || seen["turn"] < 1 || seen["approval"] != 1 {
		t.Fatalf("events seen %v", seen)
	}
	if call["tool_name"] != "Bash" || call["call_id"] != "call_r" {
		t.Errorf("tool call summary %v", call)
	}
	if result["call_id"] != "call_r" || result["exit_code"] != float64(3) {
		t.Errorf("tool result summary %v", result)
	}

	// events.replay attaches the records only when asked.
	var plain, rich struct {
		Events []events.Envelope `json:"events"`
	}
	if err := e.c.Do(ctx, "events.replay", map[string]any{"session_id": e.sid, "types": []string{"message.created"}}, &plain); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx, "events.replay", map[string]any{"session_id": e.sid, "types": []string{"message.created"}, "records": true}, &rich); err != nil {
		t.Fatal(err)
	}
	if len(plain.Events) == 0 || len(plain.Events) != len(rich.Events) {
		t.Fatalf("replay: %d plain, %d with records", len(plain.Events), len(rich.Events))
	}
	for i := range plain.Events {
		if plain.Events[i].HasInline() || len(rich.Events[i].InlineItem) == 0 {
			t.Fatalf("replay event %d: plain inline %v, with records %q", i, plain.Events[i].HasInline(), rich.Events[i].InlineItem)
		}
	}
}

// envsOf returns the envelopes of one type the collector received.
func envsOf(col *collector, typ string) []events.Envelope {
	col.mu.Lock()
	defer col.mu.Unlock()
	var out []events.Envelope
	for _, env := range col.envs {
		if env.Type == typ {
			out = append(out, env)
		}
	}
	return out
}
