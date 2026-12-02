package lifecycle

import "testing"

func TestCanTransition(t *testing.T) {
	valid := [][2]State{
		{Created, Starting}, {Created, Failed}, {Created, Stopping},
		{Starting, Running}, {Starting, Failed}, {Starting, Stopping},
		{Running, Stopping}, {Running, Failed}, {Running, Restarting},
		{Restarting, Running}, {Restarting, Failed}, {Restarting, Stopping},
		{Stopping, Stopped}, {Stopping, Failed},
		{Failed, Restarting}, {Failed, Stopping}, {Failed, Stopped},
	}
	for _, pair := range valid {
		if !CanTransition(pair[0], pair[1]) {
			t.Fatalf("%s -> %s must be valid", pair[0], pair[1])
		}
	}
	invalid := [][2]State{
		{Created, Running}, {Stopped, Running}, {Stopped, Failed},
		{Failed, Running}, {Running, Created}, {Stopped, Restarting},
		{Running, Created},
	}
	for _, pair := range invalid {
		if CanTransition(pair[0], pair[1]) {
			t.Fatalf("%s -> %s must be invalid", pair[0], pair[1])
		}
	}
}

func TestTerminalStates(t *testing.T) {
	if !Stopped.Terminal() || !Failed.Terminal() {
		t.Fatal("Stopped and Failed must be terminal")
	}
	for _, s := range []State{Created, Starting, Running, Stopping, Restarting} {
		if s.Terminal() {
			t.Fatalf("%s must not be terminal", s)
		}
	}
}

func TestStringAndParse(t *testing.T) {
	all := []State{Created, Starting, Running, Stopping, Stopped, Failed, Restarting}
	for _, s := range all {
		parsed, err := ParseState(s.String())
		if err != nil || parsed != s {
			t.Fatalf("round trip %s: %v %v", s.String(), parsed, err)
		}
	}
	if _, err := ParseState("ZOMBIE"); err == nil {
		t.Fatal("unknown state must not parse")
	}
	if State(99).String() != "State(99)" {
		t.Fatal("unknown state string rendering wrong")
	}
}

func TestTransitionsFromSnapshot(t *testing.T) {
	got := TransitionsFrom(Running)
	if len(got) != 3 {
		t.Fatalf("Running transitions = %v", got)
	}
	got[0] = Created // mutating the copy must not affect the table
	if !CanTransition(Running, Stopping) {
		t.Fatal("table must be immutable from returned slice")
	}
}
