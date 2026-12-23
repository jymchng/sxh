package hooks

import "testing"

// The input a prompt hook's model reads is Claude Code's, without the
// turn_id sxh adds.
func TestWithoutTurnID(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":1,"turn_id":"t","b":{"turn_id":"x"}}`: `{"a":1,"b":{"turn_id":"x"}}`,
		`{"turn_id":"t","b":2}`:                     `{"b":2}`,
		`{"b":2,"turn_id":"t"}`:                     `{"b":2}`,
		`{"b":2}`:                                   `{"b":2}`,
		`plain`:                                     `plain`,
	} {
		if got := string(WithoutTurnID([]byte(in))); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
