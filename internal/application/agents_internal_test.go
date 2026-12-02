package application

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

func TestNarrowModeNeverWidens(t *testing.T) {
	accepted := []string{"default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"}
	cases := []struct {
		parent, def, want string
		note              bool
	}{
		{"", "", "default", false},
		{"default", "plan", "plan", false},
		{"acceptEdits", "plan", "plan", false},
		{"acceptEdits", "default", "default", false},
		{"default", "dontAsk", "dontAsk", false},
		{"bypassPermissions", "acceptEdits", "acceptEdits", false},
		{"plan", "default", "plan", true},                 // widening refused
		{"plan", "dontAsk", "plan", true},                 // plan stays narrowest
		{"default", "bypassPermissions", "default", true}, // widening refused
		{"dontAsk", "acceptEdits", "dontAsk", true},       // widening refused
		{"default", "unknown", "default", true},           // unsupported mode
		{"bypassPermissions", "bypassPermissions", "bypassPermissions", false},
	}
	for _, c := range cases {
		got, note := narrowMode(c.parent, c.def, accepted)
		if got != c.want || (note != "") != c.note {
			t.Errorf("narrowMode(%q, %q) = %q, %q; want %q, note=%v", c.parent, c.def, got, note, c.want, c.note)
		}
	}
}

func msg(s string) providers.Message {
	return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: s}}}
}

func texts(ms []providers.Message) string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Text())
	}
	return strings.Join(out, ",")
}

// weave re-inserts earlier injections at their recorded positions, in
// order, and clamps positions beyond the base.
func TestWeaveKeepsInjectionPositions(t *testing.T) {
	base := []providers.Message{msg("u"), msg("a1"), msg("t1"), msg("a2"), msg("t2")}
	list := []injection{
		{at: 5, msgs: []providers.Message{msg("m2")}},
		{at: 3, msgs: []providers.Message{msg("m1a"), msg("m1b")}},
		{at: 9, msgs: []providers.Message{msg("late")}},
	}
	got := texts(weave(base, list))
	if want := "u,a1,t1,m1a,m1b,a2,t2,m2,late"; got != want {
		t.Fatalf("weave = %s, want %s", got, want)
	}
	if got := texts(weave(base, nil)); got != "u,a1,t1,a2,t2" {
		t.Fatalf("empty weave = %s", got)
	}
}
