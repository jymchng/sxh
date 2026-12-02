package permission

import (
	"testing"
	"time"
)

const hexDigits = "0123456789abcdef01234567"

func validSessionID() string { return "ses_" + hexDigits }
func validTurnID() string    { return "trn_" + hexDigits }

func TestApprovalLifecycle(t *testing.T) {
	r := NewRequest(validSessionID(), validTurnID(), "execute_shell", "execute", "ls -la", "agent", time.Minute)
	if r.State != Pending || r.Expired(time.Now()) {
		t.Fatalf("new request wrong: state=%s expired=%v", r.State, r.Expired(time.Now()))
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}

	if err := r.Resolve(Approved, "approver-1", "looks fine"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if r.ResolvedAt == nil || r.ResolvedBy != "approver-1" {
		t.Fatal("resolution bookkeeping missing")
	}
	// Duplicate decision must be rejected (double approval protection).
	if err := r.Resolve(Denied, "approver-2", ""); err == nil {
		t.Fatal("duplicate decision must fail")
	}
	if r.State != Approved {
		t.Fatal("state must remain first decision")
	}
}

func TestApprovalDenyExpireCancel(t *testing.T) {
	mk := func() *Request {
		return NewRequest(validSessionID(), validTurnID(), "write_file", "write", "/tmp/x", "agent", time.Minute)
	}
	for _, to := range []State{Denied, Expired, Cancelled} {
		r := mk()
		if err := r.Resolve(to, "svc", ""); err != nil {
			t.Fatalf("pending -> %s: %v", to, err)
		}
		if !r.State.Terminal() {
			t.Fatalf("%s must be terminal", to)
		}
	}
}

func TestApprovalExpiry(t *testing.T) {
	r := NewRequest(validSessionID(), validTurnID(), "t", "op", "res", "agent", -time.Second)
	if !r.Expired(time.Now()) {
		t.Fatal("negative ttl must be expired immediately")
	}
	if err := r.Resolve(Expired, "system", "timeout"); err != nil {
		t.Fatal(err)
	}
	// Expired approvals cannot be approved afterwards (late decision race).
	if err := r.Resolve(Approved, "late-approver", ""); err == nil {
		t.Fatal("approval after expiry must fail")
	}
}

func TestParseStateAndValidation(t *testing.T) {
	for _, st := range []State{Pending, Approved, Denied, Expired, Cancelled} {
		got, err := ParseState(st.String())
		if err != nil || got != st {
			t.Fatalf("ParseState(%s) = %v, %v", st, got, err)
		}
	}
	if _, err := ParseState("bogus"); err == nil {
		t.Fatal("expected error")
	}
	if Pending.String() != "PENDING" {
		t.Fatal("state rendering")
	}
	r := NewRequest(validSessionID(), validTurnID(), "tool", "op", "res", "a", time.Minute)
	r.ID = "bad"
	if err := r.Validate(); err == nil {
		t.Fatal("bad id must fail")
	}
	r.ID = "apr_" + hexDigits
	r.SessionID = "ses_short"
	if err := r.Validate(); err == nil {
		t.Fatal("bad session id must fail")
	}
	r.SessionID = validSessionID()
	r.Tool = ""
	if err := r.Validate(); err == nil {
		t.Fatal("empty tool must fail")
	}
	r.Tool = "t"
	r.Operation = ""
	if err := r.Validate(); err == nil {
		t.Fatal("empty operation must fail")
	}
}
