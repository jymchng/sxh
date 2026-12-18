package homestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// TOOL-87: the text of a result without output names the tool of its
// call, also when the call was written in an earlier pass (looked up in
// the database); a failed command without text reads "Exit code N".
func TestResultModelText(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE conversation_items (id TEXT, session_id TEXT, turn_id TEXT, type TEXT, content TEXT, seq INTEGER, created_at INTEGER);
		INSERT INTO conversation_items VALUES ('i1','ses_1','t1','tool_call','{"call_id":"c1","name":"Bash"}',1,0)`); err != nil {
		t.Fatal(err)
	}
	m := &Module{db: db}
	rc := rowContext{toolName: func(id string) string { return m.storedToolName(context.Background(), "ses_1", id) }}
	content := func(s string) map[string]json.RawMessage {
		var c map[string]json.RawMessage
		_ = json.Unmarshal([]byte(s), &c)
		return c
	}
	for _, tc := range []struct {
		text  string
		isErr bool
		c     string
		call  string
		want  string
	}{
		{"", false, `{}`, "c1", "(Bash completed with no output)"},
		{"", false, `{}`, "unknown", "(Tool completed with no output)"},
		{"out", false, `{}`, "c1", "out"},
		{"", true, `{"exit_code":143,"timed_out":true,"timeout_ms":1000}`, "c1", "Exit code 143\nCommand timed out after 1s"},
		{" ", true, `{}`, "c1", "Command failed with no output"},
	} {
		if got := resultModelText(tc.text, tc.isErr, content(tc.c), tc.call, rc); got != tc.want {
			t.Errorf("resultModelText(%q, %v, %s) = %q, want %q", tc.text, tc.isErr, tc.c, got, tc.want)
		}
	}
}

// TestHookRowsAsClaudeCode: hook rows are written as Claude Code's hook
// attachments and its stop_hook_summary system row.
func TestHookRowsAsClaudeCode(t *testing.T) {
	item := func(content string) *conversation.Item {
		return &conversation.Item{ID: "it1", SessionID: "ses_1", TurnID: "t1", Type: conversation.System, Content: json.RawMessage(content)}
	}
	row := rowFor(item(`{"subtype":"hook_non_blocking_error","hook_name":"PostToolUse:Bash","hook_event":"PostToolUse","command":"lint.sh",
		"tool_use_id":"c1","stderr":"Failed with non-blocking status code: boom","stdout":"","exit_code":1,"text":"x"}`), nil, rowContext{})
	if row.Type != "attachment" || row.Attachment["type"] != "hook_non_blocking_error" || row.Attachment["hookName"] != "PostToolUse:Bash" ||
		row.Attachment["toolUseID"] != "c1" || row.Attachment["exitCode"] != 1 || row.Attachment["command"] != "lint.sh" {
		t.Fatalf("attachment row = %+v", row)
	}
	row = rowFor(item(`{"subtype":"stop_hook_summary","hook_count":2,"hook_infos":[{"command":"a.sh","duration_ms":12},{"command":"b.sh","duration_ms":3}],
		"hook_errors":["[a.sh]: no"],"prevented_continuation":false,"stop_reason":"","has_output":true,"total_duration_ms":15,"text":"Ran 2 stop hooks"}`), nil, rowContext{})
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	infos, _ := got["hookInfos"].([]any)
	if got["type"] != "system" || got["subtype"] != "stop_hook_summary" || got["level"] != "suggestion" || got["hookCount"] != float64(2) ||
		len(infos) != 2 || infos[0].(map[string]any)["command"] != "a.sh" || infos[0].(map[string]any)["durationMs"] != float64(12) ||
		got["preventedContinuation"] != false || got["hasOutput"] != true || got["toolUseID"] != "hook-it1" {
		t.Fatalf("summary row = %s", raw)
	}
	// Another system item stays an informational row without the summary fields.
	raw, _ = json.Marshal(rowFor(item(`{"text":"note"}`), nil, rowContext{}))
	if s := string(raw); !strings.Contains(s, `"subtype":"informational"`) || strings.Contains(s, "hookCount") {
		t.Fatalf("plain system row = %s", s)
	}
}

// The rows of a skill's turn are Claude Code 2.1.339's (captured): the
// command row holds the command tags, the skill's instructions are a
// hidden companion row, and the assistant rows name the skill.
func TestSkillRowsAsClaudeCode(t *testing.T) {
	mk := func(typ conversation.ItemType, content string) *conversation.Item {
		return &conversation.Item{ID: "i1", TurnID: "t1", Type: typ, Content: json.RawMessage(content)}
	}
	rc := rowContext{skillOf: func(turnID string) string {
		if turnID == "t1" {
			return "dis"
		}
		return ""
	}}
	raw, _ := json.Marshal(rowFor(mk(conversation.UserMessage, `{"text":"/dis now","slash_command":{"name":"dis","args":"now"}}`), nil, rc))
	for _, want := range []string{`"content":"\u003ccommand-message\u003edis\u003c/command-message\u003e\n\u003ccommand-name\u003e/dis\u003c/command-name\u003e\n\u003ccommand-args\u003enow\u003c/command-args\u003e"`, `"rowSource":"local"`, `"text":"/dis now"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("command row lacks %s:\n%s", want, raw)
		}
	}
	raw, _ = json.Marshal(rowFor(mk(conversation.Context, `{"text":"Base directory for this skill: /x\n\nbody","source":"command"}`), nil, rc))
	for _, want := range []string{`"type":"user"`, `"isMeta":true`, `"turnCompanion":true`, `"rowSource":"local"`, `"content":[{"text":"Base directory for this skill: /x\n\nbody","type":"text"}]`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("companion row lacks %s:\n%s", want, raw)
		}
	}
	raw, _ = json.Marshal(rowFor(mk(conversation.AssistantMessage, `{"text":"ok"}`), nil, rc))
	if !strings.Contains(string(raw), `"attributionSkill":"dis"`) {
		t.Fatalf("assistant row: %s", raw)
	}
	// Another context item stays an attachment.
	raw, _ = json.Marshal(rowFor(mk(conversation.Context, `{"text":"x","source":"hook"}`), nil, rc))
	if !strings.Contains(string(raw), `"type":"attachment"`) || strings.Contains(string(raw), "turnCompanion") {
		t.Fatalf("context row: %s", raw)
	}
}

// A pass that found a session's file adds to it only while it exists: a
// file removed meanwhile is not recreated with the pass's rows alone
// (the next pass writes it again from the start).
func TestAppendExistingDoesNotRecreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := appendExisting(path, []byte("x\n")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("append to a missing file: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the file was created: %v", err)
	}
	if err := appendFile(path, []byte("a\n")); err != nil {
		t.Fatal(err)
	}
	if err := appendExisting(path, []byte("b\n")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "a\nb\n" {
		t.Fatalf("file = %q", b)
	}
}

// The skill listing is Claude Code 2.1.346's skill_listing attachment
// row (live capture captures/cc-2.1.346/skill-listing-row): {content,
// skillCount, isInitial, names, digests}, the text the model read under
// "rendered", renderedRole "system". The digests are Claude Code's own:
// plain and vpn below are the values 2.1.346 wrote.
func TestSkillListingRowAsClaudeCode(t *testing.T) {
	head := "The following skills are available for use with the Skill tool:\n\n"
	listing := "- plain: A plain skill.\n- vpn: Query the internal wiki.\n- multi: One.\nTwo.\n- p:bare"
	content, _ := json.Marshal(map[string]any{"kind": "skills", "text": head + listing, "state": head + listing})
	row := rowFor(&conversation.Item{ID: "i1", TurnID: "t1", Type: conversation.APISystem, Content: content}, nil, rowContext{})
	if row.Type != "attachment" || row.RenderedRole != "system" || len(row.Rendered) != 1 ||
		row.Rendered[0].Content != "<system-reminder>\n"+head+listing+"\n</system-reminder>" {
		t.Fatalf("row = %+v", row)
	}
	a := row.Attachment
	names, _ := a["names"].([]string)
	digests, _ := a["digests"].([]string)
	if a["type"] != "skill_listing" || a["content"] != listing || a["skillCount"] != 4 || a["isInitial"] != true ||
		strings.Join(names, ",") != "plain,vpn,multi,p:bare" || len(digests) != 4 ||
		digests[0] != "67572e5102b16c2b" || digests[1] != "69155aa0fa8ce316" {
		t.Fatalf("attachment = %+v", a)
	}
	if digests[2] != SkillListingDigest("multi", "One.\nTwo.") || digests[3] != SkillListingDigest("p:bare", "") {
		t.Fatalf("digests = %v", digests)
	}
	// A later listing carries only the added lines.
	content, _ = json.Marshal(map[string]any{"kind": "skills", "text": head + "- new: New.", "state": head + listing + "\n- new: New."})
	row = rowFor(&conversation.Item{ID: "i2", TurnID: "t2", Type: conversation.APISystem, Content: content}, nil, rowContext{})
	if a := row.Attachment; a["isInitial"] != false || a["skillCount"] != 1 || a["content"] != "- new: New." {
		t.Fatalf("delta attachment = %+v", a)
	}
	// Another notice stays an api_system attachment.
	row = rowFor(&conversation.Item{ID: "i3", Type: conversation.APISystem, Content: json.RawMessage(`{"kind":"date","text":"Today"}`)}, nil, rowContext{})
	if row.Attachment["type"] != "api_system" || row.Rendered != nil {
		t.Fatalf("date row = %+v", row)
	}
	// Twelve digits in a row: the thirteenth becomes "g".
	if got := markDigits("1234567890123abc"); got != "123456789012gabc" {
		t.Fatalf("markDigits = %q", got)
	}
}

// hubfollow: the prompt of a turn resumed after a crash is Claude Code
// 2.1.351's meta user row (rowSource "harness", isMeta) with
// CLAUDE_CODE_RESUME_PROMPT.
func TestResumePromptRowAsClaudeCode(t *testing.T) {
	it := &conversation.Item{ID: "it1", SessionID: "ses_1", TurnID: "t1", Type: conversation.Context,
		Content: json.RawMessage(`{"text":"Continue from where you left off.","source":"resume"}`)}
	raw, err := json.Marshal(rowFor(it, nil, rowContext{}))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	msg, _ := got["message"].(map[string]any)
	if got["type"] != "user" || got["isMeta"] != true || got["rowSource"] != "harness" || msg["role"] != "user" ||
		!strings.Contains(string(raw), "Continue from where you left off.") {
		t.Fatalf("resume row = %s", raw)
	}
}
