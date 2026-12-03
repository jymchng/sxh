package agents_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// A foreground task: the parent's tool call waits for the child turn and
// returns its final text; subagent.started/completed are in the parent
// log; the child is a kind=subagent session with lineage.
func TestForegroundSubagentReturnsResult(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "find the answer", "CHILD find the answer", false)),
			text("parent saw the result"),
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{
			{Text: []string{"the answer is 42"}, Usage: &fake.UsageSpec{Input: 10, Output: 5}},
		}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "delegate")
	h.waitTurn(sid, tid, "COMPLETED")

	kids := h.children(sid)
	if len(kids) != 1 {
		t.Fatalf("children = %v", kids)
	}
	child := kids[0]
	cs, err := h.c.SessionGet(h.ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	if cs.Kind != "subagent" || cs.ParentSessionID != sid || cs.ParentTurnID != tid || cs.ParentCallID != "c1" || cs.Name != "find the answer" {
		t.Fatalf("child lineage %+v", cs)
	}
	started := h.events(sid, "subagent.started")
	completed := h.events(sid, "subagent.completed")
	if len(started) != 1 || len(completed) != 1 {
		t.Fatalf("started=%d completed=%d", len(started), len(completed))
	}
	sp := payload(started[0])
	if sp["child_session_id"] != child || sp["call_id"] != "c1" || sp["turn_id"] != tid || sp["background"] != false ||
		sp["subagent_type"] != "general-purpose" || sp["depth"].(float64) != 1 {
		t.Fatalf("started payload %v", sp)
	}
	cp := payload(completed[0])
	if cp["child_session_id"] != child || cp["status"] != "completed" || cp["result_preview"] != "the answer is 42" {
		t.Fatalf("completed payload %v", cp)
	}
	if u, ok := cp["usage"].(map[string]any); !ok || u["input_tokens"].(float64) != 10 {
		t.Fatalf("usage %v", cp["usage"])
	}
	// The parent's second model call saw the child's text in the tool
	// result, with the footer.
	reqs := h.d.Fake().RequestsFor("parent")
	if len(reqs) != 2 {
		t.Fatalf("parent requests = %d", len(reqs))
	}
	got := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1])
	if !strings.Contains(got, "the answer is 42") || !strings.Contains(got, "[subagent session "+child+", status completed, 10 input tokens") {
		t.Fatalf("tool result seen by the parent: %q", got)
	}
	// The child never saw the parent conversation; its tools exclude task
	// at the default depth limit, and include send_message.
	creq := h.d.Fake().RequestsFor("child")[0]
	if len(creq.Messages) != 1 || !hasTool(creq, "send_message") || hasTool(creq, "task") {
		t.Fatalf("child request: %d messages, tools %v", len(creq.Messages), toolNames(creq))
	}
	if !hasTool(reqs[0], "task") {
		t.Fatalf("parent tools %v", toolNames(reqs[0]))
	}
	// The tree shows the finished child.
	root, err := h.c.SessionTree(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	// session.snapshot contributions (module SessionSnapshot).
	snap, err := h.d.App.Agents().SessionSnapshot(h.ctx, sid)
	if err != nil || snap["queued_messages"] != 0 || len(snap["children"].([]*agents.Node)) != 1 || snap["subagent_run"] != nil {
		t.Fatalf("parent snapshot %v %v", err, snap)
	}
	csnap, err := h.d.App.Agents().SessionSnapshot(h.ctx, child)
	if err != nil || csnap["children"] != nil || csnap["subagent_run"].(map[string]any)["status"] != "completed" {
		t.Fatalf("child snapshot %v %v", err, csnap)
	}
	if len(root.Children) != 1 || root.Children[0].Status != "completed" || root.Children[0].Usage == nil ||
		root.Children[0].Usage.InputTokens != 10 || root.SubtreeUsage == nil || root.SubtreeUsage.InputTokens != 10 || root.Usage != nil {
		t.Fatalf("tree %+v / child %+v", root, root.Children[0])
	}
}

// Every worker slot is held by a parent waiting on a foreground child:
// the waiting parents give their slots back, so the children run and all
// parents finish.
func TestForegroundChildrenDoNotDeadlockWorkers(t *testing.T) {
	const parents = 6
	h := start(t, func(c *config.Config) {
		c.Workers.Embedded = 4
		c.Agents.MaxParallel = 16
	})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "work", "CHILD {{input}}", false)),
			text("parent done"),
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"child ", "done"}, ChunkDelayMS: 30}}},
	}})
	type pt struct{ sid, tid string }
	var all []pt
	for i := 0; i < parents; i++ {
		sid := h.session(fmt.Sprintf("p%d", i), "controller")
		all = append(all, pt{sid, h.submit(sid, fmt.Sprintf("delegate %d", i))})
	}
	for _, p := range all {
		h.waitTurn(p.sid, p.tid, "COMPLETED")
	}
	if n := len(h.d.Fake().RequestsFor("child")); n != parents {
		t.Fatalf("child requests = %d", n)
	}
}

// A background task returns at once; when the child finishes, the
// parent gets a <task_notification> turn input (source subagent) that
// starts a new parent turn.
func TestBackgroundSubagentNotifiesParent(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^bg$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "background job", "BGCHILD go", true)),
			text("started it"),
		}},
		{Name: "child", Match: "^BGCHILD", Steps: []fake.ScriptStep{{Text: []string{"bg result"}, Hold: "bg-child"}}},
		{Name: "notice", Match: "task_notification", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "bg")
	h.waitTurn(sid, tid, "COMPLETED") // returns while the child is held
	reqs := h.d.Fake().RequestsFor("parent")
	if got := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1]); !strings.Contains(got, "in the background") {
		t.Fatalf("background tool result %q", got)
	}
	h.d.Fake().Release("bg-child")

	var notice providers.Request
	h.eventually("notification turn", func() bool {
		r := h.d.Fake().RequestsFor("notice")
		if len(r) == 0 {
			return false
		}
		notice = r[0]
		return true
	})
	last := notice.Messages[len(notice.Messages)-1].Text()
	child := h.children(sid)[0]
	if !strings.Contains(last, `<task_notification child_session="`+child+`" status="completed"`) || !strings.Contains(last, "bg result") ||
		!strings.Contains(last, "not a message from the user") {
		t.Fatalf("notice %q", last)
	}
	turns, err := h.d.App.TurnList(h.ctx, sid, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tr := range turns {
		if tr.ID != tid && tr.Metadata["source"] == "subagent" && tr.Metadata[application.MetaTrigger] == "task_notification" {
			found = true
			h.waitTurn(sid, tr.ID, "COMPLETED")
		}
	}
	if !found {
		t.Fatalf("no notification turn among %d turns", len(turns))
	}
	completed := h.events(sid, "subagent.completed")
	if len(completed) != 1 || payload(completed[0])["background"] != true {
		t.Fatalf("completed %v", completed)
	}
}

// Cancelling the parent turn cancels the foreground child it waits on,
// and that child's own foreground child (recursive cascade).
func TestCancelCascadesToForegroundDescendants(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.MaxDepth = 2 })
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^top$", Steps: []fake.ScriptStep{calls(taskCall("c1", "middle", "MIDDLE", false)), text("x")}},
		{Name: "middle", Match: "^MIDDLE$", Steps: []fake.ScriptStep{calls(taskCall("c2", "leaf", "LEAF", false)), text("y")}},
		{Name: "leaf", Match: "^LEAF$", Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "leaf-hold"}}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "top")
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "leaf-hold"); err != nil {
		t.Fatal(err)
	}
	// The middle child is at depth 1 and may spawn (max_depth 2); the leaf
	// may not.
	if !hasTool(h.d.Fake().RequestsFor("middle")[0], "task") || hasTool(h.d.Fake().RequestsFor("leaf")[0], "task") {
		t.Fatal("depth limit not applied to the tool set")
	}
	middle := h.children(sid)[0]
	leaf := h.children(middle)[0]
	if _, err := h.c.TurnCancel(h.ctx, sid, tid); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, tid, "CANCELLED")
	for _, s := range []string{middle, leaf} {
		h.waitTurn(s, h.lastTurn(s), "CANCELLED")
	}
	h.eventually("subagent.completed cancelled in both parents", func() bool {
		a, b := h.events(sid, "subagent.completed"), h.events(middle, "subagent.completed")
		return len(a) == 1 && len(b) == 1 && payload(a[0])["status"] == "cancelled" && payload(b[0])["status"] == "cancelled"
	})
	// A cascade is not a human stop: an agent may still message the child
	// without wake.
	res, err := h.c.SendMessage(h.ctx, middle, "status?", client.SendMessageOptions{FromSessionID: sid})
	if err != nil || res.Outcome != "queued" {
		t.Fatalf("message to a cascade-cancelled child: %v %+v", err, res)
	}
}

// agent.cancel from a client attached only to the parent stops the child
// (inherited controller); the stop is a human stop, so agent messages
// without wake are refused (target_stopped) and an explicit wake resumes
// the child as a new background run.
func TestAgentCancelIsHumanStop(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^bg$", Steps: []fake.ScriptStep{calls(taskCall("c1", "worker", "WORK", true)), text("ok")}},
		{Name: "child", Match: "^WORK$", Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "cancel-hold"}}},
		{Name: "resumed", Match: "agent_message", Steps: []fake.ScriptStep{text("resumed and answered")}},
		{Name: "notice", Match: "task_notification", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "bg")
	h.waitTurn(sid, tid, "COMPLETED")
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "cancel-hold"); err != nil {
		t.Fatal(err)
	}
	child := h.children(sid)[0]
	res, err := h.c.AgentCancel(h.ctx, child)
	if err != nil || !res.Cancelled {
		t.Fatalf("agent.cancel: %v %+v", err, res)
	}
	h.eventually("cancelled run", func() bool {
		c := h.events(sid, "subagent.completed")
		return len(c) == 1 && payload(c[0])["status"] == "cancelled"
	})
	// Nothing to cancel any more.
	if res, err := h.c.AgentCancel(h.ctx, child); err != nil || res.Cancelled || res.Status != "cancelled" {
		t.Fatalf("second agent.cancel: %v %+v", err, res)
	}
	// agent.cancel refuses a session that is not a subagent.
	if _, err := h.c.AgentCancel(h.ctx, sid); err == nil {
		t.Fatal("agent.cancel on a primary session accepted")
	}
	_, err = h.c.SendMessage(h.ctx, child, "keep going", client.SendMessageOptions{FromSessionID: sid})
	if reason, ok := client.MessageRefusal(err); !ok || reason != "target_stopped" {
		t.Fatalf("refusal = %q %v (%v)", reason, ok, err)
	}
	// Clients read the refusal state for the child-view banner (MSG-04).
	if m, err := h.c.SessionMessages(h.ctx, child, client.MessagesOptions{}); err != nil || !m.AgentMessagesRefused {
		t.Fatalf("agent_messages_refused after a human stop: %v %+v", err, m)
	}
	res2, err := h.c.SendMessage(h.ctx, child, "keep going", client.SendMessageOptions{FromSessionID: sid, Wake: boolp(true)})
	if err != nil || res2.Outcome != "resumed" || res2.TurnID == "" {
		t.Fatalf("explicit wake: %v %+v", err, res2)
	}
	h.waitTurn(child, res2.TurnID, "COMPLETED")
	if m, err := h.c.SessionMessages(h.ctx, child, client.MessagesOptions{}); err != nil || m.AgentMessagesRefused {
		t.Fatalf("agent_messages_refused after a new run: %v %+v", err, m)
	}
	h.eventually("second run reported", func() bool {
		st, c := h.events(sid, "subagent.started"), h.events(sid, "subagent.completed")
		return len(st) == 2 && len(c) == 2 && payload(st[1])["run"].(float64) == 2 && payload(st[1])["source"] == "message" &&
			payload(c[1])["status"] == "completed"
	})
	// The resumed child's request carried the framed message after the
	// wake notice.
	r := h.d.Fake().RequestsFor("resumed")[0]
	n := len(r.Messages)
	if !strings.Contains(r.Messages[n-1].Text(), `relation="parent"`) || !strings.Contains(r.Messages[n-2].Text(), "sxh automated notice") {
		t.Fatalf("resumed request tail: %q / %q", r.Messages[n-2].Text(), r.Messages[n-1].Text())
	}
}

// A child's approval is mirrored into the parent as subagent.attention,
// and a client attached only to the parent as approver decides it. A
// parent observer or controller is denied (approver required), and an
// approver of an unrelated session or an unattached client is
// unauthorized.
func TestChildApprovalMirroredAndApprovedFromParent(t *testing.T) {
	h := start(t)
	shell, _ := json.Marshal(map[string]any{"command": "echo from-child"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{calls(taskCall("c1", "shell", "SHELL", false)), text("parent done")}},
		{Name: "child", Match: "^SHELL$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "s1", Name: "execute_shell", Args: shell}),
			text("child done"),
		}},
	}})
	sid := h.session("p", "approver")
	observer := h.d.Client(t, client.Options{ClientID: "watcher"})
	if _, err := observer.SessionAttach(h.ctx, sid, "observer"); err != nil {
		t.Fatal(err)
	}
	driver := h.d.Client(t, client.Options{ClientID: "driver"})
	if _, err := driver.SessionAttach(h.ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	outsider := h.d.Client(t, client.Options{ClientID: "outsider"})
	other, err := outsider.SessionCreate(h.ctx, "other", h.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := outsider.SessionAttach(h.ctx, other["id"].(string), "approver"); err != nil {
		t.Fatal(err)
	}
	tid := h.submit(sid, "go")

	var att map[string]any
	h.eventually("subagent.attention requested", func() bool {
		for _, e := range h.events(sid, "subagent.attention") {
			if p := payload(e); p["state"] == "requested" {
				att = p
				return true
			}
		}
		return false
	})
	child := h.children(sid)[0]
	if att["child_session_id"] != child || att["kind"] != "approval" || att["tool"] != "execute_shell" || att["approval_id"] == "" {
		t.Fatalf("attention %v", att)
	}
	// Overview and tree show the child needing input on the root.
	ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ov.Sessions {
		if e.SessionID == sid && e.ChildrenNeedInput != 1 {
			t.Fatalf("root entry %+v", e)
		}
		if e.SessionID == child && (!e.NeedsInput || e.Status != "needs_input" || e.PendingApprovals != 1 || e.RootSessionID != sid || e.Depth != 1) {
			t.Fatalf("child entry %+v", e)
		}
	}
	apID := att["approval_id"].(string)
	if _, err := observer.Approve(h.ctx, apID, ""); rpcCode(err) != -32004 {
		t.Fatalf("a parent observer approved a child approval: %v", err)
	}
	if _, err := driver.Approve(h.ctx, apID, ""); rpcCode(err) != -32004 {
		t.Fatalf("a parent controller approved a child approval: %v", err)
	}
	if _, err := driver.Deny(h.ctx, apID, ""); rpcCode(err) != -32004 {
		t.Fatalf("a parent controller denied a child approval: %v", err)
	}
	if _, err := outsider.Approve(h.ctx, apID, ""); rpcCode(err) != -32000 {
		t.Fatalf("an unrelated session's approver approved a child approval: %v", err)
	}
	stranger := h.d.Client(t, client.Options{ClientID: "stranger"})
	if _, err := stranger.Approve(h.ctx, apID, ""); rpcCode(err) != -32000 {
		t.Fatalf("an unattached client approved a child approval: %v", err)
	}
	// None of the refused calls touched the approval.
	if n := len(h.events(child, "permission.approved")) + len(h.events(child, "permission.denied")); n != 0 {
		t.Fatalf("refused decisions left %d decision events", n)
	}
	if _, err := h.c.Approve(h.ctx, apID, "ok"); err != nil {
		t.Fatalf("parent approver: %v", err)
	}
	h.waitTurn(sid, tid, "COMPLETED")
	if v := h.decidedFrom(child, "permission.approved"); v != sid {
		t.Fatalf("decided_from_session_id = %q, want %s", v, sid)
	}
	h.eventually("resolved mirror", func() bool {
		for _, e := range h.events(sid, "subagent.attention") {
			if p := payload(e); p["state"] == "resolved" && p["approval_id"] == apID {
				return p["decided_from_session_id"] == sid
			}
		}
		return false
	})
}

// Definitions: user definitions always load; project definitions only in
// a workspace the trust module trusts (the config fallback, set to trust
// here, is ignored when the module is loaded). A definition shapes the
// child: system prompt, strict tool allow-list.
func TestDefinitionsTrustedVsUntrusted(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		t.Run(fmt.Sprintf("trusted=%v", trusted), func(t *testing.T) {
			h := start(t, func(c *config.Config) { c.Agents.TrustProjectDefinitions = true })
			if trusted {
				if err := h.c.Do(h.ctx, "workspace.trust.set", map[string]any{"path": h.ws, "trusted": true}, nil); err != nil {
					t.Fatal(err)
				}
			}
			writeDef(t, filepath.Join(h.ws, ".sxh", "agents"), "reviewer", "Reviews diffs.", "read_file, send_message", "PROJECT REVIEWER PROMPT")
			writeDef(t, h.userDir, "helper", "Helps.", "", "USER HELPER PROMPT")
			sid := h.session("p", "controller")

			defs, err := h.c.AgentDefinitions(h.ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			names := []string{}
			for _, d := range defs.Definitions {
				names = append(names, d.Name+"/"+d.Source)
			}
			slices.Sort(names)
			want := []string{"general-purpose/builtin", "helper/user"}
			if trusted {
				want = []string{"general-purpose/builtin", "helper/user", "reviewer/project"}
			}
			if !slices.Equal(names, want) || defs.WorkspaceTrusted != trusted || defs.ProjectSkipped == trusted {
				t.Fatalf("definitions %v trusted=%v skipped=%v", names, defs.WorkspaceTrusted, defs.ProjectSkipped)
			}

			args, _ := json.Marshal(map[string]any{"description": "review", "prompt": "REVIEW", "subagent_type": "reviewer"})
			h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
				{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "c1", Name: "task", Args: args}), text("done")}},
				{Name: "child", Match: "^REVIEW$", Steps: []fake.ScriptStep{text("reviewed")}},
			}})
			tid := h.submit(sid, "spawn")
			h.waitTurn(sid, tid, "COMPLETED")
			preq := h.d.Fake().RequestsFor("parent")
			result := toolResultText(preq[1].Messages[len(preq[1].Messages)-1])
			if !trusted {
				if !strings.Contains(result, "reviewer") || !strings.Contains(result, "helper") || len(h.d.Fake().RequestsFor("child")) != 0 {
					t.Fatalf("untrusted spawn result %q", result)
				}
				if !strings.Contains(preq[0].Tools[toolIndex(preq[0], "task")].Description, "helper") {
					t.Fatal("task tool description does not list the user definition")
				}
				return
			}
			if len(h.d.Fake().RequestsFor("child")) == 0 {
				t.Fatalf("no child request; parent result %q; all %d", result, len(h.d.Fake().Requests()))
			}
			creq := h.d.Fake().RequestsFor("child")[0]
			if !strings.Contains(creq.System, "PROJECT REVIEWER PROMPT") {
				t.Fatalf("child system prompt %q", creq.System)
			}
			got := toolNames(creq)
			slices.Sort(got)
			if !slices.Equal(got, []string{"read_file", "send_message"}) {
				t.Fatalf("child tools %v", got)
			}
		})
	}
}

// The parallel limit counts running children per session tree.
func TestParallelLimitRefusesSpawn(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.MaxParallel = 1 })
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^two$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "one", "HOLDCHILD", true), taskCall("c2", "two", "HOLDCHILD", true)),
			text("done"),
		}},
		{Name: "child", Match: "^HOLDCHILD$", Steps: []fake.ScriptStep{{Text: []string{"x"}, Hold: "par-hold"}}},
		{Name: "notice", Match: "task_notification", Steps: []fake.ScriptStep{text("noted")}, Then: "repeat_last"},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "two")
	h.waitTurn(sid, tid, "COMPLETED")
	r := h.d.Fake().RequestsFor("parent")[1]
	got := toolResultText(r.Messages[len(r.Messages)-1])
	if !strings.Contains(got, "in the background") || !strings.Contains(got, "agents.max_parallel") {
		t.Fatalf("results %q", got)
	}
	if n := len(h.children(sid)); n != 1 {
		t.Fatalf("children = %d", n)
	}
	h.d.Fake().Release("par-hold")
}

// After a restart a child whose run was cut off is reported interrupted
// in the parent, and no turn starts by itself.
func TestRestartReportsInterruptedAndStartsNothing(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^fg$", Steps: []fake.ScriptStep{calls(taskCall("c1", "long", "LONG", false)), text("x")}},
		{Name: "child", Match: "^LONG$", Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "restart-hold"}}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "fg")
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "restart-hold"); err != nil {
		t.Fatal(err)
	}
	child := h.children(sid)[0]
	// A queued message for the parent, with wake, must not start a turn
	// after the restart either.
	other := h.session("other", "controller")
	if _, err := h.c.SendMessage(h.ctx, sid, "hello", client.SendMessageOptions{Wake: boolp(true)}); err != nil {
		t.Fatal(err)
	}
	_ = other

	h.d.Restart(t)
	h.c = h.d.Client(t, client.Options{ClientID: "owner"})
	h.eventually("interrupted run", func() bool {
		c := h.events(sid, "subagent.completed")
		return len(c) == 1 && payload(c[0])["status"] == "interrupted"
	})
	h.waitTurn(sid, tid, "INTERRUPTED")
	time.Sleep(500 * time.Millisecond)
	for _, s := range []string{sid, child} {
		turns, err := h.d.App.TurnList(h.ctx, s, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(turns) != 1 {
			t.Fatalf("session %s has %d turns after restart", s, len(turns))
		}
	}
	tree, err := h.c.SessionTree(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Children[0].Status != "interrupted" {
		t.Fatalf("child status %q", tree.Children[0].Status)
	}
	msgs, err := h.c.SessionMessages(h.ctx, sid, client.MessagesOptions{State: "pending"})
	if err != nil || len(msgs.Messages) != 1 || msgs.QueuedMessages != 1 {
		t.Fatalf("pending after restart: %v %+v", err, msgs)
	}
}

// ---- helpers ----

func writeDef(t *testing.T, dir, name, desc, tools, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fm := "---\nname: " + name + "\ndescription: " + desc + "\n"
	if tools != "" {
		fm += "tools: " + tools + "\n"
	}
	fm += "---\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(fm), 0o644); err != nil {
		t.Fatal(err)
	}
}

func toolNames(r providers.Request) []string {
	out := []string{}
	for _, d := range r.Tools {
		out = append(out, d.Name)
	}
	return out
}

func hasTool(r providers.Request, name string) bool { return toolIndex(r, name) >= 0 }

func toolIndex(r providers.Request, name string) int {
	for i, d := range r.Tools {
		if d.Name == name {
			return i
		}
	}
	return -1
}

// disallowedTools removes tools from the child; unknown or unsupported
// frontmatter keys are reported as warnings while the definition loads.
func TestDefinitionDisallowedToolsAndWarnings(t *testing.T) {
	h := start(t)
	if err := os.MkdirAll(h.userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: safe\ndescription: No shell.\ndisallowedTools: execute_shell, task\nisolation: worktree\n---\nSAFE PROMPT\n"
	if err := os.WriteFile(filepath.Join(h.userDir, "safe.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	sid := h.session("p", "controller")
	defs, err := h.c.AgentDefinitions(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var safe *client.AgentDefinition
	for i := range defs.Definitions {
		if defs.Definitions[i].Name == "safe" {
			safe = &defs.Definitions[i]
		}
	}
	if safe == nil || len(safe.Warnings) != 1 || !strings.Contains(safe.Warnings[0], "isolation") || len(safe.DisallowedTools) != 2 {
		t.Fatalf("definition %+v", safe)
	}
	args, _ := json.Marshal(map[string]any{"description": "safe job", "prompt": "SAFEJOB", "subagent_type": "safe"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "c1", Name: "task", Args: args}), text("done")}},
		{Name: "child", Match: "^SAFEJOB$", Steps: []fake.ScriptStep{text("ok")}},
	}})
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	creq := h.d.Fake().RequestsFor("child")[0]
	if hasTool(creq, "execute_shell") || !hasTool(creq, "read_file") || !hasTool(creq, "send_message") ||
		!strings.Contains(creq.System, "SAFE PROMPT") {
		t.Fatalf("child tools %v", toolNames(creq))
	}
}

// agent.definitions.list, the TUI's agents picker: an observer of a
// session lists its workspace's definitions sorted by name; a user
// definition shadows the built-in of the same name; a file that does not
// parse is a diagnostic, not an error; the files are read on every call
// (no restart needed); a missing or unknown session is an error.
func TestDefinitionsListPicker(t *testing.T) {
	h := start(t)
	sid := h.session("p", "controller")
	watcher := h.d.Client(t, client.Options{ClientID: "picker"})
	if _, err := watcher.SessionAttach(h.ctx, sid, "observer"); err != nil {
		t.Fatal(err)
	}
	writeDef(t, h.userDir, "general-purpose", "My general agent.", "", "MINE")
	writeDef(t, h.userDir, "zeta", "Last by name.", "read_file", "Z")
	if err := os.WriteFile(filepath.Join(h.userDir, "broken.md"), []byte("no frontmatter here\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	defs, err := watcher.AgentDefinitions(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, d := range defs.Definitions {
		got = append(got, d.Name+"/"+d.Source)
	}
	if !slices.Equal(got, []string{"general-purpose/user", "zeta/user"}) {
		t.Fatalf("definitions %v", got)
	}
	if len(defs.Shadowed) != 1 || defs.Shadowed[0].Name != "general-purpose" || defs.Shadowed[0].Source != "builtin" {
		t.Fatalf("shadowed %+v", defs.Shadowed)
	}
	if len(defs.Diagnostics) != 1 || filepath.Base(defs.Diagnostics[0].Path) != "broken.md" || defs.Diagnostics[0].Reason == "" {
		t.Fatalf("diagnostics %+v", defs.Diagnostics)
	}
	if z := defs.Definitions[1]; z.Description != "Last by name." || !slices.Equal(z.Tools, []string{"read_file"}) || z.Path == "" {
		t.Fatalf("zeta %+v", z)
	}

	writeDef(t, h.userDir, "alpha", "Added later.", "", "A")
	defs, err = watcher.AgentDefinitions(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(defs.Definitions) != 3 || defs.Definitions[0].Name != "alpha" {
		t.Fatalf("after adding a file: %+v", defs.Definitions)
	}

	if _, err := watcher.AgentDefinitions(h.ctx, ""); rpcCode(err) != -32602 {
		t.Fatalf("missing session_id: %v", err)
	}
	if _, err := watcher.AgentDefinitions(h.ctx, "ses_does_not_exist"); rpcCode(err) != -32001 {
		t.Fatalf("unknown session: %v", err)
	}
}

// An @agent mention in the user's input (COMP-18) adds a system section
// telling the model to delegate to that agent, on every model call of
// the turn; the model's task call then runs the definition. Unknown
// names, the child's own turn (a task prompt, not user input) and a
// message from another session carrying the same text get no section.
func TestAgentMentionAsksForDelegation(t *testing.T) {
	h := start(t)
	writeDef(t, h.userDir, "reviewer", "Reviews diffs.", "", "REVIEWER PROMPT")
	args, _ := json.Marshal(map[string]any{"description": "review", "prompt": "REVIEWJOB @agent-reviewer", "subagent_type": "reviewer"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "mention", Match: "^@agent-reviewer check", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "c1", Name: "task", Args: args}), text("delegated"),
		}},
		{Name: "child", Match: "^REVIEWJOB", Steps: []fake.ScriptStep{text("reviewed")}},
		{Name: "unknown", Match: "^@agent-nobody", Steps: []fake.ScriptStep{text("plain")}},
		{Name: "relay", Match: "relay-mention", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "@agent-reviewer check the diff"), "COMPLETED")

	reqs := h.d.Fake().RequestsFor("mention")
	if len(reqs) != 2 {
		t.Fatalf("mention requests = %d", len(reqs))
	}
	for i, r := range reqs {
		if !strings.Contains(r.System, "# Requested agents") || !strings.Contains(r.System, `agent "reviewer"`) {
			t.Fatalf("request %d system lacks the mention section:\n%s", i, r.System)
		}
	}
	creq := h.d.Fake().RequestsFor("child")
	if len(creq) != 1 || !strings.Contains(creq[0].System, "REVIEWER PROMPT") || strings.Contains(creq[0].System, "# Requested agents") {
		t.Fatalf("child requests %d", len(creq))
	}

	h.waitTurn(sid, h.submit(sid, "@agent-nobody check"), "COMPLETED")
	if r := h.d.Fake().RequestsFor("unknown"); len(r) != 1 || strings.Contains(r[0].System, "# Requested agents") {
		t.Fatal("an unknown agent name added the section")
	}

	if _, err := h.c.SendMessage(h.ctx, sid, "@agent-reviewer relay-mention", client.SendMessageOptions{Wake: boolp(true)}); err != nil {
		t.Fatal(err)
	}
	h.eventually("relay turn", func() bool { return len(h.d.Fake().RequestsFor("relay")) == 1 })
	if r := h.d.Fake().RequestsFor("relay")[0]; strings.Contains(r.System, "# Requested agents") {
		t.Fatal("a message from another session added the section")
	}
}

// BG-06: agent.background moves a foreground child to the background
// (Ctrl+B): the parent's task call returns at once, the run becomes a
// background run (subagent.backgrounded), and its completion notifies
// the parent like a background spawn.
func TestAgentBackgroundMovesForegroundChild(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^fg$", Steps: []fake.ScriptStep{calls(taskCall("c1", "long review", "FGCHILD go", false)), text("moved on")}},
		{Name: "child", Match: "^FGCHILD", Steps: []fake.ScriptStep{{Text: []string{"fg result"}, Hold: "fg-child"}}},
		{Name: "notice", Match: "task_notification", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "fg")
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "fg-child"); err != nil {
		t.Fatal(err)
	}
	child := h.children(sid)[0]
	// Not a subagent: refused.
	if _, err := h.c.AgentBackground(h.ctx, sid); err == nil {
		t.Fatal("agent.background on a top-level session")
	}
	res, err := h.c.AgentBackground(h.ctx, child)
	if err != nil || !res.Backgrounded || res.Status != "running" {
		t.Fatalf("agent.background: %v %+v", err, res)
	}
	h.waitTurn(sid, tid, "COMPLETED") // the parent no longer waits
	reqs := h.d.Fake().RequestsFor("parent")
	if got := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1]); !strings.Contains(got, "moved subagent \"long review\"") || !strings.Contains(got, "to the background") {
		t.Fatalf("tool result after backgrounding: %q", got)
	}
	if ev := h.events(sid, "subagent.backgrounded"); len(ev) != 1 || payload(ev[0])["child_session_id"] != child || payload(ev[0])["call_id"] != "c1" {
		t.Fatalf("subagent.backgrounded: %v", ev)
	}
	// A second request has nothing to move.
	if res, err := h.c.AgentBackground(h.ctx, child); err != nil || res.Backgrounded {
		t.Fatalf("second agent.background: %v %+v", err, res)
	}
	h.d.Fake().Release("fg-child")
	h.eventually("the completion notice", func() bool { return len(h.d.Fake().RequestsFor("notice")) == 1 })
	c := h.events(sid, "subagent.completed")
	if len(c) != 1 || payload(c[0])["background"] != true || payload(c[0])["status"] != "completed" {
		t.Fatalf("subagent.completed: %v", c)
	}
}
