package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// CONF-150: --resume-session-at keeps the conversation through the
// turn of a message, --resume-drops-turn takes that turn back,
// --rewind-files restores the files of a turn and exits, and
// --reply-on-resume answers a last user message left without reply.
func TestResumeAtOptions(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "resumeat", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	info, err := link.CreateSession(ctx, "ra", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}}, fake.TextStep{Chunks: []string{"three"}})
	var turns []string
	for _, p := range []string{"first", "second", "third"} {
		r := headlessRun{link: link, sid: info.ID, out: &bytes.Buffer{}, errw: &bytes.Buffer{}}
		if code := r.run(ctx, p, make(chan os.Signal)); code != exitOK {
			t.Fatalf("turn %s: exit %d", p, code)
		}
	}
	items := func() []string {
		var out struct {
			Items []struct {
				Type   string `json:"type"`
				TurnID string `json:"turn_id"`
			} `json:"items"`
		}
		if err := link.Call(ctx, "conversation.list", map[string]any{"session_id": info.ID, "after_seq": 0}, &out); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, it := range out.Items {
			if it.Type == "user_message" {
				ids = append(ids, it.TurnID)
			}
		}
		return ids
	}
	turns = items()
	if len(turns) != 3 {
		t.Fatalf("turns %v", turns)
	}
	o := &options{resume: optValue{set: true, val: info.ID}}
	o.resumeAt = turns[1]
	var out, errw bytes.Buffer
	if code, done := applyResumeAt(ctx, link, daemonlink.Capabilities{}, info.ID, o, &out, &errw); code != 0 || done {
		t.Fatalf("resume-session-at: %d %v %s", code, done, errw.String())
	}
	if got := items(); len(got) != 2 {
		t.Fatalf("after --resume-session-at: %v", got)
	}
	o.resumeAt, o.resumeDrops = "", turns[1]
	if code, _ := applyResumeAt(ctx, link, daemonlink.Capabilities{}, info.ID, o, &out, &errw); code != 0 {
		t.Fatalf("resume-drops-turn: %s", errw.String())
	}
	if got := items(); len(got) != 1 {
		t.Fatalf("after --resume-drops-turn: %v", got)
	}
	o.resumeDrops, o.rewindFiles = "", turns[0]
	if code, done := applyResumeAt(ctx, link, daemonlink.Capabilities{}, info.ID, o, &out, &errw); code != 0 || !done || !strings.Contains(out.String(), "Files rewound") {
		t.Fatalf("rewind-files: %d %v %q %q", code, done, out.String(), errw.String())
	}
	if replyPrompt(ctx, link, info.ID) != "" {
		t.Fatal("an answered session needs no reply")
	}
	// A turn that failed before any answer: --reply-on-resume takes the
	// message back and returns it for a new submit.
	d.Fake().SetSteps(fake.ErrorStep{Err: errors.New("provider down")})
	r := headlessRun{link: link, sid: info.ID, out: &bytes.Buffer{}, errw: &bytes.Buffer{}}
	_ = r.run(ctx, "unanswered", make(chan os.Signal))
	if p := replyPrompt(ctx, link, info.ID); p != "unanswered" {
		t.Fatalf("reply prompt %q", p)
	}
	if got := items(); len(got) != 1 {
		t.Fatalf("after --reply-on-resume: %v", got)
	}
	if msg := resumeOptionsError(&options{launchFlags: launchFlags{rewindFiles: "x"}}); msg != "Error: --rewind-files requires --resume" {
		t.Fatalf("msg %q", msg)
	}
}

// CONF-150: with feature rewind_to_item, --resume-session-at keeps the
// conversation through the named message, inside its turn: a tool call
// keeps its result, what follows is hidden.
func TestResumeAtMessage(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "resumeatmsg", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	caps, err := link.Capabilities(ctx)
	if err != nil || !caps.Features["rewind_to_item"] {
		t.Fatalf("feature rewind_to_item: %v", err)
	}
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte("hello"), 0o644)
	info, err := link.CreateSession(ctx, "ram", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"` + filepath.Join(ws, "a.txt") + `"}`)},
		fake.TextStep{Chunks: []string{"it says hello"}},
	)
	r := headlessRun{link: link, sid: info.ID, out: &bytes.Buffer{}, errw: &bytes.Buffer{}}
	if code := r.run(ctx, "read it", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, r.errw)
	}
	type item struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	list := func() []item {
		var out struct {
			Items []item `json:"items"`
		}
		if err := link.Call(ctx, "conversation.list", map[string]any{"session_id": info.ID, "after_seq": 0}, &out); err != nil {
			t.Fatal(err)
		}
		return out.Items
	}
	before := list()
	call := ""
	for _, it := range before {
		if it.Type == "tool_call" {
			call = it.ID
		}
	}
	if call == "" || before[len(before)-1].Type != "assistant_message" {
		t.Fatalf("items: %+v", before)
	}
	o := &options{resume: optValue{set: true, val: info.ID}}
	o.resumeAt = call
	var out, errw bytes.Buffer
	if code, done := applyResumeAt(ctx, link, caps, info.ID, o, &out, &errw); code != 0 || done {
		t.Fatalf("resume-session-at: %d %v %s", code, done, errw.String())
	}
	after := list()
	if len(after) != len(before)-1 || after[len(after)-1].Type != "tool_result" {
		t.Fatalf("after --resume-session-at <tool call>: %+v", after)
	}
}
