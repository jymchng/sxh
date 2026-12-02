package session

import (
	"testing"

	"github.com/sxh-io/sxh/internal/domain"
)

func TestValidTransitions(t *testing.T) {
	cases := []struct{ from, to Status }{
		{Created, Active}, {Created, Failed}, {Created, Archived},
		{Active, Idle}, {Active, Paused}, {Active, Interrupted},
		{Active, Completed}, {Active, Failed}, {Active, Archived},
		{Idle, Active}, {Idle, Paused}, {Idle, Completed}, {Idle, Failed}, {Idle, Archived},
		{Paused, Active}, {Paused, Interrupted}, {Paused, Failed}, {Paused, Archived},
		{Interrupted, Active}, {Interrupted, Failed}, {Interrupted, Archived},
		{Completed, Archived}, {Failed, Archived},
	}
	for _, c := range cases {
		s := &Session{Status: c.from, Version: 1}
		if err := s.Transition(c.to); err != nil {
			t.Fatalf("%s -> %s: unexpected error %v", c.from, c.to, err)
		}
		if s.Status != c.to {
			t.Fatalf("status not applied: %s -> %s", c.from, c.to)
		}
		if s.Version != 2 {
			t.Fatalf("version not bumped: %d", s.Version)
		}
	}
}

func TestInvalidTransitions(t *testing.T) {
	cases := []struct{ from, to Status }{
		{Created, Created}, {Created, Idle}, {Created, Paused}, {Created, Interrupted},
		{Created, Completed}, {Active, Created}, {Idle, Created}, {Idle, Interrupted},
		{Paused, Idle}, {Paused, Completed}, {Interrupted, Idle}, {Interrupted, Paused},
		{Completed, Active}, {Completed, Failed}, {Failed, Active}, {Failed, Completed},
		{Archived, Active}, {Archived, Failed}, {Archived, Archived},
	}
	for _, c := range cases {
		s := &Session{Status: c.from, Version: 3}
		if err := s.Transition(c.to); err == nil {
			t.Fatalf("%s -> %s must be invalid", c.from, c.to)
		}
		if s.Version != 3 || s.Status != c.from {
			t.Fatal("failed transition must not mutate the session")
		}
	}
}

func TestTerminalStates(t *testing.T) {
	if !Archived.Terminal() {
		t.Fatal("ARCHIVED must be terminal")
	}
	for _, st := range []Status{Created, Active, Idle, Paused, Interrupted, Completed, Failed} {
		if st.Terminal() {
			t.Fatalf("%s must not be terminal", st)
		}
	}
	for _, st := range []Status{Active, Idle} {
		if !st.Running() {
			t.Fatalf("%s must accept work", st)
		}
	}
	for _, st := range []Status{Created, Paused, Interrupted, Completed, Failed, Archived} {
		if st.Running() {
			t.Fatalf("%s must not accept work", st)
		}
	}
	_ = TransitionsFrom(Active)
	if Active.String() != "ACTIVE" || Idle.String() != "IDLE" {
		t.Fatal("status string rendering")
	}
}

func TestParseStatus(t *testing.T) {
	for _, st := range []Status{Created, Active, Idle, Paused, Interrupted, Completed, Failed, Archived} {
		got, err := ParseStatus(st.String())
		if err != nil || got != st {
			t.Fatalf("ParseStatus(%s) = %v, %v", st, got, err)
		}
	}
	if _, err := ParseStatus("bogus"); err == nil {
		t.Fatal("expected error for unknown status")
	}
}

func TestValidateAndClone(t *testing.T) {
	s := New("demo", "/tmp/ws")
	if err := s.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := domain.ValidID(domain.PrefixSession, s.ID); err != nil {
		t.Fatalf("generated id invalid: %v", err)
	}
	clone := s.Clone()
	clone.Metadata["k"] = "v"
	if _, ok := s.Metadata["k"]; ok {
		t.Fatal("clone must deep-copy maps")
	}
	empty := &Session{ID: s.ID}
	if err := empty.Validate(); err == nil {
		t.Fatal("missing name must fail validation")
	}
	noWS := &Session{ID: s.ID, Name: "n"}
	if err := noWS.Validate(); err == nil {
		t.Fatal("missing workspace must fail validation")
	}
	badV := &Session{ID: s.ID, Name: "n", WorkspacePath: "/w", Version: 0}
	if err := badV.Validate(); err == nil {
		t.Fatal("version 0 must fail validation")
	}
	badID := New("n", "/w")
	badID.ID = "nope"
	if err := badID.Validate(); err == nil {
		t.Fatal("malformed id must fail validation")
	}
}

func TestConfigRoundTrip(t *testing.T) {
	s := New("demo", "/tmp/ws")
	s.Config["model"] = "fake"
	raw, err := s.MarshalConfig()
	if err != nil {
		t.Fatal(err)
	}
	got := UnmarshalConfig(raw)
	if got["model"] != "fake" {
		t.Fatalf("config round trip broken: %v", got)
	}
	if got := UnmarshalConfig(""); len(got) != 0 {
		t.Fatal("empty config must decode to empty map")
	}
}
