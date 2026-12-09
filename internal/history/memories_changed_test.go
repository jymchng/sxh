package history

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// MEM-16: the compaction record lists the memory files the compacted
// part wrote (Write: saved, Edit: updated), once each; other writes,
// failed calls and reads are left out.
func TestMemoriesChanged(t *testing.T) {
	var items []conversation.Item
	add := func(it *conversation.Item, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, *it)
	}
	call := func(id, name, path string) {
		args, _ := json.Marshal(map[string]any{"file_path": path})
		add(conversation.NewToolCall("s", "t", id, name, args))
	}
	result := func(id, memory string, isError bool) {
		out, _ := json.Marshal(map[string]any{"output": "ok", "data": map[string]any{"memory": memory}})
		add(conversation.NewToolResult("s", "t", id, out, isError))
	}
	call("c1", "Write", "/m/feedback_tests.md")
	result("c1", "write", false)
	call("c2", "Edit", "/m/MEMORY.md")
	result("c2", "write", false)
	call("c3", "Write", "/repo/main.go")
	result("c3", "", false)
	call("c4", "Read", "/m/user_role.md")
	result("c4", "read", false)
	call("c5", "Edit", "/m/broken.md")
	result("c5", "write", true)
	call("c6", "Edit", "/m/MEMORY.md")
	result("c6", "write", false)
	got := memoriesChanged(items)
	want := []string{"saved /m/feedback_tests.md", "updated /m/MEMORY.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("memories_changed = %q, want %q", got, want)
	}
	raw, _ := json.Marshal(Compaction{Summary: "x", MemoriesChanged: got})
	var back map[string]any
	_ = json.Unmarshal(raw, &back)
	if l, _ := back["memories_changed"].([]any); len(l) != 2 {
		t.Fatalf("record: %s", raw)
	}
}
