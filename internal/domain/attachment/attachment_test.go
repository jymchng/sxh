package attachment

import "testing"

func TestRolePermissionMatrix(t *testing.T) {
	cases := []struct {
		role             Role
		observe, control bool
		approve, isAdmin bool
	}{
		{Observer, true, false, false, false},
		{Controller, true, true, false, false},
		{Approver, true, true, true, false},
		{Admin, true, true, true, true},
	}
	for _, c := range cases {
		if c.role.CanObserve() != c.observe {
			t.Fatalf("%s observe = %v", c.role, c.role.CanObserve())
		}
		if c.role.CanControl() != c.control {
			t.Fatalf("%s control = %v", c.role, c.role.CanControl())
		}
		if c.role.CanApprove() != c.approve {
			t.Fatalf("%s approve = %v", c.role, c.role.CanApprove())
		}
		if c.role.CanAdmin() != c.isAdmin {
			t.Fatalf("%s admin = %v", c.role, c.role.CanAdmin())
		}
		if c.role.Level() < 0 {
			t.Fatalf("%s level invalid", c.role)
		}
	}
	if Role("bogus").Level() != -1 {
		t.Fatal("unknown role must have level -1")
	}
}

func TestParseRole(t *testing.T) {
	for _, r := range []Role{Observer, Controller, Approver, Admin} {
		got, err := ParseRole(string(r))
		if err != nil || got != r {
			t.Fatalf("ParseRole(%s) = %v, %v", r, got, err)
		}
	}
	if _, err := ParseRole("owner"); err == nil {
		t.Fatal("expected error for unknown role")
	}
}

func TestAttachmentLifecycle(t *testing.T) {
	a, err := New(validSessionID(), "client-1", Controller)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Active() {
		t.Fatal("new attachment must be active")
	}
	if err := a.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	a.Detach()
	if a.Active() {
		t.Fatal("detach must deactivate")
	}
	a.Detach() // idempotent
	if a.DetachedAt == nil {
		t.Fatal("detach timestamp missing")
	}
}

func TestAttachmentValidation(t *testing.T) {
	if _, err := New(validSessionID(), "c", "owner"); err == nil {
		t.Fatal("unknown role must be rejected")
	}
	a, _ := New(validSessionID(), "c", Observer)
	a.ID = "bad"
	if err := a.Validate(); err == nil {
		t.Fatal("bad attachment id must fail")
	}
	a.ID = validAttachmentID()
	a.SessionID = "ses_short"
	if err := a.Validate(); err == nil {
		t.Fatal("bad session id must fail")
	}
	a.SessionID = validSessionID()
	a.ClientID = ""
	if err := a.Validate(); err == nil {
		t.Fatal("empty client id must fail")
	}
}

const hexDigits = "0123456789abcdef01234567"

func validSessionID() string    { return "ses_" + hexDigits }
func validAttachmentID() string { return "att_" + hexDigits }
