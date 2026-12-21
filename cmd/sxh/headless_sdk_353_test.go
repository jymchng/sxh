package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// rewindAnswer is a rewind_conversation response's body.
func rewindAnswer(t *testing.T, h *sdkHost, id string, req map[string]any) map[string]any {
	t.Helper()
	req["subtype"] = "rewind_conversation"
	h.control(id, req)
	r := h.response(id)
	body, _ := r["response"].(map[string]any)
	if r["subtype"] != "success" || body == nil {
		t.Fatalf("%s: %v", id, r)
	}
	return body
}

func sdkTurn(h *sdkHost, text, uuid string) map[string]any {
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}, "uuid": uuid})
	res := h.wait(isType("result", ""))
	h.wait(func(m map[string]any) bool {
		return m["type"] == "command_lifecycle" && m["command_uuid"] == uuid && (m["state"] == "completed" || m["state"] == "cancelled")
	})
	return res
}

// TestSDKRewindIfUnanswered: rewind_conversation as Claude Code 2.1.353
// answers it (probes sdk353, 2026-12-21). While a turn runs it is
// refused (turn_running); with if_unanswered true only the last user
// message is cut, and only when no assistant message answered it
// (else would_cut_more); without the key an earlier user message is a
// stale target; a value that is not the boolean true is ignored. Both
// capabilities are advertised.
func TestSDKRewindIfUnanswered(t *testing.T) {
	for _, c := range []string{"rewind_if_unanswered_v1", "rewind_refuse_if_open_elsewhere_v1", "mcp_set_servers_starts_in_v1"} {
		if !containsString(sdkCapabilities, c) || !containsString(sdkInitCapabilities, c) {
			t.Errorf("capability %s is not advertised", c)
		}
	}
	h, done, fk, closeIn := startSDK(t, false, nil)
	fk.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "slow", Match: "^slow$", Steps: []fake.ScriptStep{{Text: []string{"never"}, FirstTokenDelayMS: 20000}}},
		{Name: "quick", Match: "quick", Steps: []fake.ScriptStep{{Text: []string{"quick answer"}}}},
	}})
	u1, u2, u3 := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"
	if res := sdkTurn(h, "quick one", u1); res["subtype"] != "success" {
		t.Fatalf("first turn: %v", res)
	}
	want := func(name string, got map[string]any, text, reason string) {
		t.Helper()
		if got["rewound"] != false || got["error"] != text || got["reason"] != reason || got["prefillText"] != nil {
			t.Errorf("%s = %v, want the refusal %q (%s)", name, got, text, reason)
		}
	}
	// Answered, and the last message: nothing is cut.
	want("answered", rewindAnswer(t, h, "r1", map[string]any{"target_message_uuid": u1, "if_unanswered": true}),
		"more than an unanswered message would be cut", "would_cut_more")
	want("unknown", rewindAnswer(t, h, "r2", map[string]any{"target_message_uuid": "nope", "if_unanswered": true}),
		"target not found", "target_not_found")

	// A turn stopped before its first assistant message.
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "slow"}, "uuid": u2})
	h.wait(func(m map[string]any) bool {
		return m["type"] == "command_lifecycle" && m["command_uuid"] == u2 && m["state"] == "started"
	})
	want("running", rewindAnswer(t, h, "r3", map[string]any{"target_message_uuid": u2, "if_unanswered": true}), "turn running", "turn_running")
	want("running, plain", rewindAnswer(t, h, "r4", map[string]any{"target_message_uuid": u1}), "turn running", "turn_running")
	h.control("int", map[string]any{"subtype": "interrupt"})
	h.response("int")
	h.wait(isType("result", ""))
	h.wait(func(m map[string]any) bool {
		return m["type"] == "command_lifecycle" && m["command_uuid"] == u2 && m["state"] == "cancelled"
	})
	// The earlier message: more than the unanswered one would go, and
	// without the key it is a stale target.
	want("earlier, if_unanswered", rewindAnswer(t, h, "r5", map[string]any{"target_message_uuid": u1, "if_unanswered": true}),
		"more than an unanswered message would be cut", "would_cut_more")
	want("earlier", rewindAnswer(t, h, "r6", map[string]any{"target_message_uuid": u1, "if_unanswered": "yes"}), "stale target", "stale_target")
	// The unanswered one is cut; nobody else has the session open.
	got := rewindAnswer(t, h, "r7", map[string]any{"target_message_uuid": u2, "if_unanswered": true, "refuse_if_open_elsewhere": true})
	if got["rewound"] != true || got["prefillText"] != "slow" || got["targetMessageUuid"] != u2 {
		t.Fatalf("unanswered = %v, want it rewound", got)
	}
	removed, _ := got["removedUserMessageUuids"].([]any)
	first, _ := got["firstRemovedUuids"].([]any)
	if len(removed) == 0 || removed[0] != u2 || len(removed) != len(first) {
		t.Errorf("removedUserMessageUuids = %v, want the cut turn's lines %v", removed, first)
	}
	if kept, _ := got["lastKeptUuids"].([]any); len(kept) == 0 || kept[0] != u1 {
		t.Errorf("lastKeptUuids = %v, want the first turn's", got["lastKeptUuids"])
	}
	if res := sdkTurn(h, "quick three", u3); res["subtype"] != "success" || res["result"] != "quick answer" {
		t.Errorf("turn after the cut: %v", res)
	}
	closeIn()
	<-done
}

// TestSDKRewindRefusedIfOpenElsewhere: with refuse_if_open_elsewhere
// true a session another client has open is not cut
// (rewind_refuse_if_open_elsewhere_v1, Claude Code 2.1.353); without
// the key, or once that client is gone, it is.
func TestSDKRewindRefusedIfOpenElsewhere(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	pr, pw := io.Pipe()
	h := &sdkHost{t: t, in: pw}
	r := headlessRun{link: link, caps: caps, sid: sid, out: &lockedWriter{w: h}, errw: io.Discard, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid), verbose: true}
	r.sdk = newSDKCtl(r, false, false, nil)
	done := make(chan int, 1)
	go func() { done <- r.runStream(context.Background(), pr, "", false, make(chan os.Signal)) }()
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "quick", Match: "quick", Steps: []fake.ScriptStep{{Text: []string{"quick answer"}}}},
	}})
	u1, u2 := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	sdkTurn(h, "quick one", u1)
	sdkTurn(h, "quick two", u2)

	ctx := context.Background()
	other, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "other-" + t.Name(), Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := daemonlink.AttachOnly(ctx, other, sid, daemonlink.RoleObserver); err != nil {
		t.Fatal(err)
	}
	got := rewindAnswer(t, h, "r1", map[string]any{"target_message_uuid": u2, "refuse_if_open_elsewhere": true})
	if got["rewound"] != false || got["reason"] != "open_elsewhere" || got["error"] != "open elsewhere" {
		t.Errorf("open elsewhere = %v, want the refusal open_elsewhere", got)
	}
	_ = other.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got = rewindAnswer(t, h, "r2", map[string]any{"target_message_uuid": u2, "refuse_if_open_elsewhere": true})
		if got["rewound"] == true || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got["rewound"] != true || got["prefillText"] != "quick two" {
		t.Errorf("after the other client left = %v, want it rewound", got)
	}
	_ = pw.Close()
	<-done
}

// TestSDKMCPSetServersInBackground: mcp_set_servers with
// connect_in_background true answers without waiting for the servers
// and names them in pending; without the key, or with a value that is
// not the boolean, the answer has no pending
// (mcp_set_servers_starts_in_v1, Claude Code 2.1.353 probe
// sdk353/mcpbg).
func TestSDKMCPSetServersInBackground(t *testing.T) {
	h, done, _, closeIn := startSDK(t, false, nil)
	// A server that never answers: the foreground request would wait
	// for it.
	srv := map[string]any{"type": "stdio", "command": "sleep", "args": []any{"30"}}
	start := time.Now()
	h.control("s1", map[string]any{"subtype": "mcp_set_servers", "servers": map[string]any{"slow": srv}, "connect_in_background": true})
	r := h.response("s1")
	body, _ := r["response"].(map[string]any)
	if r["subtype"] != "success" || body == nil {
		t.Fatalf("mcp_set_servers: %v", r)
	}
	if p, ok := body["pending"].([]any); !ok || len(p) != 1 || p[0] != "slow" {
		t.Errorf("pending = %#v, want [slow]", body["pending"])
	}
	if a, _ := body["added"].([]any); len(a) != 1 || a[0] != "slow" {
		t.Errorf("added = %v", body["added"])
	}
	if e, _ := body["errors"].(map[string]any); len(e) != 0 {
		t.Errorf("errors = %v", body["errors"])
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the answer took %v: it waited for the server", took)
	}
	// Named again while it still connects: pending, not added.
	h.control("s2", map[string]any{"subtype": "mcp_set_servers", "servers": map[string]any{"slow": srv}, "connect_in_background": true})
	body, _ = h.response("s2")["response"].(map[string]any)
	if p, ok := body["pending"].([]any); !ok || len(p) != 1 || len(body["added"].([]any)) != 0 {
		t.Errorf("second request = %v, want pending [slow] and nothing added", body)
	}
	// mcp_status shows the server with the entry the host gave.
	h.control("st", map[string]any{"subtype": "mcp_status"})
	stBody, _ := h.response("st")["response"].(map[string]any)
	list, _ := stBody["mcpServers"].([]any)
	var entry map[string]any
	for _, v := range list {
		if m, _ := v.(map[string]any); m["name"] == "slow" {
			entry = m
		}
	}
	if cfg, _ := entry["config"].(map[string]any); entry == nil || cfg["command"] != "sleep" || cfg["type"] != "stdio" || entry["scope"] != "dynamic" {
		t.Errorf("mcp_status entry = %v, want the server's config", entry)
	}
	// Removing all: the key is there, empty.
	h.control("s3", map[string]any{"subtype": "mcp_set_servers", "servers": map[string]any{}, "connect_in_background": true})
	body, _ = h.response("s3")["response"].(map[string]any)
	if p, ok := body["pending"].([]any); !ok || len(p) != 0 {
		t.Errorf("empty request: pending = %#v, want []", body["pending"])
	}
	for id, v := range map[string]any{"s4": nil, "s5": "yes", "s6": false} {
		req := map[string]any{"subtype": "mcp_set_servers", "servers": map[string]any{}}
		if v != nil {
			req["connect_in_background"] = v
		}
		h.control(id, req)
		body, _ = h.response(id)["response"].(map[string]any)
		if _, ok := body["pending"]; ok || body == nil {
			t.Errorf("connect_in_background %v: %v, want no pending", v, body)
		}
	}
	closeIn()
	<-done
}

// TestSDKGoesOnAfterFailedTurn: a turn that fails (an API error as its
// result) ends its command as cancelled, with idle, and the run takes
// the next message; its status is the last turn's. Claude Code 2.1.353
// does so (probes errs and long, 2026-12-21); sxh said completed and
// ended the run at the failure.
func TestSDKGoesOnAfterFailedTurn(t *testing.T) {
	h, done, fk, closeIn := startSDK(t, false, nil)
	fk.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "bad", Match: "^bad$", Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "bad_request", Message: "something is wrong"}}}},
		{Name: "quick", Match: "^quick$", Steps: []fake.ScriptStep{{Text: []string{"quick answer"}}}},
	}})
	u1, u2 := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "bad"}, "uuid": u1})
	if res := h.wait(isType("result", "")); res["is_error"] != true {
		t.Fatalf("failed turn's result: %v", res)
	}
	end := h.wait(func(m map[string]any) bool {
		return m["type"] == "command_lifecycle" && m["command_uuid"] == u1 && m["state"] != "queued" && m["state"] != "started"
	})
	if end["state"] != "cancelled" || end["idle"] != true {
		t.Errorf("failed turn's command ended %v (idle %v), want cancelled with idle", end["state"], end["idle"])
	}
	if res := sdkTurn(h, "quick", u2); res["subtype"] != "success" || res["is_error"] == true || res["result"] != "quick answer" {
		t.Errorf("turn after the failure: %v", res)
	}
	closeIn()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d, want the last turn's 0", code)
	}
}

// TestEmptyUserMessageRunsATurn: a stream-json user message with empty
// content runs a turn whose prompt is "(no content)", as Claude Code
// 2.1.353's does (2.1.352: no more "This model does not support
// assistant message prefill" when such a message followed a reply);
// sxh ran no turn for it. A message of other blocks only is not empty.
func TestEmptyUserMessageRunsATurn(t *testing.T) {
	for _, c := range []struct {
		content any
		want    string
	}{
		{"", noContentText},
		{"  \n", noContentText},
		{[]any{}, noContentText},
		{[]any{map[string]any{"type": "text", "text": ""}}, noContentText},
		{"hi", "hi"},
		{[]any{map[string]any{"type": "image", "source": map[string]any{}}}, ""},
		{nil, ""},
	} {
		if got := userPrompt(map[string]any{"role": "user", "content": c.content}); got != c.want {
			t.Errorf("userPrompt(%#v) = %q, want %q", c.content, got, c.want)
		}
	}
	h, done, fk, closeIn := startSDK(t, false, nil)
	fk.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "empty", Match: `^\(no content\)$`, Steps: []fake.ScriptStep{{Text: []string{"nothing to answer"}}}},
		{Name: "quick", Match: "^quick$", Steps: []fake.ScriptStep{{Text: []string{"quick answer"}}}},
	}})
	u1, u2 := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	sdkTurn(h, "quick", u1)
	if res := sdkTurn(h, "", u2); res["subtype"] != "success" || res["result"] != "nothing to answer" || res["user_message_uuid"] != u2 {
		t.Errorf("empty message's result: %v", res)
	}
	closeIn()
	<-done
}

// TestSDKInitWorkflowSource: initialize's entry of a bundled workflow
// command names its source, as Claude Code 2.1.353's does (parity run
// sdk/control: commands[deep-research].source = "workflow").
func TestSDKInitWorkflowSource(t *testing.T) {
	h, done, _, closeIn := startSDK(t, false, nil)
	h.control("i1", map[string]any{"subtype": "initialize"})
	body, _ := h.response("i1")["response"].(map[string]any)
	cmds, _ := body["commands"].([]any)
	found, review := false, false
	for _, c := range cmds {
		m, _ := c.(map[string]any)
		switch {
		case m["name"] == "deep-research":
			found = true
			if m["source"] != "workflow" || m["descriptionEnding"] != " (dynamic workflow)" {
				t.Errorf("deep-research = %v, want source workflow", m)
			}
		case m["name"] == "code-review":
			review = true
			// The description carries the nits filter's sentence, as
			// Claude Code 2.1.353's initialize does (golden sdk_control).
			if d, _ := m["description"].(string); !strings.HasSuffix(d, " The choice stays until you pass --max-findings default. On Fable and on Opus 5.5 or later, at every level but max, nits and bugs that predate the change are left out unless you pass --include-nits or --include-pre-existing.") {
				t.Errorf("code-review description = %q", d)
			}
		}
		if m["name"] != "deep-research" && m["source"] != nil {
			t.Errorf("%v has a source: %v", m["name"], m["source"])
		}
	}
	if !found || !review {
		t.Errorf("initialize lists no deep-research or code-review command (%d commands)", len(cmds))
	}
	closeIn()
	<-done
}

// mcp_set_servers adds an in-process (type sdk) server the host does not
// serve, lists it first, then the others in the order given (added) or
// set (removed), and mcp_status shows it pending (Claude Code 2.1.353,
// capture cc-2.1.353/sdk-capabilities).
func TestSDKMCPSetServersOrderAndSDKEntries(t *testing.T) {
	h, done, _, closeIn := startSDK(t, false, nil)
	set := func(id, servers string) map[string]any {
		_, _ = h.in.Write([]byte(`{"type":"control_request","request_id":"` + id + `","request":{"subtype":"mcp_set_servers","servers":` + servers + `,"connect_in_background":true}}` + "\n"))
		body, _ := h.response(id)["response"].(map[string]any)
		return body
	}
	list := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	body := set("o1", `{"zeta":{"type":"stdio","command":"sleep","args":["30"]},"bad":{"command":"/nonexistent/x"},"calc2":{"type":"sdk"}}`)
	if got := list(body["added"]); got != `["calc2","zeta","bad"]` {
		t.Errorf("added = %s", got)
	}
	if got := list(body["pending"]); got != `["zeta","bad"]` {
		t.Errorf("pending = %s", got)
	}
	h.control("st", map[string]any{"subtype": "mcp_status"})
	stBody, _ := h.response("st")["response"].(map[string]any)
	found := false
	for _, v := range stBody["mcpServers"].([]any) {
		if m, _ := v.(map[string]any); m["name"] == "calc2" {
			found = m["status"] == "pending" && m["transport"] == "sdk"
		}
	}
	if !found {
		t.Errorf("mcp_status: %v", stBody)
	}
	body = set("o2", `{"other":{"type":"stdio","command":"sleep","args":["30"]}}`)
	if got := list(body["removed"]); got != `["calc2","zeta","bad"]` {
		t.Errorf("removed = %s", got)
	}
	closeIn()
	<-done
}
