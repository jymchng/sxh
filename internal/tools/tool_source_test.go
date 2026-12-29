package tools

import (
	"context"
	"encoding/json"
	"testing"
)

type srcTool struct {
	name string
	late []Tool
}

func (t *srcTool) Definition() Definition { return Definition{Name: t.name} }
func (t *srcTool) Execute(context.Context, json.RawMessage) (Result, error) {
	return Result{Output: t.name}, nil
}

type lateSource struct {
	srcTool
}

func (t *lateSource) LateTools() []Tool { return t.late }

// TestRegistrySource: the tools a registered Source brings later are
// found and listed; a registered name is not replaced.
func TestRegistrySource(t *testing.T) {
	r := NewRegistry()
	src := &lateSource{srcTool{name: "search"}}
	fixed := &srcTool{name: "fixed"}
	for _, x := range []Tool{src, fixed} {
		if err := r.Register(x); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Get("late"); err == nil {
		t.Fatal("late is there before it was added")
	}
	late, shadow := &srcTool{name: "late"}, &srcTool{name: "fixed"}
	src.late = []Tool{late, shadow, late}
	if got, err := r.Get("late"); err != nil || got != Tool(late) {
		t.Fatalf("Get(late) = %v, %v", got, err)
	}
	if got, _ := r.Get("fixed"); got != Tool(fixed) {
		t.Fatal("a late tool replaced a registered one")
	}
	if names := r.Names(); len(names) != 3 || names[0] != "fixed" || names[1] != "late" || names[2] != "search" {
		t.Fatalf("names = %v", names)
	}
}
