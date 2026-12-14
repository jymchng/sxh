package server_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Local command records (feature local_commands, Claude Code 2.1.336): a
// slash command that ran in the client and its output are kept in the
// conversation as a local_command item, seen by the model on the next
// turn as Claude Code sends them, and deferred while a turn runs.

const wantLocalRecord = "<command-name>/export</command-name>\n" +
	"            <command-message>export</command-message>\n" +
	"            <command-args>notes</command-args>"

func TestRecordLocalCommandItemModelContextAndAuthorization(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	// Records that open the conversation are not sent (Claude Code
	// 2.1.339): these follow a first prompt.
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	col := collect(t, c, sid)

	caps, err := c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !hasString(caps.Features, "local_commands") || !hasString(caps.Methods, "session.record_local_command") {
		t.Fatalf("capabilities lack local_commands: %v", caps.Features)
	}

	r1, err := c.SessionRecordLocalCommand(ctx, sid, "/export", "notes", "stdout", "Conversation exported to /tmp/notes.txt", "")
	if err != nil || r1.ItemID == "" || r1.Deferred {
		t.Fatalf("record: %v %+v", err, r1)
	}
	r2, err := c.SessionRecordLocalCommand(ctx, sid, "export", "notes", "stdout",
		"Couldn't export conversation: the file already exists · run /export to overwrite it", "k1")
	if err != nil {
		t.Fatal(err)
	}
	// Idempotent retry: the same key records once.
	r3, err := c.SessionRecordLocalCommand(ctx, sid, "export", "notes", "stdout", "again", "k1")
	if err != nil || r3.ItemID != r2.ItemID {
		t.Fatalf("idempotent retry: %v %+v %+v", err, r2, r3)
	}
	waitFor(t, "message.created", func() bool {
		for _, p := range col.of("message.created") {
			if p["item_id"] == r2.ItemID && p["type"] == "local_command" {
				return true
			}
		}
		return false
	})
	recs := itemsOfType(listItems(t, c, sid), "local_command")
	if len(recs) != 2 || recs[0].ID != r1.ItemID || recs[1].ID != r2.ItemID || recs[0].TurnID != "" {
		t.Fatalf("local_command items: %+v", recs)
	}
	var content map[string]any
	_ = json.Unmarshal(recs[0].Content, &content)
	if content["command"] != "export" || content["args"] != "notes" || content["stdout"] != "Conversation exported to /tmp/notes.txt" {
		t.Fatalf("item content: %s", recs[0].Content)
	}
	if _, ok := content["stderr"]; ok {
		t.Fatalf("stderr set: %s", recs[0].Content)
	}

	// The next turn sees both records, each as one user message of three
	// text blocks: the caveat, the command, the output.
	submitAndWait(t, d, c, sid, "what happened?", "COMPLETED")
	req := withoutUserContext(lastRequest(t, d))
	var recMsgs []providers.Message
	for _, m := range req.Messages {
		if m.Role == providers.RoleUser && len(m.Blocks) == 3 {
			if tb, ok := m.Blocks[1].(providers.TextBlock); ok && strings.HasPrefix(tb.Text, "<command-name>") {
				recMsgs = append(recMsgs, m)
			}
		}
	}
	if len(recMsgs) != 2 {
		t.Fatalf("record messages: %d\n%s", len(recMsgs), strings.Join(userTexts(req), "\n"))
	}
	text := func(m providers.Message, i int) string { return m.Blocks[i].(providers.TextBlock).Text }
	if !strings.HasPrefix(text(recMsgs[0], 0), "<local-command-caveat>The command below was run directly in sxh,") ||
		text(recMsgs[0], 1) != wantLocalRecord ||
		text(recMsgs[0], 2) != "<local-command-stdout>Conversation exported to /tmp/notes.txt</local-command-stdout>" ||
		text(recMsgs[1], 2) != "<local-command-stdout>Couldn't export conversation: the file already exists · run /export to overwrite it</local-command-stdout>" {
		t.Fatalf("record texts: %+v", recMsgs)
	}

	// stderr, empty output, escaping.
	if _, err := c.SessionRecordLocalCommand(ctx, sid, "x", "<command-args>", "stderr", "", ""); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "and now?", "COMPLETED")
	texts := strings.Join(userTexts(lastRequest(t, d)), "\n")
	for _, want := range []string{"<command-args>&lt;command-args></command-args>", "<local-command-stderr>(no content)</local-command-stderr>"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("history lacks %q:\n%s", want, texts)
		}
	}

	// Validation.
	for _, bad := range []map[string]any{
		{"session_id": sid, "command": "", "stdout": "x"},
		{"session_id": sid, "command": "export notes", "stdout": "x"},
		{"session_id": sid, "command": "export"},
		{"session_id": sid, "command": "export", "stdout": "a", "stderr": "b"},
	} {
		err := c.Do(ctx, "session.record_local_command", bad, nil)
		wantCode(t, err, -32602, "invalid record")
	}

	// Authorization: observers and unattached clients cannot record.
	obs := d.Client(t)
	attach(t, obs, sid, "observer")
	_, err = obs.SessionRecordLocalCommand(ctx, sid, "export", "", "stdout", "x", "")
	wantCode(t, err, -32004, "observer record")
	_, err = d.Client(t).SessionRecordLocalCommand(ctx, sid, "export", "", "stdout", "x", "")
	wantCode(t, err, -32000, "unattached record")
}

func TestRecordLocalCommandWhileTurnActiveIsDeferredToTurnEnd(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	// Records that open the conversation are not sent (Claude Code
	// 2.1.339): these follow a first prompt.
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	turnID := heldTurn(t, d, c, sid)

	res, err := c.SessionRecordLocalCommand(ctx, sid, "export", "notes", "stdout", "Conversation exported to /tmp/notes.txt", "")
	if err != nil || !res.Deferred {
		t.Fatalf("record during a turn: %v %+v", err, res)
	}
	if n := len(itemsOfType(listItems(t, c, sid), "local_command")); n != 0 {
		t.Fatalf("the item must not land mid-turn (%d items)", n)
	}
	if ev := replay(t, c, sid, "local_command.deferred"); len(ev) != 1 || ev[0].Payload["turn_id"] != turnID || ev[0].Payload["item_id"] != res.ItemID {
		t.Fatalf("local_command.deferred: %+v", ev)
	}
	d.Fake().Release("g")
	waitTurn(t, d, sid, turnID, "COMPLETED")
	waitFor(t, "the deferred item", func() bool { return len(itemsOfType(listItems(t, c, sid), "local_command")) == 1 })

	d.Fake().SetScript(nil)
	submitAndWait(t, d, c, sid, "next", "COMPLETED")
	texts := strings.Join(userTexts(lastRequest(t, d)), "\n")
	if strings.Count(texts, wantLocalRecord) != 1 {
		t.Fatalf("history: %s", texts)
	}
}

// Display "system" (feature local_command_display): Claude Code's
// onDone({display: "system"}) keeps the command and its output as system
// local_command messages, which reach the model without the caveat.
func TestRecordLocalCommandSystemDisplay(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	// Records that open the conversation are not sent (Claude Code
	// 2.1.339): these follow a first prompt.
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	caps, err := c.Capabilities(ctx)
	if err != nil || !hasString(caps.Features, "local_command_display") {
		t.Fatalf("capabilities lack local_command_display: %v %v", err, caps.Features)
	}
	var r struct {
		ItemID string `json:"item_id"`
	}
	if err := c.Do(ctx, "session.record_local_command", map[string]any{
		"session_id": sid, "command": "model", "stdout": "Kept model as gpt-6-luna", "display": "system",
	}, &r); err != nil || r.ItemID == "" {
		t.Fatalf("record: %v %+v", err, r)
	}
	if err := c.Do(ctx, "session.record_local_command", map[string]any{
		"session_id": sid, "command": "theme", "stdout": "Theme set to dark", "display": "user",
	}, nil); err != nil {
		t.Fatal(err)
	}
	err = c.Do(ctx, "session.record_local_command", map[string]any{
		"session_id": sid, "command": "model", "stdout": "x", "display": "skip",
	}, nil)
	wantCode(t, err, -32602, "bad display")

	waitFor(t, "both items", func() bool { return len(itemsOfType(listItems(t, c, sid), "local_command")) == 2 })
	recs := itemsOfType(listItems(t, c, sid), "local_command")
	var content map[string]any
	_ = json.Unmarshal(recs[0].Content, &content)
	if content["display"] != "system" {
		t.Fatalf("item content: %s", recs[0].Content)
	}
	var content2 map[string]any
	_ = json.Unmarshal(recs[1].Content, &content2)
	if _, ok := content2["display"]; ok {
		t.Fatalf("user record keeps display: %s", recs[1].Content)
	}

	submitAndWait(t, d, c, sid, "go on", "COMPLETED")
	var sys, user *providers.Message
	req := withoutUserContext(lastRequest(t, d))
	for i, m := range req.Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && strings.HasPrefix(tb.Text, "<command-name>/model<") {
				sys = &req.Messages[i]
			}
			if tb, ok := b.(providers.TextBlock); ok && strings.HasPrefix(tb.Text, "<command-name>/theme<") {
				user = &req.Messages[i]
			}
		}
	}
	if sys == nil || user == nil {
		t.Fatalf("records missing:\n%s", strings.Join(userTexts(req), "\n"))
	}
	if len(sys.Blocks) != 2 || sys.Blocks[1].(providers.TextBlock).Text != "<local-command-stdout>Kept model as gpt-6-luna</local-command-stdout>" {
		t.Fatalf("system record: %+v", sys.Blocks)
	}
	if len(user.Blocks) != 3 || !strings.HasPrefix(user.Blocks[0].(providers.TextBlock).Text, "<local-command-caveat>") {
		t.Fatalf("user record: %+v", user.Blocks)
	}
}

// Display "displayOnly" (feature local_command_display_only): Claude
// Code's /context output is shown only; the model reads the meta text.
func TestRecordLocalCommandDisplayOnly(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	// Records that open the conversation are not sent (Claude Code
	// 2.1.339): these follow a first prompt.
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	caps, err := c.Capabilities(ctx)
	if err != nil || !hasString(caps.Features, "local_command_display_only") {
		t.Fatalf("capabilities lack local_command_display_only: %v %v", err, caps.Features)
	}
	if err := c.Do(ctx, "session.record_local_command", map[string]any{
		"session_id": sid, "command": "context", "stdout": "GRID", "display": "displayOnly",
		"meta": "## Context Usage\n\n**Tokens:** 1k / 200k (1%)",
	}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the item", func() bool { return len(itemsOfType(listItems(t, c, sid), "local_command")) == 1 })
	var content map[string]any
	_ = json.Unmarshal(itemsOfType(listItems(t, c, sid), "local_command")[0].Content, &content)
	if content["display"] != "displayOnly" || content["stdout"] != "GRID" {
		t.Fatalf("item content: %v", content)
	}
	submitAndWait(t, d, c, sid, "go on", "COMPLETED")
	all := strings.Join(userTexts(withoutUserContext(lastRequest(t, d))), "\n")
	if !strings.Contains(all, "## Context Usage") || strings.Contains(all, "GRID") || strings.Contains(all, "<command-name>/context") {
		t.Fatalf("model texts:\n%s", all)
	}
}

func hasString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// withoutUserContext drops the user context blocks (Claude Code's
// <system-reminder> blocks) from the start of the first user message.
func withoutUserContext(req providers.Request) providers.Request {
	msgs := append([]providers.Message(nil), req.Messages...)
	for i, m := range msgs {
		if m.Role != providers.RoleUser {
			continue
		}
		k := 0
		for k < len(m.Blocks)-1 {
			tb, ok := m.Blocks[k].(providers.TextBlock)
			if !ok || !strings.HasPrefix(tb.Text, "<system-reminder>") {
				break
			}
			k++
		}
		m.Blocks = m.Blocks[k:]
		msgs[i] = m
		break
	}
	req.Messages = msgs
	return req
}

// local_command_meta: texts for the model only follow the record (Claude
// Code's onDone metaMessages; /cd).
func TestRecordLocalCommandMeta(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	// Records that open the conversation are not sent (Claude Code
	// 2.1.339): these follow a first prompt.
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	caps, err := c.Capabilities(ctx)
	if err != nil || !hasString(caps.Features, "local_command_meta") {
		t.Fatalf("capabilities lack local_command_meta: %v %v", err, caps.Features)
	}
	meta := "The session's working directory has changed to /srv (via /cd)."
	if err := c.Do(ctx, "session.record_local_command", map[string]any{
		"session_id": sid, "command": "cd", "args": "/srv", "stdout": "Moved to /srv", "display": "system", "meta": []string{meta, "  "},
	}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the item", func() bool { return len(itemsOfType(listItems(t, c, sid), "local_command")) == 1 })
	submitAndWait(t, d, c, sid, "go on", "COMPLETED")
	req := withoutUserContext(lastRequest(t, d))
	for _, m := range req.Messages {
		if tb, ok := m.Blocks[0].(providers.TextBlock); ok && strings.HasPrefix(tb.Text, "<command-name>/cd<") {
			if len(m.Blocks) != 3 || m.Blocks[2].(providers.TextBlock).Text != "<system-reminder>\n"+meta+"\n</system-reminder>" {
				t.Fatalf("blocks: %+v", m.Blocks)
			}
			return
		}
	}
	t.Fatalf("record missing:\n%s", strings.Join(userTexts(req), "\n"))
}
