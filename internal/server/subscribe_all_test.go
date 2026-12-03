package server

import (
	"slices"
	"testing"
)

func TestParseKinds(t *testing.T) {
	f, kinds, err := parseKinds(nil)
	if err != nil || len(kinds) != len(DefaultGlobalKinds) {
		t.Fatalf("defaults: %v %v", kinds, err)
	}
	for _, typ := range []string{"turn.completed", "subagent.attention", "interaction.requested", "session.created", "message.received"} {
		if !f.match(typ) {
			t.Errorf("default set misses %s", typ)
		}
	}
	for _, typ := range []string{"message.created", "message.updated", "tool.output", "usage.recorded"} {
		if f.match(typ) {
			t.Errorf("default set matches %s", typ)
		}
	}
	f, kinds, err = parseKinds([]string{"turn.*", "session.created", "turn.*"})
	if err != nil || !slices.Equal(kinds, []string{"session.created", "turn.*"}) {
		t.Fatalf("kinds %v %v", kinds, err)
	}
	if !f.match("turn.queued") || f.match("session.updated") || f.match("turnx") {
		t.Fatal("prefix matching")
	}
	for _, bad := range [][]string{{"message.delta"}, {"message.created"}, {"*"}, {"tu*n.x"}, {".*"}, {" "}} {
		if _, _, err := parseKinds(bad); err == nil {
			t.Errorf("parseKinds(%q) accepted", bad)
		}
	}
}
