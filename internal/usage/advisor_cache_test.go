package usage_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// D347-34 (Claude Code 2.1.347, #114031): asking the advisor does not
// make /cost and the status line report a prompt cache miss. The
// advisor's call reads the transcript with no cache of its own; it is
// not a request of the conversation, so the cache ledger never compares
// the conversation's next request with it.
func TestAdvisorCallIsNoCacheMiss(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": e.sid, "advisor_model": "sxh-fake-1"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Match: "^work$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "a1", Name: "Advisor", Args: json.RawMessage(`{"question":"right?"}`)}}, Usage: &fake.UsageSpec{Input: 500, Output: 50, CacheWrite: 30000}},
			{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 600, Output: 20, CacheRead: 30000}},
		}},
		{MatchSystem: "advisor of an autonomous coding agent", Steps: []fake.ScriptStep{{Text: []string{"ADVICE"}, Usage: &fake.UsageSpec{Input: 40000, Output: 30}}}},
	}})
	e.runTurn(t, "work", client.SubmitOptions{})
	var su struct {
		PromptCache *dto.PromptCacheState `json:"prompt_cache"`
	}
	if err := e.c.Do(ctx, "session.usage", map[string]any{"session_id": e.sid}, &su); err != nil {
		t.Fatal(err)
	}
	pc := su.PromptCache
	if pc == nil || pc.Requests != 2 || pc.Misses != 0 || pc.Hits != 1 {
		t.Fatalf("prompt_cache after an advisor call: %+v", pc)
	}
	advised := false
	for _, ev := range e.events(t, "usage.recorded") {
		var p struct {
			Purpose string `json:"purpose"`
		}
		_ = json.Unmarshal(ev, &p)
		advised = advised || p.Purpose == "advisor"
	}
	if !advised {
		t.Fatal("the advisor's call was not made")
	}
}
