package providers

import (
	"reflect"
	"testing"
)

// Fact 15:105: a custom system prompt with a
// __SYSTEM_PROMPT_DYNAMIC_BOUNDARY__ line is cut there: the text above
// gets its own cache breakpoint and the marker is never sent.
func TestSystemPromptDynamicBoundary(t *testing.T) {
	sys := "You are a bot.\nStatic rules.\n\n" + DynamicBoundary + "\n\nToday is Monday.\n"
	req := Request{System: sys, Cache: PromptCache{On: true}}
	// A stale cut of the caller's (the loop's identity cut) gives way.
	req.SystemBlocks = IdentityBlocks(sys)

	got := SystemBreakpoints(req, LayoutPlain)
	want := []CachedSystemBlock{
		{Text: "You are a bot.\nStatic rules.", Mark: true, TTL: req.Cache.SystemTTL()},
		{Text: "\n\nToday is Monday.\n", Mark: true, TTL: req.Cache.SystemTTL()},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gateway layout:\n got %#v\nwant %#v", got, want)
	}
	got = SystemBreakpoints(req, LayoutGlobal)
	want = []CachedSystemBlock{
		{Text: "You are a bot.\nStatic rules.", Mark: true, TTL: req.Cache.SystemTTL(), Global: true},
		{Text: "Today is Monday.\n", Mark: true, TTL: req.Cache.SystemTTL()},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("first-party layout:\n got %#v\nwant %#v", got, want)
	}
	// Nothing below the marker: one block, no marker.
	req = Request{System: "Only static.\n" + DynamicBoundary + "\n", Cache: PromptCache{On: true}}
	if got := SystemBreakpoints(req, LayoutPlain); len(got) != 1 || got[0].Text != "Only static." || !got[0].Mark {
		t.Fatalf("one-sided: %#v", got)
	}
	// The marker inside a line is text.
	inline := "Say " + DynamicBoundary + " aloud."
	if _, _, ok := SplitDynamicBoundary(inline); ok {
		t.Fatal("a marker inside a line was taken as the boundary")
	}
	if got := WithoutDynamicBoundary(sys); got != "You are a bot.\nStatic rules.\n\nToday is Monday.\n" {
		t.Fatalf("WithoutDynamicBoundary = %q", got)
	}
	if got := WithoutDynamicBoundary("plain"); got != "plain" {
		t.Fatalf("plain = %q", got)
	}
}
