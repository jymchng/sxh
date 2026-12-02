package conversation

import (
	"encoding/json"
	"testing"
)

func TestItemConstructorsAndValidation(t *testing.T) {
	sid, tid := validSessionID(), validTurnID()

	user, err := NewUserMessage(sid, tid, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if user.Type != UserMessage || user.ID == "" {
		t.Fatalf("user item wrong: %+v", user)
	}
	var m map[string]string
	if err := user.Decode(&m); err != nil || m["text"] != "hello" {
		t.Fatalf("decode: %v %v", m, err)
	}

	toolCall, err := NewToolCall(sid, tid, "call_1", "read_file", json.RawMessage(`{"path":"a.go"}`))
	if err != nil {
		t.Fatal(err)
	}
	if toolCall.Type != ToolCall {
		t.Fatal("type mismatch")
	}
	result, err := NewToolResult(sid, tid, "call_1", json.RawMessage(`"ok"`), false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Type != ToolResult {
		t.Fatal("type mismatch")
	}
	sys, err := NewSystem(sid, tid, "be careful")
	if err != nil {
		t.Fatal(err)
	}
	why, err := NewReasoning(sid, tid, "plan")
	if err != nil {
		t.Fatal(err)
	}
	asst, err := NewAssistantMessage(sid, tid, "done")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []*Item{user, toolCall, result, sys, why, asst} {
		if err := it.Validate(); err != nil {
			t.Fatalf("%s validate: %v", it.Type, err)
		}
	}
}

func TestItemRejectsInvalidContent(t *testing.T) {
	if _, err := New(validSessionID(), validTurnID(), UserMessage, json.RawMessage(`{bad`)); err == nil {
		t.Fatal("invalid JSON must be rejected")
	}
}

func TestItemValidationFailures(t *testing.T) {
	it, _ := NewUserMessage(validSessionID(), validTurnID(), "x")
	it.ID = "bad"
	if err := it.Validate(); err == nil {
		t.Fatal("bad id must fail")
	}
	it.ID = validItemID()
	it.SessionID = "ses_short"
	if err := it.Validate(); err == nil {
		t.Fatal("bad session id must fail")
	}
	it.SessionID = validSessionID()
	it.Type = "bogus"
	if err := it.Validate(); err == nil {
		t.Fatal("unknown type must fail")
	}
	it.Type = Reasoning
	it.Content = json.RawMessage(`not json`)
	if err := it.Validate(); err == nil {
		t.Fatal("invalid content must fail")
	}
}

func TestPreRegisteredAndCustomItemTypes(t *testing.T) {
	for _, typ := range []ItemType{UserShell, Question, Plan, TodoList, Compaction, InboundMessage, Subagent, Steer} {
		it, err := New(validSessionID(), validTurnID(), typ, json.RawMessage(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Validate(); err != nil {
			t.Fatalf("%s must be valid: %v", typ, err)
		}
	}
	const custom ItemType = "test_custom_kind"
	if KnownType(custom) {
		t.Fatal("custom type must start unknown")
	}
	RegisterItemType(custom)
	RegisterItemType("")
	if !KnownType(custom) || KnownType("") {
		t.Fatal("registration broken")
	}
	it, _ := New(validSessionID(), validTurnID(), custom, json.RawMessage(`{}`))
	if err := it.Validate(); err != nil {
		t.Fatalf("registered custom type must validate: %v", err)
	}
	if len(Types()) < 15 {
		t.Fatalf("types = %v", Types())
	}
}

const hexDigits = "0123456789abcdef01234567"

func validSessionID() string { return "ses_" + hexDigits }
func validTurnID() string    { return "trn_" + hexDigits }
func validItemID() string    { return "itm_" + hexDigits }
