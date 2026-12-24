package teammode

import "testing"

// Claude Code 2.1.337 (bundle functions Wy, Bzn, ZVs, Jto): the mode in
// force of a teammate under each lead mode.
func TestEffective(t *testing.T) {
	for _, c := range []struct {
		own, lead string
		picked    bool
		want      string
	}{
		{Default, Default, false, Default},
		{AcceptEdits, Default, false, AcceptEdits}, // default is not followed
		{Bypass, Plan, false, Bypass},              // nor plan
		{AcceptEdits, DontAsk, false, AcceptEdits}, // nor dontAsk
		{Default, AcceptEdits, false, AcceptEdits},
		{Default, Auto, false, Auto},
		{Default, Bypass, false, Bypass},
		{Bypass, AcceptEdits, false, AcceptEdits}, // not picked: the lead's, even when it is less
		{Plan, Bypass, false, Plan},               // a planning teammate keeps planning
		{Plan, Bypass, true, Plan},
		{Default, Bypass, true, Default}, // picked and within the lead's
		{AcceptEdits, Bypass, true, AcceptEdits},
		{Auto, Bypass, true, Auto},
		{Bypass, AcceptEdits, true, AcceptEdits}, // picked but more than the lead's
		{AcceptEdits, Auto, true, Auto},          // acceptEdits is not within auto
		{Default, Auto, true, Default},
		{"", Bypass, false, Bypass},
		{"manual", "", true, Default},
	} {
		if got := Effective(c.own, c.lead, c.picked); got != c.want {
			t.Errorf("Effective(%q, %q, %v) = %q, want %q", c.own, c.lead, c.picked, got, c.want)
		}
	}
}

func TestPicked(t *testing.T) {
	if !Picked(Plan, Plan) || !Picked(Default, Bypass) || Picked(Bypass, Bypass) || Picked("", Default) {
		t.Fatal("picked: plan always, else when the choice is not the lead's mode")
	}
}

// cycle is the plain Shift+Tab cycle with bypass and auto offered.
func cycle(m string) string {
	switch m {
	case Default:
		return AcceptEdits
	case AcceptEdits:
		return Plan
	case Plan:
		return Bypass
	case Bypass:
		return Auto
	}
	return Default
}

// Claude Code's via: steps that would not hold are skipped.
func TestNext(t *testing.T) {
	for _, c := range []struct{ cur, lead, want string }{
		{Default, Default, AcceptEdits}, // a lead that is not followed: the plain cycle
		{AcceptEdits, Default, Plan},
		{Plan, Plan, Bypass},
		{AcceptEdits, AcceptEdits, Plan},
		{Plan, AcceptEdits, Default}, // bypass and auto would not hold under acceptEdits
		{Default, AcceptEdits, AcceptEdits},
		{Bypass, Bypass, Auto},
		{Auto, Bypass, Default},
		{Plan, Auto, Auto}, // bypass would not hold under auto
		{Default, Auto, Plan},
		{Auto, Auto, Default},
	} {
		if got := Next(c.cur, c.lead, cycle); got != c.want {
			t.Errorf("Next(%q, lead %q) = %q, want %q", c.cur, c.lead, got, c.want)
		}
	}
	// A cycle that never moves gives the lead's mode.
	if got := Next(Default, Bypass, func(m string) string { return m }); got != Bypass {
		t.Errorf("a cycle that stays: %q", got)
	}
}

// Claude Code's plan approval (JYl): a picked mode limits the grant.
func TestApproved(t *testing.T) {
	for _, c := range []struct {
		own, granted string
		picked       bool
		want         string
	}{
		{Plan, Bypass, false, Bypass},
		{Plan, Default, false, Default},
		{Plan, Bypass, true, Default}, // a person put it in plan mode: it asks again
		{Plan, Default, true, Default},
		{AcceptEdits, Bypass, true, AcceptEdits},
		{Bypass, AcceptEdits, true, AcceptEdits},
		{AcceptEdits, Auto, true, AcceptEdits}, // neither is within the other: its own
	} {
		if got := Approved(c.own, c.granted, c.picked); got != c.want {
			t.Errorf("Approved(%q, %q, %v) = %q, want %q", c.own, c.granted, c.picked, got, c.want)
		}
	}
}

func TestChange(t *testing.T) {
	cfg := map[string]string{KeyLead: Bypass, KeyOwn: Default}
	changed := map[string]any{}
	if got := Change(cfg, AcceptEdits, changed); got != AcceptEdits || cfg[KeyOwn] != AcceptEdits || cfg[KeyPicked] != "true" {
		t.Fatalf("a mode within the lead's holds: %q %v", got, cfg)
	}
	if changed[KeyOwn] != AcceptEdits || changed[KeyPicked] != "true" {
		t.Fatalf("changed %v", changed)
	}
	if got := Change(cfg, Bypass, nil); got != Bypass || cfg[KeyPicked] != "" {
		t.Fatalf("the lead's own mode is not a pick: %q %v", got, cfg)
	}
	cfg[KeyLead] = AcceptEdits
	if got := Change(cfg, Bypass, nil); got != AcceptEdits || cfg[KeyOwn] != Bypass || cfg[KeyPicked] != "true" {
		t.Fatalf("more than the lead's does not hold: %q %v", got, cfg)
	}
	if Held(cfg) {
		t.Fatal("held outside plan mode")
	}
	Change(cfg, Plan, nil)
	if !Held(cfg) {
		t.Fatal("a person's plan mode holds the teammate's plans")
	}
}
