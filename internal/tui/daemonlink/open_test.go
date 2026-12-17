package daemonlink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/testutil/rpccount"
)

// openFixture is a real daemon and a link whose RPCs are counted.
func openFixture(t *testing.T) (*daemontest.Daemon, *Client, *rpccount.Counter, string) {
	t.Helper()
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	counter := rpccount.New()
	t.Cleanup(counter.Close)
	link, err := Dial(context.Background(), Options{Socket: d.Socket, ClientID: "open-test", Dial: counter.Dial})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	return d, link, counter, ws
}

// PERF-BOOT-10: the launch's calls after a session.open take its
// answers: the create, the attach and the tail snapshot are its steps,
// the start-up reads come as notifications, and none of them goes to the
// daemon again. The answers are the ones the calls get on their own.
func TestOpenAnswersTheLaunchCalls(t *testing.T) {
	_, link, counter, ws := openFixture(t)
	ctx := context.Background()
	steps := append([]OpenCall{link.CreateStep(ctx, "open", ws)}, link.AttachSteps(ctx, SessionPlaceholder, RoleApprover, 0)...)
	steps = append(steps, OpenCall{Method: "settings.get", Params: map[string]any{"session_id": SessionPlaceholder}, View: "values"})
	reads := []OpenCall{
		{Method: "model.list", Params: map[string]any{"session_id": SessionPlaceholder}},
		{Method: "session.todos", Params: map[string]any{"session_id": SessionPlaceholder}},
		{Method: "events.replay", Params: map[string]any{"session_id": SessionPlaceholder, "after": 0, "limit": 500, "types": []string{"model.fallback"}}},
	}
	res, err := link.Open(ctx, OpenRequest{Steps: steps, Reads: reads})
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID == "" || res.Answered != len(steps) || res.Stopped {
		t.Fatalf("open: %+v", res)
	}
	opened := counter.Counts()
	if len(opened) != 1 || opened["session.open"] != 1 {
		t.Fatalf("the open sent %v, want one session.open", opened)
	}
	counter.Reset()

	// The launch code, as cmd/sxh runs it.
	info, err := link.CreateSession(ctx, "open", ws, "launch-key")
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != res.SessionID {
		t.Fatalf("CreateSession got %s, the open created %s", info.ID, res.SessionID)
	}
	snap, err := AttachTail(ctx, link, info.ID, RoleApprover, 0)
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		View     string `json:"view"`
		Settings []struct {
			Key         string          `json:"key"`
			Set         bool            `json:"set"`
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"settings"`
	}
	if err := link.Call(ctx, "settings.get", map[string]any{"session_id": info.ID}, &values); err != nil {
		t.Fatal(err)
	}
	var models, todos, replay json.RawMessage
	for _, c := range []struct {
		method string
		params map[string]any
		out    *json.RawMessage
	}{
		{"model.list", map[string]any{"session_id": info.ID}, &models},
		{"session.todos", map[string]any{"session_id": info.ID}, &todos},
		{"events.replay", map[string]any{"session_id": info.ID, "after": 0, "limit": 500, "types": []any{"model.fallback"}}, &replay},
	} {
		if err := link.Call(ctx, c.method, c.params, c.out); err != nil {
			t.Fatalf("%s: %v", c.method, err)
		}
	}
	got := counter.Counts()
	for _, m := range []string{"session.create", "session.snapshot", "settings.get", "model.list", "session.todos", "events.replay"} {
		if got[m] != 0 {
			t.Errorf("%s went to the daemon (%v): the open's answer was not used", m, got)
		}
	}
	// The attach on the control connection came from the open; only the
	// session socket's own attach is sent.
	if got["session.attach"] > 1 {
		t.Errorf("session.attach sent %d times: %v", got["session.attach"], got)
	}
	if steps, reads := link.PendingPrimes(); len(steps)+len(reads) > 0 {
		t.Errorf("answers left: %v %v", steps, reads)
	}

	// The same calls on their own answer the same.
	counter.Reset()
	again, err := AttachTail(ctx, link, info.ID, RoleApprover, 0)
	if err != nil {
		t.Fatal(err)
	}
	if again.Session.ID != snap.Session.ID || len(again.Items) != len(snap.Items) || again.Cursor < snap.Cursor {
		t.Errorf("snapshot from the open %+v differs from one on its own %+v", snap, again)
	}
	var full struct {
		Settings []struct {
			Key         string          `json:"key"`
			Set         bool            `json:"set"`
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"settings"`
	}
	if err := link.Call(ctx, "settings.get", map[string]any{"session_id": info.ID}, &full); err != nil {
		t.Fatal(err)
	}
	if values.View != "values" || len(values.Settings) != len(full.Settings) {
		t.Fatalf("values view: %q, %d keys; settings.get: %d keys", values.View, len(values.Settings), len(full.Settings))
	}
	described := 0
	for i, e := range full.Settings {
		v := values.Settings[i]
		if v.Key != e.Key || v.Set != e.Set || (e.Set && string(v.Value) != string(e.Value)) {
			t.Errorf("key %s: values view %+v, settings.get %+v", e.Key, v, e)
		}
		if v.Description != "" {
			t.Errorf("key %s: the values view carries its description", e.Key)
		}
		if e.Description != "" {
			described++
		}
	}
	if described == 0 {
		t.Error("settings.get has no descriptions: the comparison proves nothing")
	}
	var models2 json.RawMessage
	if err := link.Call(ctx, "model.list", map[string]any{"session_id": info.ID}, &models2); err != nil {
		t.Fatal(err)
	}
	if string(models) != string(models2) {
		t.Errorf("model.list from the open differs:\n%s\n%s", models, models2)
	}
}

// A call the open did not foresee that may change state drops the
// answers kept: the calls after it go to the daemon, as they would have.
func TestOpenUnplannedWriteDropsAnswers(t *testing.T) {
	_, link, counter, ws := openFixture(t)
	ctx := context.Background()
	info, err := link.CreateSession(ctx, "drop", ws, "drop-key")
	if err != nil {
		t.Fatal(err)
	}
	if err := link.AttachOnly(ctx, info.ID, RoleController); err != nil {
		t.Fatal(err)
	}
	if _, err := link.Open(ctx, OpenRequest{SessionID: info.ID, Reads: []OpenCall{
		{Method: "session.todos", Params: map[string]any{"session_id": SessionPlaceholder}},
		{Method: "model.list", Params: map[string]any{"session_id": SessionPlaceholder}},
		{Method: "shell.status", Params: map[string]any{}, KeepOnWrite: true},
	}}); err != nil {
		t.Fatal(err)
	}
	counter.Reset()
	// A read the open did not ask keeps them.
	if err := link.Call(ctx, "session.get", map[string]any{"session_id": info.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(ctx, "session.todos", map[string]any{"session_id": info.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if counter.Counts()["session.todos"] != 0 {
		t.Fatal("session.todos went to the daemon after a read")
	}
	// A write drops them (but the ones kept on writes).
	if err := link.Call(ctx, "session.update", map[string]any{"session_id": info.ID, "name": "renamed"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(ctx, "model.list", map[string]any{"session_id": info.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(ctx, "shell.status", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	got := counter.Counts()
	if got["model.list"] != 1 {
		t.Errorf("model.list after a write: %d on the wire, want 1 (%v)", got["model.list"], got)
	}
	if got["shell.status"] != 0 {
		t.Errorf("shell.status (kept on writes) went to the daemon: %v", got)
	}
}

// Steps stop at the first error, which the matching call gets as its
// own; stop_if ends them at an answer the client must act on; an
// optional step's error does not end them.
func TestOpenStepsStop(t *testing.T) {
	_, link, counter, ws := openFixture(t)
	ctx := context.Background()
	info, err := link.CreateSession(ctx, "stop", ws, "stop-key")
	if err != nil {
		t.Fatal(err)
	}
	wireErr := link.doWire(ctx, "session.get", map[string]any{"session_id": "ses_nope"}, nil)
	res, err := link.Open(ctx, OpenRequest{SessionID: info.ID, Steps: []OpenCall{
		{Method: "session.get", Params: map[string]any{"session_id": "ses_maybe"}, Optional: true},
		{Method: "session.get", Params: map[string]any{"session_id": "ses_nope"}},
		{Method: "model.list", Params: map[string]any{}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Answered != 2 || !res.Stopped {
		t.Fatalf("open: %+v, want 2 answered and stopped", res)
	}
	counter.Reset()
	err = link.Call(ctx, "session.get", map[string]any{"session_id": "ses_nope"}, nil)
	var re, we *RPCError
	if !errors.As(err, &re) || !errors.As(wireErr, &we) || re.Code != we.Code || re.Message != we.Message {
		t.Fatalf("the step's error %v differs from the call's own %v", err, wireErr)
	}
	if n := counter.Counts()["session.get"]; n != 0 {
		t.Fatalf("session.get went to the daemon")
	}

	res, err = link.Open(ctx, OpenRequest{SessionID: info.ID, Steps: []OpenCall{
		{Method: "session.get", Params: map[string]any{"session_id": SessionPlaceholder}, StopIf: map[string]any{"id": info.ID}},
		{Method: "model.list", Params: map[string]any{}},
	}})
	if err != nil || res.Answered != 1 || !res.Stopped {
		t.Fatalf("stop_if: %+v %v", res, err)
	}
	link.DropPrimes()

	// A write is no read.
	_, err = link.Open(ctx, OpenRequest{SessionID: info.ID, Reads: []OpenCall{{Method: "session.configure", Params: map[string]any{"session_id": SessionPlaceholder}}}})
	if !IsCode(err, -32602) {
		t.Fatalf("a write as a read: %v, want invalid params", err)
	}
}

// An older daemon answers session.open with "method not found": Open
// says ErrOpenUnsupported and keeps nothing.
func TestOpenOlderDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("", "oo")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					var req struct {
						ID json.RawMessage `json:"id"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.ID) == 0 {
						continue
					}
					_, _ = c.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"error":{"code":-32601,"message":"method not found","data":"session.open"}}` + "\n"))
				}
			}()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	link, err := Dial(ctx, Options{Socket: sock, ClientID: "old"})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	_, err = link.Open(ctx, OpenRequest{Steps: []OpenCall{{Method: "runtime.capabilities", Params: map[string]any{}}},
		Reads: []OpenCall{{Method: "model.list", Params: map[string]any{}}}})
	if !errors.Is(err, ErrOpenUnsupported) {
		t.Fatalf("Open on an older daemon: %v", err)
	}
	if steps, reads := link.PendingPrimes(); len(steps)+len(reads) > 0 || link.primes.live.Load() != 0 {
		t.Fatalf("answers kept: %v %v", steps, reads)
	}
}

// canonical matches params whatever the types and member order the call
// sites use.
func TestOpenCanonicalParams(t *testing.T) {
	a := canonical(map[string]any{"b": []string{"x"}, "a": 500, "s": "$session"}, nil)
	b := canonical(map[string]any{"s": "$session", "a": float64(500), "b": []any{"x"}}, nil)
	if a != b {
		t.Fatalf("%s != %s", a, b)
	}
	if canonical(map[string]any{"k": 1, "i": "x"}, []string{"i"}) != canonical(map[string]any{"k": 1, "i": "y"}, []string{"i"}) {
		t.Fatal("loose member compared")
	}
	if !reflect.DeepEqual(fillSession(map[string]any{"session_id": "$session", "x": 1}, "ses_1"), map[string]any{"session_id": "ses_1", "x": 1}) {
		t.Fatal("fillSession")
	}
}
