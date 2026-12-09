package commands

import (
	"reflect"
	"testing"
)

func vals(cs []Completion) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Value)
	}
	return out
}

// CMD-53: Claude Code's hdi and _xt.
func TestPrefixAndFixedCompletions(t *testing.T) {
	items := Values("red", "blue", "green", "default")
	if got := vals(FixedCompletions(items, nil, "")); !reflect.DeepEqual(got, []string{"red", "blue", "green", "default"}) {
		t.Fatalf("all: %v", got)
	}
	if got := vals(FixedCompletions(items, nil, "D")); !reflect.DeepEqual(got, []string{"default"}) {
		t.Fatalf("prefix, case ignored: %v", got)
	}
	// What was typed is a whole value: nothing is offered.
	if got := FixedCompletions(items, nil, "red"); got != nil {
		t.Fatalf("exact: %v", got)
	}
	// A second argument has no completions.
	if got := FixedCompletions(items, []string{"red"}, ""); got != nil {
		t.Fatalf("second word: %v", got)
	}
	// A value that is not final is still offered when typed in full.
	if got := vals(PrefixCompletions([]Completion{{Value: "enable"}}, "enable")); !reflect.DeepEqual(got, []string{"enable"}) {
		t.Fatalf("non-final exact: %v", got)
	}
	// Values with control or format characters are never offered.
	if got := PrefixCompletions([]Completion{{Value: "a\x1b[31m"}, {Value: "a‮"}}, "a"); got != nil {
		t.Fatalf("unsafe values offered: %v", got)
	}
}
