package state

import (
	"encoding/json"
	"testing"
	"time"
)

func TestApprovalLinkByCallID(t *testing.T) {
	s := toolSession(t)
	rev := s.Item("i2").Rev
	ch := s.Apply(durable(15, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash",
		"operation": "execute", "resource": "rm -rf build", "call_id": "c2", "summary": "Run rm", "kind": "shell",
		"scopes": []string{"once", "session"}, "input": obj{"command": "rm -rf build"}}))
	if !ch.Approvals || len(ch.Items) != 1 || ch.Items[0] != "i2" || s.Item("i2").Rev == rev {
		t.Errorf("change = %+v", ch)
	}
	a := s.Approval("a1")
	if a == nil || !a.Pending() || a.CallID != "c2" || a.SessionID != "ses_1" || a.Tool != "bash" || a.Operation != "execute" ||
		a.Resource != "rm -rf build" || a.Summary != "Run rm" || a.Kind != "shell" || len(a.Scopes) != 2 ||
		string(a.Input) != `{"command":"rm -rf build"}` || !a.CreatedAt.Equal(at(15)) || a.ResolvedAt != nil {
		t.Fatalf("approval = %+v", a)
	}
	if ts := s.Tool("c2"); ts == nil || ts.ApprovalID != "a1" {
		t.Errorf("tool not linked: %+v", ts)
	}
	if p := s.PendingApprovals(); len(p) != 1 || p[0] != a {
		t.Errorf("PendingApprovals = %+v", p)
	}
}

func TestApprovalLinkLatestOpenCall(t *testing.T) {
	// No call_id: the newest bash call without a result.
	s := toolSession(t)
	s.Apply(durable(15, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash"}))
	if a := s.Approval("a1"); a.CallID != "c2" || s.Tool("c2").ApprovalID != "a1" {
		t.Errorf("linked to %q, want c2", a.CallID)
	}

	// c2 already has a result: the approval belongs to c1.
	s = toolSession(t)
	s.Apply(withItem(durable(15, "message.created", obj{"item_id": "r2"}), resultItem("r2", "t1", 4, "c2", "ok")))
	s.Apply(durable(16, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash"}))
	if a := s.Approval("a1"); a.CallID != "c1" || s.Tool("c1").ApprovalID != "a1" {
		t.Errorf("linked to %q, want c1", a.CallID)
	}

	// Another tool's newer call is never chosen; a tool with no call stays unlinked.
	s.Apply(durable(17, "permission.requested", obj{"approval_id": "a2", "turn_id": "t1", "tool": "edit"}))
	if a := s.Approval("a2"); a.CallID != "c3" {
		t.Errorf("edit approval linked to %q", a.CallID)
	}
	s.Apply(durable(18, "permission.requested", obj{"approval_id": "a3", "turn_id": "t1", "tool": "web_fetch"}))
	if a := s.Approval("a3"); a.CallID != "" {
		t.Errorf("web_fetch approval linked to %q", a.CallID)
	}
}

func TestApprovalBeforeItsCall(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.Apply(durable(12, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash", "call_id": "c1"}))
	s.Apply(durable(13, "permission.requested", obj{"approval_id": "a2", "turn_id": "t1", "tool": "edit"}))
	if s.Tool("c1") != nil {
		t.Fatal("tool state before the call exists")
	}
	s.Apply(withItem(durable(14, "message.created", obj{"item_id": "i1"}), callItem("i1", "t1", 1, "c1", "bash")))
	if ts := s.Tool("c1"); ts == nil || ts.ApprovalID != "a1" {
		t.Errorf("late call not linked by call_id: %+v", ts)
	}
	s.Apply(withItem(durable(15, "message.created", obj{"item_id": "i2"}), callItem("i2", "t1", 2, "c2", "edit")))
	if ts := s.Tool("c2"); ts == nil || ts.ApprovalID != "a2" || s.Approval("a2").CallID != "c2" {
		t.Errorf("late call not linked by tool: %+v %+v", ts, s.Approval("a2"))
	}
}

func TestApprovalDecisions(t *testing.T) {
	cases := []struct {
		typ     string
		payload obj
		state   string
		by      string
		note    string
	}{
		{"permission.approved", obj{"approval_id": "a1", "resolved_by": "cli:ana", "note": "looks fine"}, ApprovalApproved, "cli:ana", "looks fine"},
		{"permission.denied", obj{"approval_id": "a1", "resolved_by": "web:bo", "resolution_note": "too risky"}, ApprovalDenied, "web:bo", "too risky"},
		{"permission.expired", obj{"approval_id": "a1"}, ApprovalExpired, "", ""},
		{"permission.cancelled", obj{"approval_id": "a1", "note": "turn interrupted"}, ApprovalCancelled, "", "turn interrupted"},
		// CANCELLED reported as permission.expired (audit §1.4).
		{"permission.expired", obj{"approval_id": "a1", "state": ApprovalCancelled}, ApprovalCancelled, "", ""},
	}
	for _, c := range cases {
		t.Run(c.typ+"/"+c.state, func(t *testing.T) {
			s := toolSession(t)
			s.Apply(durable(15, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash", "call_id": "c1",
				"resource": "make", "input": obj{"command": "make"}, "expires_at": at(600).UnixNano()}))
			rev := s.Item("i1").Rev
			ch := s.Apply(durable(16, c.typ, c.payload))
			a := s.Approval("a1")
			if a.State != c.state || a.ResolvedBy != c.by || a.ResolutionNote != c.note || a.Pending() {
				t.Errorf("approval = %+v", a)
			}
			if a.ResolvedAt == nil || !a.ResolvedAt.Equal(at(16)) || !a.UpdatedAt.Equal(at(16)) || !a.CreatedAt.Equal(at(15)) {
				t.Errorf("times: created=%v updated=%v resolved=%s", a.CreatedAt, a.UpdatedAt, tp(a.ResolvedAt))
			}
			// The decision event carries none of the request's details: they survive.
			if a.Tool != "bash" || a.CallID != "c1" || a.Resource != "make" || string(a.Input) != `{"command":"make"}` || !a.ExpiresAt.Equal(at(600)) {
				t.Errorf("request details lost: %+v", a)
			}
			if !ch.Approvals || len(ch.Items) != 1 || s.Item("i1").Rev == rev {
				t.Errorf("change = %+v", ch)
			}
			if len(s.PendingApprovals()) != 0 {
				t.Error("decided approval still pending")
			}
		})
	}
}

func TestDecidedApprovalNeverReopens(t *testing.T) {
	s := toolSession(t)
	s.Apply(durable(15, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash", "call_id": "c1"}))
	s.Apply(durable(16, "permission.denied", obj{"approval_id": "a1", "resolved_by": "cli"}))
	before := *s.Approval("a1")
	// permission.requested is republished when the daemon restarts.
	ch := s.Apply(durable(17, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash", "call_id": "c1", "state": ApprovalPending}))
	a := s.Approval("a1")
	if ch.Any() || a.State != ApprovalDenied || a.Pending() || a.ResolvedBy != "cli" || !a.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("reopened: %+v (change %+v)", a, ch)
	}
	// A fetched record claiming PENDING does not reopen it either.
	e := durable(18, "permission.requested", obj{"approval_id": "a1"})
	e.Approval = &Approval{ID: "a1", State: ApprovalPending, Tool: "bash"}
	if s.Apply(e); s.Approval("a1").State != ApprovalDenied {
		t.Errorf("fetched pending record reopened it: %+v", s.Approval("a1"))
	}
	// The first decision wins: a stray expiry does not rewrite it.
	if s.Apply(durable(19, "permission.expired", obj{"approval_id": "a1"})); s.Approval("a1").State != ApprovalDenied {
		t.Errorf("expiry rewrote the decision: %+v", s.Approval("a1"))
	}
}

func TestApprovalExpiresAt(t *testing.T) {
	deadline := time.Date(2026, 5, 6, 8, 0, 0, 123456789, time.UTC)
	cases := []struct {
		name string
		raw  any
		want time.Time
	}{
		{"unix nanos", deadline.UnixNano(), deadline},
		{"rfc3339", deadline.Format(time.RFC3339Nano), deadline},
		{"rfc3339 offset", deadline.In(time.FixedZone("x", 2*3600)).Format(time.RFC3339), deadline.Truncate(time.Second)},
		{"null", nil, time.Time{}},
		{"zero", 0, time.Time{}},
		{"garbage", "next tuesday", time.Time{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := loaded(t, 10)
			s.Apply(durable(11, "permission.requested", obj{"approval_id": "a1", "tool": "bash", "expires_at": c.raw}))
			if got := s.Approval("a1").ExpiresAt; !got.Equal(c.want) {
				t.Errorf("ExpiresAt = %v, want %v", got, c.want)
			}
		})
	}
	// parseTimeish directly, including an absent field.
	if got := parseTimeish(nil); !got.IsZero() {
		t.Errorf("parseTimeish(nil) = %v", got)
	}
	if got := parseTimeish(json.RawMessage(`1700000000000000000`)); !got.Equal(time.Unix(0, 1700000000000000000)) || got.Location() != time.UTC {
		t.Errorf("parseTimeish(nanos) = %v", got)
	}
	// A later event without expires_at keeps the known deadline.
	s := loaded(t, 10)
	s.Apply(durable(11, "permission.requested", obj{"approval_id": "a1", "tool": "bash", "expires_at": deadline.UnixNano()}))
	s.Apply(durable(12, "permission.approved", obj{"approval_id": "a1"}))
	if got := s.Approval("a1").ExpiresAt; !got.Equal(deadline) {
		t.Errorf("deadline lost on decision: %v", got)
	}
}

func TestApprovalResolvedAtNeedsATime(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "permission.requested", obj{"approval_id": "a1", "tool": "bash"}))
	// A decision with neither a server time nor a receive time must not
	// record the zero time (it rendered as "12:53 AM").
	e := durable(12, "permission.approved", obj{"approval_id": "a1"})
	e.OccurredAt = time.Time{}
	s.Apply(e)
	if a := s.Approval("a1"); a.State != ApprovalApproved || a.ResolvedAt != nil {
		t.Errorf("approval = %+v resolved=%s", a, tp(a.ResolvedAt))
	}
	// With only a receive time, that is used.
	s.Apply(durable(13, "permission.requested", obj{"approval_id": "a2", "tool": "bash"}))
	e = durable(14, "permission.denied", obj{"approval_id": "a2"})
	e.OccurredAt, e.Received = time.Time{}, at(99)
	s.Apply(e)
	if a := s.Approval("a2"); a.ResolvedAt == nil || !a.ResolvedAt.Equal(at(99)) {
		t.Errorf("resolved = %s, want receive time", tp(a.ResolvedAt))
	}
}

func TestApprovalFetchedRecord(t *testing.T) {
	s := toolSession(t)
	e := durable(15, "permission.requested", obj{"approval_id": "a1", "summary": "payload summary"})
	e.Approval = &Approval{ID: "a1", SessionID: "ses_1", TurnID: "t1", Tool: "bash", Resource: "ls -la", State: ApprovalPending,
		RequestedBy: "agent", CallID: "c1", CreatedAt: at(3), Input: json.RawMessage(`{"command":"ls -la"}`)}
	s.Apply(e)
	a := s.Approval("a1")
	if a.Resource != "ls -la" || a.RequestedBy != "agent" || a.Summary != "payload summary" || !a.CreatedAt.Equal(at(3)) || s.Tool("c1").ApprovalID != "a1" {
		t.Errorf("approval from record = %+v", a)
	}
	// Events without an id are ignored.
	if ch := s.Apply(durable(16, "permission.approved", obj{})); ch.Any() {
		t.Errorf("no id = %+v", ch)
	}
}

func TestPendingApprovalsOrder(t *testing.T) {
	s := loaded(t, 10)
	for i, id := range []string{"a3", "a1", "a2"} {
		s.Apply(durable(int64(11+i), "permission.requested", obj{"approval_id": id, "tool": "bash"}))
	}
	s.Apply(durable(14, "permission.approved", obj{"approval_id": "a1"}))
	p := s.PendingApprovals()
	if len(p) != 2 || p[0].ID != "a3" || p[1].ID != "a2" {
		t.Errorf("PendingApprovals = %v", p)
	}
	var nilA *Approval
	if nilA.Pending() {
		t.Error("nil approval pending")
	}
}
