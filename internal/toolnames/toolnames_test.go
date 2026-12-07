package toolnames

import (
	"encoding/json"
	"testing"
)

// TOOL-89: a name stored by sxh 0.1.34 or earlier maps to today's Claude
// Code name, and its input to Claude Code's field names.
func TestCurrentMapsLegacyNames(t *testing.T) {
	for old, want := range map[string]string{
		"execute_shell": Bash, "read_file": Read, "task": Agent, "process_stop": TaskStop,
		"search_text": Grep, "skill": Skill, "Bash": Bash, "git_commit": "git_commit", "mcp__s__t": "mcp__s__t",
	} {
		if got := Current(old); got != want {
			t.Errorf("Current(%q) = %q, want %q", old, got, want)
		}
	}
	if Legacy(Bash) != "execute_shell" || Legacy(ToolSearch) != "" {
		t.Errorf("Legacy: %q %q", Legacy(Bash), Legacy(ToolSearch))
	}
	if n := len(LegacyNames()); n != len(legacy) {
		t.Errorf("LegacyNames has %d names", n)
	}
}

func TestCurrentInputMapsFields(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"read_file", `{"path":"a.go","limit":3}`, `{"file_path":"a.go","limit":3}`},
		{"process_stop", `{"process_id":"p1"}`, `{"task_id":"p1"}`},
		{"skill", `{"name":"x","arguments":"y"}`, `{"args":"y","skill":"x"}`},
		{"monitor", `{"command":"c","deadline_seconds":5}`, `{"command":"c"}`},
		{"read_file", `{"path":"a","file_path":"b"}`, `{"file_path":"b"}`},
		{"Read", `{"path":"a.go"}`, `{"path":"a.go"}`},
	}
	for _, c := range cases {
		got := CurrentInput(c.name, json.RawMessage(c.in))
		var g, w any
		_ = json.Unmarshal(got, &g)
		_ = json.Unmarshal([]byte(c.want), &w)
		gb, _ := json.Marshal(g)
		wb, _ := json.Marshal(w)
		if string(gb) != string(wb) {
			t.Errorf("CurrentInput(%s, %s) = %s, want %s", c.name, c.in, got, c.want)
		}
	}
}
