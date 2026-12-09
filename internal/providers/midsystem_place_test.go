package providers

import (
	"strings"
	"testing"
)

// The owner's report (2026-12-09): a turn failed before the model
// answered, /model added a system notice, and the next prompt was
// refused with "role 'system' must precede an 'assistant' message or
// end the array".
func TestPlaceSystemMessages(t *testing.T) {
	user := func(s string) Message { return Message{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: s}}} }
	asst := func(s string) Message {
		return Message{Role: RoleAssistant, Blocks: []ContentBlock{TextBlock{Text: s}}}
	}
	sys := func(s string) Message { return Message{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: s}}} }
	roles := func(ms []Message) string {
		var r []string
		for _, m := range ms {
			r = append(r, string(m.Role))
		}
		return strings.Join(r, ",")
	}
	for _, tc := range []struct {
		name string
		in   []Message
		want string
	}{
		{"failed turn then notice then prompt", []Message{user("hi"), sys("model changed"), user("hi")}, "user,user"},
		{"before an assistant message stays", []Message{user("hi"), sys("note"), asst("hello")}, "user,system,assistant"},
		{"at the end stays", []Message{user("hi"), asst("hello"), sys("note")}, "user,assistant,system"},
		{"after an assistant message, before a prompt", []Message{user("hi"), asst("hello"), sys("note"), user("again")}, "user,assistant,user"},
		{"first message", []Message{sys("note"), user("hi")}, "user"},
	} {
		out := PlaceSystemMessages(tc.in)
		if got := roles(out); got != tc.want {
			t.Errorf("%s: roles %s, want %s", tc.name, got, tc.want)
		}
		// The notice's text is never lost.
		var all strings.Builder
		for _, m := range out {
			all.WriteString(m.Text())
		}
		for _, m := range tc.in {
			if m.Role == RoleSystem && !strings.Contains(all.String(), m.Text()) {
				t.Errorf("%s: %q lost", tc.name, m.Text())
			}
		}
	}
	// The input is not modified.
	in := []Message{user("hi"), sys("n"), user("x")}
	PlaceSystemMessages(in)
	if len(in[0].Blocks) != 1 {
		t.Fatal("input modified")
	}
}
