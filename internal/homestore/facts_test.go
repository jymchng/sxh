package homestore_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// sortedHash is the SHA-256 of v as JSON with sorted keys, the hash of
// Claude Code's request records.
func sortedHash(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil { // maps are written with sorted keys
		t.Fatal(err)
	}
	sum := sha256.Sum256(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

// waitTurn waits for a turn to end.
func (e *env) waitTurn(t *testing.T, id string) {
	t.Helper()
	eventually(t, "turn "+id+" ends", func() bool {
		got, err := e.d.App.TurnGet(context.Background(), e.sid, id)
		return err == nil && got.Status.Terminal()
	})
}

// STORE-05: the rows of a transcript that are no conversation items, as
// Claude Code 2.1.339 writes them: the mode rows at the head, a
// file-history-snapshot before each prompt, the instructions attachment,
// tools-used and file-history-delta rows, queue-operation rows of a
// prompt queued behind a turn, the session's facts again after each
// turn, cost-state, and the compact_boundary row of a compaction.
func TestTranscriptFactRows(t *testing.T) {
	e := setup(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
	})
	if err := os.WriteFile(filepath.Join(e.ws, "CLAUDE.md"), []byte("Answer briefly.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, "f.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A rule for text files: it loads when one is touched.
	if err := os.MkdirAll(filepath.Join(e.ws, ".sxh", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".sxh", "rules", "txt.md"), []byte("---\npaths: \"*.txt\"\n---\ntext rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	usage := providers.Usage{InputTokens: 120, OutputTokens: 30}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"f.txt"}`), Usage: usage},
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: json.RawMessage(`{"file_path":"f.txt","content":"v2\n"}`), Usage: usage},
		fake.ToolCallStep{CallID: "n1", Tool: "Write", Args: json.RawMessage(`{"file_path":"new.txt","content":"new\n"}`), Usage: usage},
		fake.ToolCallStep{CallID: "s1", Tool: "Bash", Args: json.RawMessage(`{"command":"sleep 2"}`), Usage: usage},
		fake.TextStep{Chunks: []string{"first done"}, Usage: usage},
		fake.TextStep{Chunks: []string{"second done"}, Usage: usage},
	)
	first, err := e.c.TurnSubmitWith(ctx(t), e.sid, "rewrite f.txt", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// A prompt sent while the command runs waits behind the turn.
	eventually(t, "the command runs", func() bool {
		items, err := e.d.App.ConversationList(context.Background(), e.sid, 0, 200)
		if err != nil {
			return false
		}
		for _, it := range items {
			if strings.Contains(string(it.Content), `"s1"`) {
				return true
			}
		}
		return false
	})
	second, err := e.c.TurnSubmitWith(ctx(t), e.sid, "and then?", client.SubmitOptions{Queue: true, Delivery: "turn_end"})
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(t, first.ID)
	e.waitTurn(t, second.ID)
	path := filepath.Join(e.d.Dir, "projects", sxhhome.ProjectSlug(e.ws), e.sid+".jsonl")
	// The facts follow the end of a turn (an event listener writes them).
	// The session can be idle for a moment between the two turns, so the
	// same tail may follow the first turn: the second turn's
	// turn_duration row says its end was written too.
	var observed string
	ok := waitFor(20*time.Second, func() bool {
		b, _ := os.ReadFile(path)
		dur := strings.Contains(string(b), `"turnId":"`+second.ID+`","itemType":"turn_duration"`)
		tail := factTail(t, path)
		observed = fmt.Sprintf("second turn_duration row: %v, fact tail: %q", dur, tail)
		// cost-state is written only when the figures changed: when the
		// first turn's facts were written late, its row already counts
		// the second turn, and the second turn's facts have none.
		return dur && (tail == "last-prompt,mode,permission-mode,cost-state" ||
			tail == "last-prompt,mode,permission-mode" && lastCostInput(t, path) == 720)
	})
	costLast := strings.HasSuffix(factTail(t, path), ",cost-state")
	if !ok {
		if tr, err := e.d.App.TurnGet(context.Background(), e.sid, second.ID); err == nil {
			observed += fmt.Sprintf("; second turn %s %q", tr.Status, tr.Error)
		}
		b, _ := os.ReadFile(path)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		t.Fatalf("never: the facts after the second turn (%s); last rows:\n%s", observed, strings.Join(lines[max(0, len(lines)-8):], "\n"))
	}
	if _, err := e.d.App.SessionUpdate(ctx(t), e.sid, "Release work", nil); err != nil {
		t.Fatal(err)
	}
	e.status(t)
	rows := readRows(t, path)
	if len(rows) < 3 || rows[0]["type"] != "mode" || rows[0]["mode"] != "normal" ||
		rows[1]["type"] != "permission-mode" || rows[1]["permissionMode"] != "default" {
		t.Fatalf("head rows: %v", rows[:min(3, len(rows))])
	}
	if rows[2]["type"] != "file-history-snapshot" || rows[3]["type"] != "user" || rows[2]["messageId"] != rows[3]["uuid"] ||
		rows[2]["isSnapshotUpdate"] != false {
		t.Fatalf("snapshot row before the prompt: %v then %v", rows[2], rows[3]["type"])
	}
	prompt := rows[3]["uuid"]

	var tools [][]any
	var ops []string
	var instructions, costState, nested map[string]any
	var deltas []map[string]any
	var tail []string // the fact rows after the last chain row
	uses := map[string]string{}
	lastUUID := ""
	var lastPrompt map[string]any
	snapshots, durations := 0, 0
	for _, r := range rows {
		typ, _ := r["type"].(string)
		if u, _ := r["uuid"].(string); u != "" {
			lastUUID, tail = u, nil
			if r["subtype"] == "turn_duration" {
				durations++
				if n, _ := r["messageCount"].(float64); n < 2 || r["durationMs"] == nil || typ != "system" {
					t.Errorf("turn_duration row: %v", r)
				}
			}
			if msg, _ := r["message"].(map[string]any); typ == "assistant" {
				if blocks, _ := msg["content"].([]any); len(blocks) > 0 {
					if b, _ := blocks[0].(map[string]any); b["type"] == "tool_use" {
						uses[b["id"].(string)] = u
					}
				}
			}
			if att, _ := r["attachment"].(map[string]any); att["type"] == "instructions" {
				instructions = att
			} else if att["type"] == "nested_memory" {
				nested = att
			}
			continue
		}
		if !strings.HasPrefix(typ, "api-request") {
			tail = append(tail, typ)
		}
		switch typ {
		case "tools-used":
			tools = append(tools, r["tools"].([]any))
		case "queue-operation":
			op := r["operation"].(string)
			if op == "enqueue" {
				op += ":" + r["content"].(string)
			}
			ops = append(ops, op)
		case "file-history-delta":
			deltas = append(deltas, r)
		case "file-history-snapshot":
			snapshots++
		case "cost-state":
			costState = r
		case "last-prompt":
			lastPrompt = r
			if r["leafUuid"] != lastUUID {
				t.Errorf("last-prompt leafUuid = %v, want the last row %s", r["leafUuid"], lastUUID)
			}
		}
	}
	if got, _ := json.Marshal(tools); string(got) != `[["Read"],["Read","Write"],["Read","Write","Bash"]]` {
		t.Errorf("tools-used rows: %s", got)
	}
	if strings.Join(ops, ",") != "enqueue:and then?,dequeue" {
		t.Errorf("queue operations: %v", ops)
	}
	if durations != 2 {
		t.Errorf("turn_duration rows: %d, want one per turn", durations)
	}
	if snapshots != 2 {
		t.Errorf("file-history-snapshot rows: %d, want one per prompt", snapshots)
	}
	if lastPrompt == nil || lastPrompt["lastPrompt"] != "and then?" {
		t.Errorf("last-prompt: %v", lastPrompt)
	}
	// The instruction file of the workspace, with Claude Code's type.
	files, _ := instructions["files"].([]any)
	found := false
	for _, f := range files {
		fm, _ := f.(map[string]any)
		if fm["path"] == filepath.Join(e.ws, "CLAUDE.md") {
			found = fm["type"] == "Project" && fm["content"] == "Answer briefly.\n"
		}
	}
	if !found {
		t.Errorf("instructions attachment: %v", instructions)
	}
	// The rule the Read of f.txt loaded.
	rule := filepath.Join(e.ws, ".sxh", "rules", "txt.md")
	if c, _ := nested["content"].(map[string]any); nested["path"] != rule || c["type"] != "Project" || c["isRule"] != true ||
		!strings.Contains(mustJSON(c["globs"]), "*.txt") || !strings.Contains(mustJSON(c["content"]), "text rule") {
		t.Errorf("nested_memory attachment: %v", nested)
	}
	// A file kept before a call: the version file exists; a file the
	// call created has no backup.
	if len(deltas) != 2 {
		t.Fatalf("file-history-delta rows: %v", deltas)
	}
	for i, want := range []struct{ call, path string }{{"w1", "f.txt"}, {"n1", "new.txt"}} {
		d := deltas[i]
		b, _ := d["backup"].(map[string]any)
		if d["trackingPath"] != want.path || d["messageId"] != uses[want.call] || d["snapshotMessageId"] != prompt ||
			b["version"] != float64(1) || b["realParentDir"] != e.ws || b["backupTime"] == "" {
			t.Errorf("delta %d: %v (call row %s, prompt %v)", i, d, uses[want.call], prompt)
		}
		name, _ := b["backupFileName"].(string)
		if want.path == "new.txt" {
			if b["backupFileName"] != nil {
				t.Errorf("a new file has backup %v", b["backupFileName"])
			}
			continue
		}
		if got, err := os.ReadFile(filepath.Join(e.m.Layout().FileHistory(e.sid), name)); err != nil || string(got) != "v1\n" {
			t.Errorf("backup %q: %q %v", name, got, err)
		}
	}
	// The second prompt's snapshot names the version kept in the first.
	for _, r := range rows {
		if r["type"] != "file-history-snapshot" || r["messageId"] == prompt {
			continue
		}
		tracked, _ := r["snapshot"].(map[string]any)["trackedFileBackups"].(map[string]any)
		f, _ := tracked["f.txt"].(map[string]any)
		if f["version"] != float64(1) || f["backupFileName"] == nil {
			t.Errorf("second snapshot: %v", r)
		}
	}
	if costState == nil || costState["hasUnknownModelCost"] == nil || costState["startTime"] == nil {
		t.Fatalf("cost-state: %v", costState)
	}
	mu, _ := costState["modelUsage"].(map[string]any)
	if len(mu) != 1 {
		t.Fatalf("cost-state modelUsage: %v", mu)
	}
	for _, v := range mu {
		u := v.(map[string]any)
		if u["inputTokens"] != float64(720) || u["outputTokens"] != float64(180) {
			t.Errorf("cost-state usage: %v", u)
		}
	}
	// The facts after the turn, then the rename: both names.
	wantTail := "last-prompt,mode,permission-mode,cost-state,custom-title,agent-name"
	if !costLast {
		wantTail = "last-prompt,mode,permission-mode,custom-title,agent-name"
	}
	if strings.Join(tail, ",") != wantTail {
		t.Errorf("rows after the rename: %v", tail)
	}

	// After a turn the facts are written again, in Claude Code's order.
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"third done"}, Usage: usage})
	e.turn(t, "more")
	eventually(t, "the facts after the turn", func() bool {
		return factTail(t, path) == "last-prompt,custom-title,agent-name,mode,permission-mode,cost-state"
	})

	// A compaction: Claude Code's boundary row starts a new chain and
	// the summary hangs under it.
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"summary of the work"}, Usage: usage})
	tr, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(t, tr.ID)
	e.status(t)
	rows = readRows(t, path)
	var boundary, summary map[string]any
	before := ""
	for i, r := range rows {
		if r["subtype"] == "compact_boundary" {
			boundary = r
			for _, next := range rows[i+1:] {
				if next["uuid"] != nil {
					summary = next
					break
				}
			}
			break
		}
		if u, _ := r["uuid"].(string); u != "" {
			before = u
		}
	}
	if boundary == nil || summary == nil {
		t.Fatalf("no compact_boundary row and summary")
	}
	meta, _ := boundary["compactMetadata"].(map[string]any)
	if boundary["type"] != "system" || boundary["parentUuid"] != nil || boundary["logicalParentUuid"] != before ||
		boundary["content"] != "Conversation compacted" || boundary["level"] != "info" || meta["trigger"] != "manual" ||
		meta["preTokens"] == nil || meta["postTokens"] == nil {
		t.Errorf("compact_boundary: %v (row before: %s)", boundary, before)
	}
	if summary["parentUuid"] != boundary["uuid"] || summary["isCompactSummary"] != true || summary["isVisibleInTranscriptOnly"] != true ||
		summary["type"] != "user" {
		t.Errorf("summary row: %v", summary)
	}
	// No row was written twice.
	seen := map[string]bool{}
	for _, r := range rows {
		if u, _ := r["uuid"].(string); u != "" {
			if seen[u] {
				t.Fatalf("row %s written twice", u)
			}
			seen[u] = true
		}
	}
}

// STORE-05: the request records of Claude Code 2.1.339: a route row, a
// shape row per system prompt and tool set, a blob row per message, and
// an api-request row per model call that names its shape, the request
// it extends (base, keep) and the new messages (tail). The hashes are
// SHA-256 of the JSON with sorted keys; an assistant row names its
// request; the recorded system prompt is a prompt_snapshot attachment.
func TestTranscriptRequestRecords(t *testing.T) {
	e := setup(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
	})
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "sh1", Tool: "Bash", Args: json.RawMessage(`{"command":"true"}`)},
		fake.TextStep{Chunks: []string{"quiet"}},
	)
	e.turn(t, "run true")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"again"}})
	e.turn(t, "and again")
	e.status(t)
	rows := readRows(t, filepath.Join(e.d.Dir, "projects", sxhhome.ProjectSlug(e.ws), e.sid+".jsonl"))

	shapes, blobs := map[string]bool{}, map[string]map[string]any{}
	var requests []map[string]any
	var routes, snapshots int
	refs := map[string]bool{}
	firstRequestAt, firstAssistantAt := -1, -1
	for i, r := range rows {
		switch r["type"] {
		case "api-request-route":
			routes++
			if r["provider"] != "customEndpoint" || r["credential"] != "key" {
				t.Errorf("route: %v", r)
			}
		case "api-request-shape":
			hash, _ := r["shapeHash"].(string)
			if got := sortedHash(t, r["shape"]); got != hash {
				t.Errorf("shapeHash %s, the shape hashes to %s", hash, got)
			}
			shape := r["shape"].(map[string]any)
			sys, _ := shape["system"].([]any)
			tools, _ := shape["tools"].([]any)
			if len(sys) == 0 || len(tools) == 0 || r["version"] == "" || r["timestamp"] == "" {
				t.Errorf("shape: %d system blocks, %d tools", len(sys), len(tools))
			}
			shapes[hash] = true
		case "api-request-blob":
			hash, _ := r["hash"].(string)
			if got := sortedHash(t, r["message"]); got != hash {
				t.Errorf("blob hash %s, the message hashes to %s", hash, got)
			}
			if blobs[hash] != nil {
				t.Errorf("blob %s written twice", hash)
			}
			blobs[hash] = r["message"].(map[string]any)
		case "api-request":
			if firstRequestAt < 0 {
				firstRequestAt = i
			}
			requests = append(requests, r)
		case "assistant":
			if firstAssistantAt < 0 {
				firstAssistantAt = i
			}
			ref, _ := r["requestRef"].(string)
			if ref == "" {
				t.Errorf("assistant row %v has no requestRef", r["uuid"])
			}
			refs[ref] = true
		case "attachment":
			if att, _ := r["attachment"].(map[string]any); att["type"] == "prompt_snapshot" {
				snapshots++
				if sp, _ := att["systemPrompt"].([]any); len(sp) == 0 || att["contextRendering"] != "announced" {
					t.Errorf("prompt_snapshot: %v", att)
				}
			}
		}
	}
	if routes != 1 || len(shapes) != 1 || snapshots != 1 {
		t.Errorf("routes %d, shapes %d, prompt snapshots %d; want one each", routes, len(shapes), snapshots)
	}
	if len(requests) != 3 {
		t.Fatalf("api-request rows: %d, want 3", len(requests))
	}
	if firstRequestAt > firstAssistantAt {
		t.Errorf("the first request (row %d) follows its assistant row (%d)", firstRequestAt, firstAssistantAt)
	}
	// Each request rebuilds to its messages: the first `keep` of its
	// base, then the tail.
	built := map[string][]string{}
	prev := ""
	for i, r := range requests {
		id, _ := r["id"].(string)
		if !shapes[r["shapeHash"].(string)] || r["querySource"] != "repl_main_thread" || r["requestDigest"] == "" {
			t.Errorf("request %d: %v", i, r)
		}
		params, _ := r["params"].(map[string]any)
		if params["model"] == "" || params["max_tokens"] == nil {
			t.Errorf("request %d params: %v", i, params)
		}
		keep := int(r["keep"].(float64))
		var msgs []string
		if keep > 0 {
			if r["base"] != prev {
				t.Errorf("request %d: base %v, want %s", i, r["base"], prev)
			}
			msgs = append(msgs, built[prev][:keep]...)
		}
		for _, h := range r["tail"].([]any) {
			if blobs[h.(string)] == nil {
				t.Errorf("request %d names blob %v, which was not written", i, h)
			}
			msgs = append(msgs, h.(string))
		}
		built[id], prev = msgs, id
		if !refs[id] {
			t.Errorf("no assistant row names request %s", id)
		}
	}
	if int(requests[0]["keep"].(float64)) != 0 || int(requests[1]["keep"].(float64)) == 0 || int(requests[2]["keep"].(float64)) == 0 {
		t.Errorf("keep: %v %v %v", requests[0]["keep"], requests[1]["keep"], requests[2]["keep"])
	}
	// The last request ends with the last prompt; the tool result is a
	// user message with the text the model read.
	last := built[prev]
	if m := blobs[last[len(last)-1]]; m["role"] != "user" || !strings.Contains(mustJSON(m), "and again") {
		t.Errorf("last message of the last request: %v", m)
	}
	sawResult := false
	for _, m := range blobs {
		if s := mustJSON(m); strings.Contains(s, `"tool_result"`) {
			sawResult = m["role"] == "user" && strings.Contains(s, "(Bash completed with no output)")
		}
	}
	if !sawResult {
		t.Errorf("no tool result blob in the wire shape")
	}
}

// factTail is the types of the fact rows after the last row of the
// parent chain (request records left out).
// waitFor polls cond until it holds or d passes.
func waitFor(d time.Duration, cond func() bool) bool {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}

// lastCostInput is the input tokens of the last cost-state row (-1 for
// none).
func lastCostInput(t *testing.T, path string) float64 {
	t.Helper()
	in := -1.0
	for _, r := range readRows(t, path) {
		if r["type"] != "cost-state" {
			continue
		}
		mu, _ := r["modelUsage"].(map[string]any)
		in = 0
		for _, v := range mu {
			if u, ok := v.(map[string]any); ok {
				f, _ := u["inputTokens"].(float64)
				in += f
			}
		}
	}
	return in
}

func factTail(t *testing.T, path string) string {
	t.Helper()
	var tail []string
	for _, r := range readRows(t, path) {
		typ, _ := r["type"].(string)
		if r["uuid"] != nil {
			tail = nil
		} else if !strings.HasPrefix(typ, "api-request") {
			tail = append(tail, typ)
		}
	}
	return strings.Join(tail, ",")
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
