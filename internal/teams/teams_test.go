package teams

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// AGENT-16: the team files laid out as Claude Code 2.1.339 lays them
// out (captured: teams/session-<id8>/config.json, inboxes/<name>.json,
// "[]" once read).
func TestTeamFilesAsClaudeCode(t *testing.T) {
	if got := Name("ses_236b257d764b4572b52e02ca"); got != "session-236b257d" {
		t.Fatalf("team name %q", got)
	}
	s := New(t.TempDir())
	now := time.UnixMilli(1796860214298)
	c, err := s.Ensure("ses_236b257d764b4572b52e02ca", "/w", now)
	if err != nil {
		t.Fatal(err)
	}
	if c.LeadAgentID != "team-lead@session-236b257d" || len(c.Members) != 1 || c.Members[0].AgentType != "team-lead" ||
		c.Members[0].TmuxPaneID != "leader" || c.Members[0].BackendType != "in-process" || c.CreatedAt != now.UnixMilli() {
		t.Fatalf("config %+v", c)
	}
	if again, err := s.Ensure("ses_236b257d764b4572b52e02ca", "/other", now.Add(time.Hour)); err != nil || again.CreatedAt != c.CreatedAt {
		t.Fatalf("Ensure recreated the team: %+v %v", again, err)
	}
	if col := c.NextColor(); col != "blue" {
		t.Fatalf("first teammate colour %q", col)
	}
	c, err = s.AddMember(c.Name, Member{AgentID: AgentID("mate", c.Name), Name: "mate", AgentType: "general-purpose", Color: "blue",
		TmuxPaneID: PaneInProcess, CWD: "/w", Subscriptions: []string{}, BackendType: BackendInProces, SessionID: "ses_x"})
	if err != nil || c.NextColor() != "green" {
		t.Fatalf("add member: %v %+v", err, c)
	}
	raw, _ := os.ReadFile(s.Dir(c.Name) + "/config.json")
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc["leadSessionId"] != "ses_236b257d764b4572b52e02ca" || len(doc["members"].([]any)) != 2 {
		t.Fatalf("config.json %s", raw)
	}
	if m, ok := c.MemberBySession("ses_x"); !ok || m.Name != "mate" {
		t.Fatal("member by session")
	}

	e := NewEntry("team-lead", "", "ping", "hello", now)
	if err := s.Append(c.Name, "mate", e); err != nil {
		t.Fatal(err)
	}
	if s.Unread(c.Name, "mate") != 1 {
		t.Fatal("unread")
	}
	got, err := s.TakeUnread(c.Name, "mate")
	if err != nil || len(got) != 1 || got[0].Text != "hello" || got[0].MsgV != 1 || got[0].Type != "message" {
		t.Fatalf("take %+v %v", got, err)
	}
	if b, _ := os.ReadFile(s.InboxPath(c.Name, "mate")); strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("read inbox is %q, want []", b)
	}
	if _, err := s.RemoveMember(c.Name, "mate"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(c.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(c.Name); err != ErrNoTeam {
		t.Fatalf("deleted team loads: %v", err)
	}
}

// MSG-22: the texts the model sees, as captured from Claude Code 2.1.339.
func TestTeamTextsAsClaudeCode(t *testing.T) {
	if got := Envelope("team-lead", "", "Mate work", "parity-mate: say hi to the lead"); got !=
		"<teammate-message teammate_id=\"team-lead\" summary=\"Mate work\">\nparity-mate: say hi to the lead\n</teammate-message>" {
		t.Fatalf("envelope %q", got)
	}
	if got := Envelope("mate", "blue", "hi from mate", "mate says hi"); got !=
		"<teammate-message teammate_id=\"mate\" color=\"blue\" summary=\"hi from mate\">\nmate says hi\n</teammate-message>" {
		t.Fatalf("envelope %q", got)
	}
	at := time.Date(2026, 12, 9, 23, 50, 27, 891e6, time.UTC)
	if got := IdleNotification("mate", at, "", "mate done", ""); got !=
		`{"type":"idle_notification","from":"mate","timestamp":"2026-12-09T23:50:27.891Z","idleReason":"available","result":"mate done"}` {
		t.Fatalf("idle %s", got)
	}
	if got := IdleInterrupted("mate", at, ""); got != `{"type":"idle_notification","from":"mate","timestamp":"`+Timestamp(at)+`","idleReason":"interrupted"}` {
		t.Fatalf("interrupted: %s", got)
	}
	if got := IdleNotification("tm-researcher", at, "[to tm-critic] Forward researcher message", "researcher-done", ""); got !=
		`{"type":"idle_notification","from":"tm-researcher","timestamp":"2026-12-09T23:50:27.891Z","summary":"[to tm-critic] Forward researcher message","result":"researcher-done"}` {
		t.Fatalf("idle with summary %s", got)
	}
	if got := SendResult("team-lead", "4b81aae9", Routing{Sender: "mate", SenderColor: "blue", Target: "@team-lead", TargetColor: "red", Summary: "hi from mate", Content: "mate says hi"}); got !=
		`{"success":true,"message":"Message sent to team-lead's inbox. If team-lead is busy, it will not see this message until its current turn ends.","msg_id":"4b81aae9","routing":{"sender":"mate","senderColor":"blue","target":"@team-lead","targetColor":"red","summary":"hi from mate","content":"mate says hi"}}` {
		t.Fatalf("send result %s", got)
	}
	id := ShutdownRequestID("mate", time.UnixMilli(1796860608395))
	if id != "shutdown-1796860608395@mate" {
		t.Fatalf("request id %q", id)
	}
	frame := ShutdownRequest(id, "all done", time.Date(2026, 12, 9, 23, 56, 48, 395e6, time.UTC))
	if frame != `{"type":"shutdown_request","requestId":"shutdown-1796860608395@mate","from":"team-lead","reason":"all done","timestamp":"2026-12-09T23:56:48.395Z"}` {
		t.Fatalf("shutdown frame %s", frame)
	}
	want := "<teammate-message teammate_id=\"team-lead\">\n" + frame + "\n\nThis is a shutdown request. To approve it, call SendMessage with exactly this input, where \"message\" is a JSON object rather than a string: {\"to\":\"team-lead\",\"message\":{\"type\":\"shutdown_response\",\"request_id\":\"shutdown-1796860608395@mate\",\"approve\":true}}. Approving ends your process; a plain-text acknowledgment does not shut you down. To decline, for example because you're mid-task, send the same input with \"approve\": false and a \"reason\".\n</teammate-message>"
	if got := EntryEnvelope(Entry{From: "team-lead", Text: frame}); got != want {
		t.Fatalf("shutdown envelope\n%s\nwant\n%s", got, want)
	}
	if got := Result(false, ShutdownUnknownRequest, "request_id", "bogus"); got !=
		`{"success":false,"message":"No shutdown request with that ID from your team lead has reached this session, so nothing was done and you keep running. If your team lead asked you to shut down, reply with the requestId copied exactly from its message.","request_id":"bogus"}` {
		t.Fatalf("result %s", got)
	}
	if got := RoutingContent("team-msg-3 from lead: reply with the word pong3 to me now"); got != "team-msg-3 from lead: reply with the word pong3 t…" {
		t.Fatalf("routing content %q", got)
	}
}

// Claude Code 2.1.337's plan approval frames (bundle `$ci`, `Uci`,
// ExitPlanMode's call, `_n`/`bn`, `ymo`): field names and order, the
// request id, and the texts a teammate's model reads.
func TestPlanFrames(t *testing.T) {
	now := time.UnixMilli(1797122431290).UTC()
	id := PlanRequestID("mate", "session-0868cf66", now)
	if id != "plan_approval-1797122431290@mate@session-0868cf66" {
		t.Fatalf("request id %q", id)
	}
	req := PlanRequest("mate", "/p/plan.md", "# Plan\n1. <go>", id, now)
	if want := `{"type":"plan_approval_request","from":"mate","timestamp":"` + Timestamp(now) + `","planFilePath":"/p/plan.md","planContent":"# Plan\n1. <go>","requestId":"` + id + `"}`; req != want {
		t.Fatalf("request frame\n got %s\nwant %s", req, want)
	}
	p, ok := ParseProtocol(req)
	if !ok || p.Type != "plan_approval_request" || p.PlanContent != "# Plan\n1. <go>" || p.PlanFilePath != "/p/plan.md" || p.RequestID != id || p.From != "mate" {
		t.Fatalf("parsed request %+v", p)
	}
	digest := PlanDigest("# Plan\n1. <go>")
	if len(digest) != 64 {
		t.Fatalf("digest %q", digest)
	}
	ok1 := PlanResponse(id, true, "", "acceptEdits", digest, now)
	if want := `{"type":"plan_approval_response","requestId":"` + id + `","approved":true,"timestamp":"` + Timestamp(now) + `","permissionMode":"acceptEdits","planDigest":"` + digest + `"}`; ok1 != want {
		t.Fatalf("approval frame\n got %s\nwant %s", ok1, want)
	}
	no := PlanResponse(id, false, "add tests", "", "", now)
	if want := `{"type":"plan_approval_response","requestId":"` + id + `","approved":false,"feedback":"add tests","timestamp":"` + Timestamp(now) + `"}`; no != want {
		t.Fatalf("rejection frame\n got %s\nwant %s", no, want)
	}
	if p, ok := ParseProtocol(no); !ok || p.Approved == nil || *p.Approved || p.Feedback != "add tests" {
		t.Fatalf("parsed rejection %+v", p)
	}
	for _, c := range []struct {
		approved bool
		feedback string
		want     string
	}{
		{true, "", "[Plan Approved] You can now proceed with implementation"},
		{true, "go ahead", "[Plan Approved] go ahead"},
		{false, "", "[Plan Rejected] Please revise your plan"},
		{false, "add tests", "[Plan Rejected] add tests"},
	} {
		got := PlanVerdict(c.approved, c.feedback)
		if got != c.want {
			t.Fatalf("verdict %q, want %q", got, c.want)
		}
		if a, fb, ok := ParsePlanVerdict(got); !ok || a != c.approved || fb != c.feedback {
			t.Fatalf("parse %q: %v %q %v", got, a, fb, ok)
		}
	}
	long := PlanVerdict(false, strings.Repeat("x", PlanFeedbackMax+10))
	if !strings.HasSuffix(long, "\n[truncated]") || len(long) != len("[Plan Rejected] ")+PlanFeedbackMax+len("\n[truncated]") {
		t.Fatalf("long feedback: %d bytes", len(long))
	}
	if _, _, ok := ParsePlanVerdict("hello"); ok {
		t.Fatalf("plain text parsed as a verdict")
	}
}

// The frames the harness writes for tasks and a teammate's end, and
// the refusal of the same frames as a member's plain text (Claude Code
// 2.1.337).
func TestTaskAndTerminationFrames(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 11, 12, 345e6, time.UTC)
	if got, want := TaskAssignment("3", "S", "D", "team-lead", now), `{"type":"task_assignment","taskId":"3","subject":"S","description":"D","assignedBy":"team-lead","timestamp":"2026-12-13T10:11:12.345Z"}`; got != want {
		t.Fatalf("task_assignment\n got %s\nwant %s", got, want)
	}
	if got := TerminatedMessage("mate", false, nil); got != "mate has shut down." {
		t.Fatalf("no tasks: %q", got)
	}
	if got := TerminatedMessage("mate", true, nil); got != "mate was terminated." {
		t.Fatalf("terminated: %q", got)
	}
	want := `mate has shut down. 2 task(s) were unassigned: #1 "A", #4 "B \"q\"". Use TaskList to check availability and TaskUpdate with owner to reassign them to idle teammates.`
	if got := TerminatedMessage("mate", false, []TaskRef{{"1", "A"}, {"4", `B "q"`}}); got != want {
		t.Fatalf("with tasks\n got %s\nwant %s", got, want)
	}
	frame := TeammateTerminated("mate has shut down.")
	if frame != `{"type":"teammate_terminated","message":"mate has shut down."}` || !IsTeammateTerminated(frame) || IsTeammateTerminated("mate has shut down.") {
		t.Fatalf("teammate_terminated frame %s", frame)
	}
	for text, want := range map[string]string{
		"hello":                                 "",
		`{"type":"note"}`:                       "",
		`{"type":5}`:                            "",
		`["task_assignment"]`:                   "",
		` {"type":"idle_notification"} `:        TextIsLifecycleFrame,
		`{"type":"teammate_terminated"}`:        TextIsLifecycleFrame,
		`{"type":"task_assignment"}`:            TextIsLifecycleFrame,
		`{"type":"task_completed"}`:             TextIsLifecycleFrame,
		`{"type":"shutdown_rejected"}`:          TextIsLifecycleFrame,
		`{"type":"shutdown_approved"}`:          TextIsProtocolFrame,
		`{"type":"plan_approval_response"}`:     TextIsProtocolFrame,
		`{"type":"team_permission_update"}`:     TextIsProtocolFrame,
		`{"type":"sandbox_permission_request"}`: TextIsProtocolFrame,
	} {
		if got := FrameRefusal(text); got != want {
			t.Errorf("FrameRefusal(%q) = %q, want %q", text, got, want)
		}
	}
}
