package plugins

import (
	"strings"
	"testing"
)

// BG-20: monitors.json entries are validated, defaulted and
// substituted; an object with a "monitors" array is accepted too.
func TestParseMonitors(t *testing.T) {
	got, probs := parseMonitors([]byte(`[
		{"name":"a","command":"${CLAUDE_PLUGIN_ROOT}/a.sh","description":"A"},
		{"name":"b","command":"b","description":"B","when":"on-skill-invoke:deploy"},
		{"name":"a","command":"x","description":"dup"},
		{"name":"c","command":"","description":"C"},
		{"name":"d","command":"d","description":"D","when":"sometimes"},
		{"name":"e","command":"e"}
	]`), "/p")
	if len(got) != 2 || got[0].Command != "/p/a.sh" || got[0].When != WhenAlways || got[1].Skill("tk") != "tk:deploy" || got[0].Skill("tk") != "" {
		t.Fatalf("monitors = %+v", got)
	}
	want := []string{"a: duplicate name", "c: command is required", "d: when must be", "e: description is required"}
	if len(probs) != len(want) {
		t.Fatalf("problems = %q", probs)
	}
	for i, w := range want {
		if !strings.HasPrefix(probs[i], w) {
			t.Errorf("problem %d = %q, want %q", i, probs[i], w)
		}
	}
	wrapped, probs := parseMonitors([]byte(`{"monitors":[{"name":"x","command":"x","description":"X","when":"on-skill-invoke:other:skill"}]}`), "/p")
	if len(wrapped) != 1 || len(probs) != 0 || wrapped[0].Skill("tk") != "other:skill" {
		t.Fatalf("wrapped = %+v %q", wrapped, probs)
	}
	if _, probs := parseMonitors([]byte(`"nope"`), "/p"); len(probs) != 1 {
		t.Fatalf("invalid document: %q", probs)
	}
}
