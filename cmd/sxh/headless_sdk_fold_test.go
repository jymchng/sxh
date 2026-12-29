package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// foldSDK starts a stream-json run with the control protocol and
// --include-partial-messages; queued reports how many turns wait in the
// daemon's queue.
func foldSDK(t *testing.T) (h *sdkHost, done chan int, fk *fake.Fake, queued func() int, closeIn func()) {
	t.Helper()
	return foldSDKLink(t, nil)
}

// foldSDKLink is foldSDK with the run's link to the daemon wrapped.
func foldSDKLink(t *testing.T, wrap func(*sdkHost, daemonlink.Link) daemonlink.Link) (h *sdkHost, done chan int, fk *fake.Fake, queued func() int, closeIn func()) {
	t.Helper()
	d, link, caps, sid, ws := printDaemon(t)
	pr, pw := io.Pipe()
	h = &sdkHost{t: t, in: pw}
	if wrap != nil {
		link = wrap(h, link)
	}
	r := headlessRun{link: link, caps: caps, sid: sid, out: &lockedWriter{w: h}, errw: io.Discard, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid), verbose: true, partial: true}
	r.sdk = newSDKCtl(r, false, false, nil)
	done = make(chan int, 1)
	go func() { done <- r.runStream(context.Background(), pr, "", false, make(chan os.Signal)) }()
	queued = func() int {
		var out struct {
			Turns []json.RawMessage `json:"turns"`
		}
		if err := link.Call(context.Background(), "turn.queue.list", map[string]any{"session_id": sid}, &out); err != nil {
			t.Fatal(err)
		}
		return len(out.Turns)
	}
	return h, done, d.Fake(), queued, func() { _ = pw.Close() }
}

func foldUser(text, uuid string, extra map[string]any) map[string]any {
	m := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}, "uuid": uuid}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func lifecycleOf(uuid, st string) func(map[string]any) bool {
	return func(m map[string]any) bool {
		return m["type"] == "command_lifecycle" && m["command_uuid"] == uuid && m["state"] == st
	}
}

func uuidsOf(m map[string]any) string {
	list, _ := m["user_message_uuids"].([]any)
	var out []string
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s[:4])
	}
	return strings.Join(out, ",")
}

func foldWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

const (
	foldU1 = "66666666-6666-4666-8666-666666666666"
	foldU2 = "77777777-7777-4777-8777-777777777777"
	foldU3 = "88888888-8888-4888-8888-888888888888"
)

// foldStart runs the first message to its tool call (held at g1), sends
// the second while the tool round is open, and lets the turn take it:
// the second request (held at g2) carries it.
func foldStart(t *testing.T, h *sdkHost, fk *fake.Fake, queued func() int, second map[string]any) {
	t.Helper()
	ctx := context.Background()
	h.send(foldUser("start the work", foldU1, nil))
	h.wait(lifecycleOf(foldU1, "started"))
	h.wait(isType("system", "init"))
	if err := fk.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	h.send(second)
	h.wait(lifecycleOf(foldU2, "queued"))
	foldWait(t, "the daemon's queue to hold the message", func() bool { return queued() == 1 })
	fk.Release("g1")
	h.wait(lifecycleOf(foldU2, "started"))
	st := h.wait(func(m map[string]any) bool { return m["type"] == "system" && m["status"] == "requesting" })
	if got := uuidsOf(st); got != "6666,7777" {
		t.Fatalf("requesting names %q, want both messages", got)
	}
	if err := fk.WaitHeld(ctx, "g2"); err != nil {
		t.Fatal(err)
	}
}

func foldSteps(fk *fake.Fake, rest ...fake.Step) {
	read := json.RawMessage(`{"file_path":"nope.txt"}`)
	fk.SetSteps(append([]fake.Step{
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: read}}},
	}, rest...)...)
}

// A message sent while a turn works is taken into the turn after its
// tool result, as Claude Code 2.1.351 (captures cc-2.1.351/sdkctl
// sdk3-fold): started, the requesting status names both, its completed
// comes before the turn's result and the starter's after; the result
// names both, and is the starter's.
func TestSDKFoldMidTurn(t *testing.T) {
	h, done, fk, queued, closeIn := foldSDK(t)
	foldSteps(fk, fake.ScriptStep{Hold: "g2", Text: []string{"both done"}})
	foldStart(t, h, fk, queued, foldUser("second thought", foldU2, nil))
	fk.Release("g2")
	h.wait(lifecycleOf(foldU2, "completed"))
	res := h.wait(isType("result", ""))
	if res["subtype"] != "success" || res["result"] != "both done" || res["user_message_uuid"] != foldU1 || uuidsOf(res) != "6666,7777" {
		t.Errorf("result: %v", res)
	}
	h.wait(lifecycleOf(foldU1, "completed"))
	reqs := fk.Requests()
	if len(reqs) != 2 || !strings.Contains(sdkRequestText(reqs[1]), "The user sent a new message while you were working:\nsecond thought\n") {
		t.Errorf("requests: %d", len(reqs))
	}
	closeIn()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d", code)
	}
}

// An interrupt after a message was taken, without
// requeue_if_interrupted_within_ms (sdk3-foldint): nothing is put back,
// the taken message is cancelled before the result, the starter after
// it with idle, and the run ends with status 1.
func TestSDKFoldInterrupted(t *testing.T) {
	h, done, fk, queued, closeIn := foldSDK(t)
	foldSteps(fk, fake.ScriptStep{Hold: "g2", Text: []string{"never"}})
	foldStart(t, h, fk, queued, foldUser("second thought", foldU2, nil))
	h.control("int", map[string]any{"subtype": "interrupt"})
	r := h.response("int")["response"].(map[string]any)
	if q, _ := r["still_queued"].([]any); len(q) != 0 || r["put_back"] != nil {
		t.Errorf("interrupt answer: %v", r)
	}
	h.wait(lifecycleOf(foldU2, "cancelled"))
	res := h.wait(isType("result", ""))
	if res["subtype"] != "error_during_execution" || res["user_message_uuid"] != foldU1 || uuidsOf(res) != "6666,7777" {
		t.Errorf("result: %v", res)
	}
	// The diagnostic names the last response's stop reason (the fake
	// provider gives none; Claude Code's stub run says tool_use).
	stop, _ := res["stop_reason"].(string)
	if stop == "" {
		stop = "null"
	}
	if errs, _ := res["errors"].([]any); len(errs) != 1 || !strings.HasSuffix(errs[0].(string), "stop_reason="+stop) {
		t.Errorf("errors: %v", res["errors"])
	}
	if _, has := res["first_request_input_tokens"]; has {
		t.Errorf("an interrupted turn's result has first_request_input_tokens: %v", res)
	}
	last := h.wait(lifecycleOf(foldU1, "cancelled"))
	if last["idle"] != true {
		t.Errorf("the starter's cancelled is not idle: %v", last)
	}
	fk.ReleaseAll()
	closeIn()
	if code := <-done; code != exitError {
		t.Errorf("exit %d, want 1", code)
	}
}

// cancelSpy records whether the answer to the interrupt was already
// written when the run asked the daemon to stop the turn.
type cancelSpy struct {
	daemonlink.Link
	h        *sdkHost
	answered chan bool
}

func (s *cancelSpy) Cancel(ctx context.Context, sessionID, turnID string) error {
	s.h.mu.Lock()
	found := false
	for _, m := range s.h.lines {
		r, _ := m["response"].(map[string]any)
		if m["type"] == "control_response" && r["request_id"] == "int" {
			found = true
		}
	}
	s.h.mu.Unlock()
	select {
	case s.answered <- found:
	default:
	}
	return s.Link.Cancel(ctx, sessionID, turnID)
}

// The interrupt is answered before the turn is stopped, so the lines of
// the turn's end can only follow the answer (Claude Code 2.1.351,
// captures sdkctl sdk3-foldint: control_response, then the taken
// message's cancelled, the result, the starter's cancelled). sxh
// answered after turn.cancel returned; on a busy machine the event
// stream wrote the cancelled line first and TestSDKFoldInterrupted,
// which reads the lines in order, failed.
func TestSDKInterruptAnsweredBeforeTheTurnStops(t *testing.T) {
	answered := make(chan bool, 1)
	h, done, fk, queued, closeIn := foldSDKLink(t, func(h *sdkHost, l daemonlink.Link) daemonlink.Link {
		return &cancelSpy{Link: l, h: h, answered: answered}
	})
	foldSteps(fk, fake.ScriptStep{Hold: "g2", Text: []string{"never"}})
	foldStart(t, h, fk, queued, foldUser("second thought", foldU2, nil))
	h.control("int", map[string]any{"subtype": "interrupt"})
	select {
	case ok := <-answered:
		if !ok {
			t.Error("the turn was stopped before the interrupt was answered")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the turn was never stopped")
	}
	h.response("int")
	h.wait(lifecycleOf(foldU2, "cancelled"))
	h.wait(isType("result", ""))
	h.wait(lifecycleOf(foldU1, "cancelled"))
	fk.ReleaseAll()
	closeIn()
	if code := <-done; code != exitError {
		t.Errorf("exit %d, want 1", code)
	}
}

// interrupt_requeue_taken_v1 (sdk3-rq3): an interrupt that crosses with
// the taking of a message sent with requeue_if_interrupted_within_ms
// puts it back. Lifecycle queued again, the answer's still_queued and
// put_back, the interrupted result without it, and its own turn, whose
// request has the prompt once, unwrapped.
func TestSDKFoldPutBack(t *testing.T) {
	h, done, fk, queued, closeIn := foldSDK(t)
	foldSteps(fk, fake.ScriptStep{Hold: "g2", Text: []string{"never"}}, fake.TextStep{Chunks: []string{"second answer"}})
	foldStart(t, h, fk, queued, foldUser("second thought", foldU2, map[string]any{"requeue_if_interrupted_within_ms": 10000}))
	h.control("int", map[string]any{"subtype": "interrupt"})
	h.wait(lifecycleOf(foldU2, "queued"))
	r := h.response("int")["response"].(map[string]any)
	still, _ := r["still_queued"].([]any)
	back, _ := r["put_back"].([]any)
	if len(still) != 1 || still[0] != foldU2 || len(back) != 1 || back[0] != foldU2 {
		t.Fatalf("interrupt answer: %v", r)
	}
	res := h.wait(isType("result", ""))
	if res["subtype"] != "error_during_execution" || res["user_message_uuid"] != foldU1 || uuidsOf(res) != "6666" {
		t.Errorf("interrupted result: %v", res)
	}
	first := h.wait(lifecycleOf(foldU1, "cancelled"))
	if first["idle"] != nil {
		t.Errorf("the starter's cancelled says idle with a message waiting: %v", first)
	}
	fk.ReleaseAll()
	h.wait(lifecycleOf(foldU2, "started"))
	if init := h.wait(isType("system", "init")); uuidsOf(init) != "7777" {
		t.Errorf("init of the message's own turn: %v", init["user_message_uuids"])
	}
	// The first assistant line of every turn names its user message,
	// the second turn's too (Claude Code 2.1.358, parity runs sdk353/*).
	if a := h.wait(isType("assistant", "")); a["user_message_uuid"] != foldU2 {
		t.Errorf("the second turn's first assistant line: %v", a["user_message_uuid"])
	}
	res = h.wait(isType("result", ""))
	if res["subtype"] != "success" || res["result"] != "second answer" || res["user_message_uuid"] != foldU2 || uuidsOf(res) != "7777" {
		t.Errorf("the result of the message put back: %v", res)
	}
	h.wait(lifecycleOf(foldU2, "completed"))
	reqs := fk.Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	if text := sdkRequestText(reqs[2]); strings.Count(text, "second thought") != 1 || strings.Contains(text, "while you were working") ||
		!strings.Contains(text, "[Request interrupted by user]") {
		t.Errorf("the request of the message put back:\n%s", text)
	}
	// A second interrupt, idle now, has nothing to put back.
	h.control("int2", map[string]any{"subtype": "interrupt"})
	if r := h.response("int2")["response"].(map[string]any); r["put_back"] != nil {
		t.Errorf("idle interrupt: %v", r)
	}
	closeIn()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d", code)
	}
}

// lateLink is a busy machine: the run follows its second turn only when
// that turn has ended, reads its events one at a time, and its snapshot's
// cursor is lag events older than the state it shows.
type lateLink struct {
	daemonlink.Link
	lag      int64
	attaches atomic.Int32
}

func (l *lateLink) Attach(ctx context.Context, sid string, role daemonlink.Role) (state.Snapshot, error) {
	snap, err := l.Link.Attach(ctx, sid, role)
	if l.attaches.Add(1) != 2 {
		return snap, err
	}
	for deadline := time.Now().Add(20 * time.Second); err == nil && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if n := len(snap.Turns); n > 0 && slices.ContainsFunc(snap.Turns, func(t state.Turn) bool { return t.Status == state.TurnCompleted }) {
			snap.Cursor -= l.lag
			return snap, nil
		}
		snap, err = l.Link.Attach(ctx, sid, role)
	}
	return snap, errors.Join(err, errors.New("the second turn never ended"))
}

func (l *lateLink) Stream(ctx context.Context, sid string, cursor int64, out daemonlink.Sender) error {
	return l.Link.Stream(ctx, sid, cursor, daemonlink.SenderFunc(func(m tea.Msg) {
		ev, ok := m.(daemonlink.EventsMsg)
		if !ok {
			out.Send(m)
			return
		}
		for _, e := range ev.Events {
			one := ev
			one.Events = []state.Event{e}
			out.Send(one)
		}
	}))
}

// A turn that ended before the run followed it has all its lines, the
// answer before the result, however its events arrive (ci's race job lost
// the assistant line: the first batch counted as the end of the replay).
func TestSDKLateTurnKeepsItsLines(t *testing.T) {
	for _, lag := range []int64{0, 3} {
		t.Run(fmt.Sprint("lag ", lag), func(t *testing.T) {
			h, done, fk, queued, closeIn := foldSDKLink(t, func(_ *sdkHost, l daemonlink.Link) daemonlink.Link {
				return &lateLink{Link: l, lag: lag}
			})
			foldSteps(fk, fake.ScriptStep{Hold: "g2", Text: []string{"never"}}, fake.TextStep{Chunks: []string{"second answer"}})
			foldStart(t, h, fk, queued, foldUser("second thought", foldU2, map[string]any{"requeue_if_interrupted_within_ms": 10000}))
			h.control("int", map[string]any{"subtype": "interrupt"})
			h.wait(lifecycleOf(foldU1, "cancelled"))
			h.wait(isType("system", "init"))
			if a := h.wait(isType("assistant", "")); a["user_message_uuid"] != foldU2 {
				t.Errorf("the assistant line: %v", a)
			}
			if res := h.wait(isType("result", "")); res["result"] != "second answer" || uuidsOf(res) != "7777" {
				t.Errorf("the result: %v", res)
			}
			fk.ReleaseAll()
			closeIn()
			if code := <-done; code != exitOK {
				t.Errorf("exit %d", code)
			}
		})
	}
}

// Messages queued behind a turn that calls no tool start one turn
// together (sdk3-join): started for each, an init that names both, one
// request with the prompts as one text, a result that is the last
// message's, and completed for each after it. A message cancelled
// with cancel_async_message leaves the daemon's queue too.
func TestSDKQueuedStartTogether(t *testing.T) {
	h, done, fk, queued, closeIn := foldSDK(t)
	fk.SetSteps(
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"slow", " answer"}},
		fake.TextStep{Chunks: []string{"two and three"}},
	)
	h.send(foldUser("first", foldU1, nil))
	h.wait(isType("system", "init"))
	if err := fk.WaitHeld(context.Background(), "g1"); err != nil {
		t.Fatal(err)
	}
	gone := "99999999-9999-4999-8999-999999999999"
	h.send(foldUser("withdrawn", gone, nil))
	h.wait(lifecycleOf(gone, "queued"))
	foldWait(t, "the daemon's queue to hold the message", func() bool { return queued() == 1 })
	h.control("drop", map[string]any{"subtype": "cancel_async_message", "message_uuid": gone})
	if r := h.response("drop")["response"].(map[string]any); r["cancelled"] != true {
		t.Fatalf("cancel_async_message: %v", r)
	}
	foldWait(t, "the withdrawn message to leave the daemon's queue", func() bool { return queued() == 0 })
	h.send(foldUser("say two", foldU2, nil))
	h.send(foldUser("say three", foldU3, nil))
	h.wait(lifecycleOf(foldU3, "queued"))
	foldWait(t, "the daemon's queue to hold both messages", func() bool { return queued() == 2 })
	fk.Release("g1")
	res := h.wait(isType("result", ""))
	if res["result"] != "slow answer" || uuidsOf(res) != "6666" {
		t.Errorf("first result: %v", res)
	}
	h.wait(lifecycleOf(foldU1, "completed"))
	h.wait(lifecycleOf(foldU2, "started"))
	h.wait(lifecycleOf(foldU3, "started"))
	if init := h.wait(isType("system", "init")); uuidsOf(init) != "7777,8888" {
		t.Errorf("init names %q, want both", uuidsOf(init))
	}
	res = h.wait(isType("result", ""))
	if res["result"] != "two and three" || res["user_message_uuid"] != foldU3 || uuidsOf(res) != "7777,8888" {
		t.Errorf("joined result: %v", res)
	}
	h.wait(lifecycleOf(foldU2, "completed"))
	h.wait(lifecycleOf(foldU3, "completed"))
	reqs := fk.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (one turn for both messages)", len(reqs))
	}
	if text := sdkRequestText(reqs[1]); !strings.Contains(text, "say two\nsay three") || strings.Contains(text, "withdrawn") {
		t.Errorf("the joined request:\n%s", text)
	}
	closeIn()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d", code)
	}
}

// requeue_if_interrupted_within_ms: a whole number from 1, at most
// 10000; nothing without a uuid.
func TestRequeueOf(t *testing.T) {
	for _, c := range []struct {
		msg  string
		want int
	}{
		{`{"uuid":"u","requeue_if_interrupted_within_ms":250}`, 250},
		{`{"uuid":"u","requeue_if_interrupted_within_ms":99999}`, 10000},
		{`{"uuid":"u","requeue_if_interrupted_within_ms":0}`, 0},
		{`{"uuid":"u","requeue_if_interrupted_within_ms":1.5}`, 0},
		{`{"uuid":"u","requeue_if_interrupted_within_ms":"250"}`, 0},
		{`{"requeue_if_interrupted_within_ms":250}`, 0},
		{`{"uuid":"u"}`, 0},
	} {
		var m map[string]any
		_ = json.Unmarshal([]byte(c.msg), &m)
		if got := requeueOf(m); got != c.want {
			t.Errorf("requeueOf(%s) = %d, want %d", c.msg, got, c.want)
		}
	}
	// The window runs from the requesting status; an answered message
	// and one that joined at the turn's start do not go back.
	now := time.Now()
	c := &sdkCtl{folded: []sdkFold{{uuid: "u", queued: "q", requeueMS: 500, requestAt: now.Add(-400 * time.Millisecond)}}}
	if c.putBackCandidate(now) == nil {
		t.Error("inside the window: no candidate")
	}
	if c.putBackCandidate(now.Add(200*time.Millisecond)) != nil {
		t.Error("after the window: a candidate")
	}
	c.folded[0].requestAt = time.Time{}
	if c.putBackCandidate(now.Add(time.Hour)) == nil {
		t.Error("before the requesting status: no candidate")
	}
	c.folded[0].answered = true
	if c.putBackCandidate(now) != nil {
		t.Error("answered: a candidate")
	}
	c.folded[0].answered, c.folded[0].atStart = false, true
	if c.putBackCandidate(now) != nil {
		t.Error("joined at the start: a candidate")
	}
}

func sdkRequestText(req providers.Request) string {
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

// initialize's models end with the list price where the provider has
// one, as Claude Code 2.1.351 writes them ("Opus 5.5 · For complex work
// and everyday tasks · $4/$20 per Mtok"); a model without a price has
// none (owner decision: no cost for a model without a price).
func TestCCModelOptionsPrice(t *testing.T) {
	ml := client.ModelList{
		Default: client.ModelRef{Provider: "p", Model: "opus"},
		Models: []client.Model{
			{Provider: "p", Model: "opus", Description: "Opus 5.5 · For complex work and everyday tasks", Priced: true,
				Pricing: &client.ModelPricing{InputPerMTok: 4, OutputPerMTok: 20}},
			{Provider: "p", Model: "haiku", Description: "Haiku 5.5 · Fastest for quick answers", Priced: true,
				Pricing: &client.ModelPricing{InputPerMTok: 0.1, OutputPerMTok: 0.5}},
			{Provider: "p", Model: "local", Description: "Local · No price"},
		},
	}
	var got []string
	for _, o := range ccModelOptions(ml) {
		got = append(got, o.(map[string]any)["description"].(string))
	}
	want := []string{
		"Use the default model (currently Opus 5.5) · $4/$20 per Mtok",
		"Opus 5.5 · For complex work and everyday tasks · $4/$20 per Mtok",
		"Haiku 5.5 · Fastest for quick answers · $0.10/$0.50 per Mtok",
		"Local · No price",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("descriptions:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The built-in commands and agents whose initialize texts are Claude
// Code 2.1.351's own (golden sdk_control), with the owner's wording
// (the product reads sxh).
func TestCCInitTexts(t *testing.T) {
	if got := ccBuiltinTexts["model"]; got.description != "Set the AI model for sxh" || got.argumentHint == nil || *got.argumentHint != "<model>" {
		t.Errorf("model: %+v", got)
	}
	if got := ccBuiltinTexts["goal"]; got.description != "Set a goal — keep working until the condition is met" || got.argumentHint == nil || *got.argumentHint != "" {
		t.Errorf("goal: %+v", got)
	}
	if got := ccAgentTexts["Explore"]; got.model != "inherit" || !strings.HasPrefix(got.description, "Fast read-only search agent for locating code.") {
		t.Errorf("Explore: %+v", got)
	}
	if got := ccAgentTexts["Plan"]; got.model != "inherit" || got.description != "" {
		t.Errorf("Plan: %+v", got)
	}
}

// overtakenLink is a busy machine in another way: the stored event of a
// message taken in mid-turn reaches the run only after the announcement
// of the model request that carries it, and after the first live events
// of that request's response (the daemon's live events are not ordered
// against its stored ones).
type overtakenLink struct {
	daemonlink.Link
	overtook atomic.Int32 // live events that passed a kept stored event
}

func (l *overtakenLink) Stream(ctx context.Context, sid string, cursor int64, out daemonlink.Sender) error {
	// Each stream has its own reader: what one keeps back is its own.
	var (
		kept    []state.Event // the stored events from the delivery on
		live    int           // live events passed while they were kept
		holding bool
	)
	return l.Link.Stream(ctx, sid, cursor, daemonlink.SenderFunc(func(m tea.Msg) {
		ev, ok := m.(daemonlink.EventsMsg)
		if !ok {
			out.Send(m)
			return
		}
		for _, e := range ev.Events {
			one := ev
			one.Events = []state.Event{e}
			switch {
			case e.Type == "turn.queued_delivered" && live == 0:
				holding = true
				kept = append(kept, e)
			case holding && e.Sequence > 0:
				kept = append(kept, e)
			case holding:
				// A live event overtakes: the announcement, then two
				// more before the stored ones are let through.
				out.Send(one)
				l.overtook.Add(1)
				if live++; live >= 3 {
					holding = false
					for _, k := range kept {
						one.Events = []state.Event{k}
						out.Send(one)
					}
					kept = nil
				}
			default:
				out.Send(one)
			}
		}
	}))
}

// OWN-122 (sdk/foldint under load, system/status#2): the announcement of
// a model request that reaches the run before the stored event of the
// message the request takes is written once, after that message's
// started line, and names both messages; the response's stream events
// that overtook the stored event too come after it.
func TestSDKRequestingWaitsForTheTakenMessage(t *testing.T) {
	var link *overtakenLink
	h, done, fk, queued, closeIn := foldSDKLink(t, func(_ *sdkHost, l daemonlink.Link) daemonlink.Link {
		link = &overtakenLink{Link: l}
		return link
	})
	foldSteps(fk, fake.TextStep{Chunks: []string{"both ", "done"}})
	ctx := context.Background()
	h.send(foldUser("start the work", foldU1, nil))
	h.wait(lifecycleOf(foldU1, "started"))
	if err := fk.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	h.send(foldUser("second thought", foldU2, nil))
	h.wait(lifecycleOf(foldU2, "queued"))
	foldWait(t, "the daemon's queue to hold the message", func() bool { return queued() == 1 })
	fk.Release("g1")
	res := h.wait(isType("result", ""))
	if res["subtype"] != "success" || uuidsOf(res) != "6666,7777" {
		t.Errorf("result: %v", res)
	}
	closeIn()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d", code)
	}
	if n := link.overtook.Load(); n < 3 {
		t.Fatalf("the link let %d live events overtake the stored one, want 3: the test did not test", n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var order []string
	for _, m := range h.lines {
		switch {
		case m["type"] == "system" && m["status"] == "requesting":
			order = append(order, "requesting "+uuidsOf(m))
		case m["type"] == "command_lifecycle" && m["state"] == "started":
			order = append(order, "started")
		case m["type"] == "stream_event":
			if len(order) == 0 || order[len(order)-1] != "stream" {
				order = append(order, "stream")
			}
		}
	}
	want := "started|requesting 6666|started|requesting 6666,7777|stream"
	if got := strings.Join(order, "|"); got != want {
		t.Errorf("lines:\n got %s\nwant %s", got, want)
	}
}

// endedLink is a busy machine for a turn the daemon starts by itself:
// the run follows it only when it has ended (its second attach waits
// for that), so the snapshot shows the turn complete before any of its
// events was read.
type endedLink struct {
	daemonlink.Link
	attaches atomic.Int32
}

func (l *endedLink) Attach(ctx context.Context, sid string, role daemonlink.Role) (state.Snapshot, error) {
	snap, err := l.Link.Attach(ctx, sid, role)
	if l.attaches.Add(1) != 2 {
		return snap, err
	}
	for deadline := time.Now().Add(20 * time.Second); err == nil && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		ended := 0
		for _, t := range snap.Turns {
			if t.Status == state.TurnCompleted {
				ended++
			}
		}
		if ended >= 2 {
			return snap, nil
		}
		snap, err = l.Link.Attach(ctx, sid, role)
	}
	return snap, errors.Join(err, errors.New("the scheduled turn never ended"))
}

// OWN-122 (sdk/cron under load): the result of a scheduled fire's turn
// that ended before the run followed it is written from the turn's
// events, as any other: its assistant line first, its stop_reason and
// its times.
func TestSDKScheduledTurnEndedBeforeItIsFollowed(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	pr, pw := io.Pipe()
	h := &sdkHost{t: t, in: pw}
	r := headlessRun{link: &endedLink{Link: link}, caps: caps, sid: sid, out: &lockedWriter{w: h}, errw: io.Discard, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid), verbose: true, partial: true}
	r.sdk = newSDKCtl(r, false, false, nil)
	done := make(chan int, 1)
	go func() { done <- r.runStream(context.Background(), pr, "", false, make(chan os.Signal)) }()
	use := providers.Usage{InputTokens: 3, OutputTokens: 2} // a provider that reports usage: usage.recorded carries the stop reason
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"first answer"}, Usage: use}, fake.TextStep{Chunks: []string{"tick answer"}, Usage: use})
	h.send(foldUser("start", foldU1, nil))
	if res := h.wait(isType("result", "")); res["result"] != "first answer" {
		t.Fatalf("the first result: %v", res)
	}
	h.wait(lifecycleOf(foldU1, "completed"))
	if _, err := d.App.EnqueueInput(context.Background(), sid, "tick", "schedule", nil); err != nil {
		t.Fatal(err)
	}
	a := h.wait(isType("assistant", ""))
	res := h.wait(isType("result", ""))
	if res["result"] != "tick answer" || res["stop_reason"] != "end_turn" {
		t.Errorf("the scheduled turn's result: result %v, stop_reason %v", res["result"], res["stop_reason"])
	}
	for _, k := range []string{"ttft_ms", "ttft_stream_ms", "time_to_request_ms", "first_content_frame_ms"} {
		if _, ok := res[k].(float64); !ok {
			t.Errorf("the scheduled turn's result has no %s: %v", k, res[k])
		}
	}
	if a["message"] == nil {
		t.Errorf("the assistant line: %v", a)
	}
	_ = pw.Close()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d", code)
	}
}

// queuedWatch looks at the run's queue when a message's queued line is
// written.
type queuedWatch struct {
	w     io.Writer
	ctl   func() *sdkCtl
	inQ   atomic.Int32 // messages in the queue at that moment
	lines atomic.Int32
}

func (q *queuedWatch) Write(p []byte) (int, error) {
	if c := q.ctl(); c != nil && bytes.Contains(p, []byte(`"state":"queued"`)) {
		c.mu.Lock()
		q.inQ.Add(int32(len(c.queue)))
		c.mu.Unlock()
		q.lines.Add(1)
	}
	return q.w.Write(p)
}

// OWN-122 (sdk/rewind): a message's queued line is written before the
// turn loop can take the message, so its started line never comes
// first.
func TestSDKQueuedLineBeforeTheMessageCanBeTaken(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	pr, pw := io.Pipe()
	h := &sdkHost{t: t, in: pw}
	var ctl atomic.Pointer[sdkCtl]
	watch := &queuedWatch{w: h, ctl: ctl.Load}
	r := headlessRun{link: link, caps: caps, sid: sid, out: &lockedWriter{w: watch}, errw: io.Discard, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid), verbose: true}
	r.sdk = newSDKCtl(r, false, false, nil)
	ctl.Store(r.sdk)
	done := make(chan int, 1)
	go func() { done <- r.runStream(context.Background(), pr, "", false, make(chan os.Signal)) }()
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"answer"}})
	h.send(foldUser("start", foldU1, nil))
	h.wait(isType("result", ""))
	_ = pw.Close()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d", code)
	}
	if watch.lines.Load() != 1 || watch.inQ.Load() != 0 {
		t.Errorf("queued lines %d, messages already in the queue when it was written %d (want 1 and 0)", watch.lines.Load(), watch.inQ.Load())
	}
}
