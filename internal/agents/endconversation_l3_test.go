package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

const endConfirmHead = "Re-read the EndConversation tool guidance below. Confirm this conversation meets those criteria and that you are certain you want to end it. If so, call EndConversation again immediately to actually end the conversation. Otherwise, continue the conversation instead.\n\n---\n"

func endCall(id string) fake.ToolCall { return toolCall(id, "EndConversation", map[string]any{}) }

// endedTurn checks a turn the notice of an ended conversation answered.
func (h *harness) endedTurn(sid, turnID string) {
	h.t.Helper()
	h.waitTurn(sid, turnID, "FAILED")
	tr, err := h.d.App.TurnGet(h.ctx, sid, turnID)
	if err != nil {
		h.t.Fatal(err)
	}
	if got := tr.Metadata[application.MetaErrorMessage]; got != "Claude ended this conversation. Start a new session (or /clear) to continue." {
		h.t.Errorf("error_message = %q", got)
	}
	if api, class := tr.Metadata[application.MetaErrorAPI], tr.Metadata[application.MetaErrorClass]; api != "conversation_ended" || class != "invalid_request" {
		h.t.Errorf("error_api %q, error_class %q; want conversation_ended, invalid_request", api, class)
	}
}

// Claude Code 2.1.358 with tengu_umber_kestrel (live, captures/
// cc-2.1.358/flags/end-conversation.txt): the first call asks the model
// to confirm, the second ends the conversation, and no request is sent
// for a later prompt.
func TestEndConversationEndsOnSecondCall(t *testing.T) {
	t.Setenv(application.EnvEndConversation, "1")
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "end", Match: "^end it$", Steps: []fake.ScriptStep{calls(endCall("c1")), calls(endCall("c2")), text("never sent")}},
		{Name: "later", Match: "^hello$", Steps: []fake.ScriptStep{text("never sent")}},
	}})
	sid := h.session("p", "controller")
	h.endedTurn(sid, h.submit(sid, "end it"))
	first := h.req("end", 0)
	if !hasTool(first, "EndConversation") {
		t.Fatalf("EndConversation is not offered (tools %v)", toolNames(first))
	}
	if d := first.Tools[toolIndex(first, "EndConversation")].Description; d != builtin.EndConversationDescription || !strings.HasPrefix(d, "End the current conversation. Use for sustained user abuse") {
		t.Errorf("description:\n%q", d)
	}
	if got, want := strings.TrimSuffix(lastToolResult(h.req("end", 1)), "\n"), endConfirmHead+builtin.EndConversationDescription; got != want {
		t.Errorf("the first call's result:\n%q\nwant\n%q", got, want)
	}
	if n := len(h.d.Fake().RequestsFor("end")); n != 2 {
		t.Errorf("%d requests in the ending turn, want 2 (none after the second call)", n)
	}
	var results []string
	for _, it := range h.items(sid) {
		if strings.Contains(string(it.Content), "Claude has ended this chat.") {
			results = append(results, string(it.Content))
		}
	}
	if len(results) == 0 {
		t.Errorf("the second call's result is not \"Claude has ended this chat.\"")
	}
	// A later prompt: the notice, no request.
	h.endedTurn(sid, h.submit(sid, "hello"))
	if n := len(h.d.Fake().RequestsFor("later")); n != 0 {
		t.Errorf("%d requests for a prompt after the end, want 0", n)
	}
}

// The confirmation holds for its turn only: a call in a later turn asks
// again (live, run ec3).
func TestEndConversationConfirmationIsPerTurn(t *testing.T) {
	t.Setenv(application.EnvEndConversation, "1")
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "one", Match: "^alpha$", Steps: []fake.ScriptStep{calls(endCall("c1")), text("thought again")}},
		{Name: "two", Match: "^beta$", Steps: []fake.ScriptStep{calls(endCall("c2")), text("thought twice")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "alpha"), "COMPLETED")
	h.waitTurn(sid, h.submit(sid, "beta"), "COMPLETED")
	if got := lastToolResult(h.req("two", 1)); !strings.HasPrefix(got, endConfirmHead) {
		t.Errorf("the call of the second turn:\n%q\nwant the confirmation again", got)
	}
}

// Off by default, and never under -p: the tool is not offered and a
// call is answered as Claude Code answers it.
func TestEndConversationOffByDefault(t *testing.T) {
	const disabled = "<tool_use_error>Error: No such tool available: EndConversation. EndConversation is disabled for this session, in subagents as well as here.</tool_use_error>"
	script := &fake.Script{Rules: []fake.Rule{
		{Name: "end", Match: "^end it$", Steps: []fake.ScriptStep{calls(endCall("c1")), text("still here")}},
	}}
	t.Run("default", func(t *testing.T) {
		t.Setenv(application.EnvEndConversation, "")
		h := start(t)
		h.d.Fake().SetScript(script)
		sid := h.session("p", "controller")
		h.waitTurn(sid, h.submit(sid, "end it"), "COMPLETED")
		if r := h.req("end", 0); hasTool(r, "EndConversation") {
			t.Errorf("EndConversation is offered without the switch")
		}
		if got := strings.TrimSuffix(lastToolResult(h.req("end", 1)), "\n"); got != disabled {
			t.Errorf("result %q\nwant   %q", got, disabled)
		}
	})
	t.Run("print", func(t *testing.T) {
		t.Setenv(application.EnvEndConversation, "1")
		h := start(t)
		h.d.Fake().SetScript(script)
		sid := h.headlessSession("p", "controller")
		h.waitTurn(sid, h.submit(sid, "end it"), "COMPLETED")
		if r := h.req("end", 0); hasTool(r, "EndConversation") {
			t.Errorf("EndConversation is offered to a print run")
		}
		if got := strings.TrimSuffix(lastToolResult(h.req("end", 1)), "\n"); got != disabled {
			t.Errorf("result %q\nwant   %q", got, disabled)
		}
	})
}

// OWN-122: without CLAUDE_CODE_ENABLE_CHAPTERS a call of MarkChapter is
// told that the tool is disabled for the session, as Claude Code
// 2.1.358 tells it (live, parity run oddcli2/chapters-off).
func TestMarkChapterOffByDefault(t *testing.T) {
	const disabled = "<tool_use_error>Error: No such tool available: MarkChapter. MarkChapter is disabled for this session, in subagents as well as here.</tool_use_error>"
	t.Setenv(application.EnvEnableChapters, "")
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "mark", Match: "^mark it$", Steps: []fake.ScriptStep{calls(toolCall("c1", "MarkChapter", map[string]any{"title": "One"})), text("done")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "mark it"), "COMPLETED")
	if got := strings.TrimSuffix(lastToolResult(h.req("mark", 1)), "\n"); got != disabled {
		t.Errorf("result %q\nwant   %q", got, disabled)
	}
}
