package agents_test

// Wave 3F leftovers, second part: a subagent an API error ended, the
// retry progress of a subagent, and the built-in agent switches.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A foreground subagent whose turn ends on an API error answers with
// Claude Code's "Agent terminated early due to an API error: …"; after a
// server error, what it had written follows under the PARTIAL note.
func TestSubagentAPIErrorTexts(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go (bad|half)$", Then: "repeat_last", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "job", "CHILD bad", false)),
			text("done"),
		}},
		{Name: "parent2", Match: "^half$", Steps: []fake.ScriptStep{
			calls(taskCall("c2", "job", "CHILD half", false)),
			text("done"),
		}},
		{Name: "bad", Match: "^CHILD bad$", Steps: []fake.ScriptStep{
			{Error: &fake.ErrorSpec{Kind: "bad_request", Message: "malformed"}},
		}},
		{Name: "half", Match: "^CHILD half$", Steps: []fake.ScriptStep{
			{Text: []string{"half the answer"}, ToolCalls: []fake.ToolCall{{ID: "x1", Name: "Glob", Args: []byte(`{"pattern":"*.none"}`)}, {ID: "x2", Name: "NoSuchTool", Args: []byte(`{}`)}}},
			{Error: &fake.ErrorSpec{Kind: "server", Message: "upstream broke"}},
		}},
	}})
	sid := h.headlessSession("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go bad"), "COMPLETED")
	reqs := h.d.Fake().RequestsFor("parent")
	if len(reqs) < 2 {
		t.Fatalf("parent requests %d", len(reqs))
	}
	got := lastToolResult(reqs[1])
	if !strings.HasPrefix(got, "Agent terminated early due to an API error: ") || !strings.Contains(got, "malformed") {
		t.Fatalf("bad request result %q", got)
	}
	if strings.Contains(got, "PARTIAL") {
		t.Fatalf("no partial output is handed on for a bad request: %q", got)
	}

	sid2 := h.headlessSession("p2", "controller")
	h.waitTurn(sid2, h.submit(sid2, "half"), "COMPLETED")
	reqs = h.d.Fake().RequestsFor("parent2")
	if len(reqs) < 2 {
		t.Fatalf("parent2 requests %d", len(reqs))
	}
	got = lastToolResult(reqs[1])
	for _, want := range []string{
		"  Agent terminated early due to an API error: ", "upstream broke",
		"\n  \n  Everything below is PARTIAL output recovered from the agent before it was cut off. The agent did NOT finish its task \u2014 treat these results as incomplete.\n  <tools-used-before-summary>Glob</tools-used-before-summary>\n  \n[Subagent hand-back] ", "The report follows:\n  half the answer\nagentId: ",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("server error result lacks %q:\n%s", want, got)
		}
	}
}

// A retried model request of a subagent reaches the parent's clients as
// subagent.retry (Claude Code's subagent_retry progress).
func TestSubagentRetryEvent(t *testing.T) {
	h := start(t)
	if caps, err := h.c.Capabilities(h.ctx); err != nil || !caps.Has("subagent_retry") || !caps.Has("agent_cancel_all") || !caps.Has("agent_max_budget") {
		t.Fatalf("runtime.capabilities lacks the 3F features (%v)", err)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "job", "CHILD flaky", true)),
			text("started"),
		}},
		{Name: "child", Match: "^CHILD flaky$", Steps: []fake.ScriptStep{
			{Text: []string{"fine now"}, Error: &fake.ErrorSpec{Kind: "overloaded", Retryable: true, Message: "busy", OnAttempt: 1}},
		}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	st, err := h.c.Subscribe(h.ctx, sid, 0, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Unsubscribe()
	h.submit(sid, "go")
	ctx, cancel := context.WithTimeout(h.ctx, 60*time.Second)
	defer cancel()
	for {
		env, ok := st.Next(ctx)
		if !ok {
			t.Fatal("no subagent.retry event")
		}
		if env.Type != "subagent.retry" {
			continue
		}
		p := payload(env)
		if p["attempt"] != float64(1) || p["error_category"] != "overloaded" || p["error_status"] != float64(529) ||
			p["child_session_id"] == "" || p["call_id"] != "c1" || p["subagent_type"] != agents.GeneralPurpose {
			t.Fatalf("subagent.retry payload %v", p)
		}
		if n, _ := p["max_retries"].(float64); n < 1 {
			t.Fatalf("subagent.retry max_retries %v", p)
		}
		break
	}
	h.eventually("the child completes after the retry", func() bool {
		c := h.events(sid, "subagent.completed")
		return len(c) == 1 && payload(c[0])["status"] == "completed"
	})
}

// The built-in agents follow Claude Code's switches: Explore and Plan
// can be left out, web-fetch is added on request, and a headless tree
// can run without any.
func TestBuiltinAgentSwitches(t *testing.T) {
	names := func(b agents.Builtins) string {
		var out []string
		for _, d := range agents.BuiltinFor(b) {
			out = append(out, d.Name)
		}
		return strings.Join(out, ",")
	}
	all := names(agents.Builtins{})
	for _, want := range []string{agents.GeneralPurpose, "statusline-setup", "claude", "Explore", "Plan", "claude-code-guide"} {
		if !strings.Contains(","+all+",", ","+want+",") {
			t.Fatalf("built-ins %q lack %s", all, want)
		}
	}
	if strings.Contains(all, agents.WebFetch) {
		t.Fatalf("web-fetch is off unless asked for: %q", all)
	}
	if got := names(agents.Builtins{NoExplorePlan: true}); strings.Contains(got, "Explore") || strings.Contains(got, "Plan") || !strings.Contains(got, agents.GeneralPurpose) {
		t.Fatalf("without Explore and Plan: %q", got)
	}
	if got := names(agents.Builtins{None: true}); got != "" {
		t.Fatalf("no built-ins: %q", got)
	}
	var wf *agents.Definition
	for _, d := range agents.BuiltinFor(agents.Builtins{WebFetch: true, WebFetchCacheMinutes: 15}) {
		if d.Name == agents.WebFetch {
			d := d
			wf = &d
		}
		if (d.Name == "Explore" || d.Name == "Plan") && !d.OmitClaudeMd {
			t.Fatalf("%s reads CLAUDE.md", d.Name)
		}
	}
	if wf == nil || strings.Join(wf.Tools, ",") != "WebFetch" || wf.MaxTurns != 15 || wf.Color != "blue" || !wf.OmitClaudeMd || !wf.Foreground ||
		!strings.Contains(wf.Description, "Pages are cached for 15 minutes per URL") {
		t.Fatalf("web-fetch definition %+v", wf)
	}

	// The daemon settings reach a session's agent list.
	h := start(t, func(c *config.Config) {
		c.Agents.DisableExplorePlan = true
		c.Agents.WebFetchAgent = true
	})
	sid := h.session("p", "controller")
	var res struct {
		Definitions []struct {
			Name string `json:"name"`
		} `json:"definitions"`
	}
	if err := h.c.Do(h.ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &res); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, d := range res.Definitions {
		seen[d.Name] = true
	}
	if seen["Explore"] || seen["Plan"] || !seen[agents.WebFetch] || !seen[agents.GeneralPurpose] {
		t.Fatalf("agent.definitions.list %v", seen)
	}
}

// A notify_when_idle request that waited its time without the session
// going idle is dropped: the asking session reads Claude Code's line,
// and no idle notice follows later.
func TestNotifyWhenIdleExpires(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.IdleNoticeTTLSeconds = 1 })
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "a", Match: "^delegate$", Steps: []fake.ScriptStep{
			calls(sendTool("n1", map[string]any{"to": "bee", "text": "job-123", "notify_when_idle": true})), text("delegated"),
		}},
		{Name: "b", Match: "job-123", Steps: []fake.ScriptStep{{Text: []string{"job finished"}, Hold: "busy-bee"}}},
		{Name: "a-idle", Match: `is idle \(last turn`, Steps: []fake.ScriptStep{text("good")}},
		{Name: "a-next", Match: "carry-on-now", Steps: []fake.ScriptStep{text("ok")}},
	}})
	a := h.session("ay", "controller")
	b := h.session("bee", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": a, "message_peers": b}, nil); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(a, h.submit(a, "delegate"), "COMPLETED")
	h.eventually("the asking session reads that the request expired", func() bool {
		for _, it := range h.items(a) {
			if it.Type == "message_notice" && strings.Contains(string(it.Content), "idle_notice_expired") &&
				strings.Contains(string(it.Content), "No idle signal from bee within 12 h") {
				return true
			}
		}
		return false
	})
	// Its model is told with its next turn.
	h.waitTurn(a, h.submit(a, "carry-on-now"), "COMPLETED")
	nr := h.req("a-next", 0)
	if last := nr.Messages[len(nr.Messages)-1].Text(); !strings.Contains(last, `[Cross-session idle notice] No idle signal arrived from "bee" within 12 hours; the subscription has expired`) {
		t.Fatalf("the model is not told: %q", last)
	}
	// The watched session goes idle afterwards: nothing is sent.
	h.d.Fake().Release("busy-bee")
	h.eventually("bee finished", func() bool {
		for _, tr := range h.events(b, "turn.completed") {
			_ = tr
			return true
		}
		return false
	})
	time.Sleep(500 * time.Millisecond)
	if n := len(h.d.Fake().RequestsFor("a-idle")); n != 0 {
		t.Fatalf("an idle notice was sent after the request expired (%d)", n)
	}
}

// A session tree that spent its budget (max_budget_usd, Claude Code's
// --max-budget-usd) starts no agent: the Agent tool answers with Claude
// Code's refusal. In a headless tree the background agents still
// running are stopped.
func TestBudgetLimitRefusesAgents(t *testing.T) {
	h := start(t, func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.Models = []config.ModelConfig{{ID: "sxh-fake-1", ContextWindow: 200000, MaxOutput: 8192,
			Pricing: &config.ModelPricing{InputPerMTok: 1e6, OutputPerMTok: 1e6}}}
		c.Providers.Registry["fake"] = p
	})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "first", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "long job", "CHILD long", true)),
			{Text: []string{"started"}, Usage: &fake.UsageSpec{Input: 100, Output: 10}},
		}},
		{Name: "child", Match: "^CHILD long$", Steps: []fake.ScriptStep{
			{Text: []string{"working"}, ToolCalls: []fake.ToolCall{{ID: "x1", Name: "Glob", Args: []byte(`{"pattern":"*.none"}`)}, {ID: "x2", Name: "NoSuchTool", Args: []byte(`{}`)}}, Hold: "budget-hold", Usage: &fake.UsageSpec{Input: 100, Output: 10}},
			{Text: []string{"never"}, Hold: "budget-hold-2"},
		}},
		{Name: "second", Match: "^more$", Steps: []fake.ScriptStep{
			calls(taskCall("c2", "another", "CHILD more", true)),
			text("could not"),
		}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.headlessSession("p", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "max_budget_usd": "nope"}, nil); err == nil {
		t.Fatal("max_budget_usd accepts a value that is no amount")
	}
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "budget-hold"); err != nil {
		t.Fatal(err)
	}
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "max_budget_usd": "0.01"}, nil); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "more"), "COMPLETED")
	reqs := h.d.Fake().RequestsFor("second")
	if len(reqs) < 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	got := lastToolResult(reqs[1])
	got = strings.TrimSpace(got)
	if !strings.HasPrefix(got, "Budget limit reached ($") ||
		!strings.HasSuffix(got, " spent of the $0.01 maximum). New agents cannot be started. Complete the remaining work directly with your tools, or wrap up with the results you already have.") {
		for _, e := range h.events(sid, "usage.recorded") {
			t.Logf("usage.recorded %v", payload(e))
		}
		t.Fatalf("Agent result %q", got)
	}
	if n := len(h.children(sid)); n != 1 {
		t.Fatalf("%d children, want the first only", n)
	}
	// The running background agent spends again: the tree is over its
	// budget, so the agent is stopped (claude -p's budget halt).
	h.d.Fake().Release("budget-hold")
	h.eventually("the budget halt", func() bool { return len(h.events(sid, "agent.budget_halt")) == 1 })
	p := payload(h.events(sid, "agent.budget_halt")[0])
	if msg, _ := p["message"].(string); !strings.HasPrefix(msg, "Budget limit reached ($") || !strings.HasSuffix(msg, " of $0.01); stopping background agents.") {
		t.Fatalf("agent.budget_halt %v", p)
	}
	h.eventually("the agent is stopped", func() bool {
		c := h.events(sid, "subagent.completed")
		return len(c) == 1 && payload(c[0])["status"] == "cancelled"
	})
}

// lastToolResult is the newest tool result in a request (a notice may
// follow it in the conversation).
func lastToolResult(r providers.Request) string {
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if txt := toolResultText(r.Messages[i]); txt != "" {
			return txt
		}
	}
	return ""
}
