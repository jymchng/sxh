package anthropic

import (
	"encoding/json"
	"strings"
	"testing"
)

// Claude Code 2.1.353 (D353-26): a tool call's input that nests very
// deeply is replayed with each too-deep top-level member as a string of
// its JSON text; a member of 121 levels stays, one of 122 is a string
// (probes of 2026-12-21: objects, arrays and a member that reaches the
// depth through other members).
func TestDeepToolInputIsReplayedAsText(t *testing.T) {
	obj := func(n int) string { return strings.Repeat(`{"a":`, n-1) + `{"x":1}` + strings.Repeat("}", n-1) }
	arr := func(n int) string { return strings.Repeat("[", n) + "1" + strings.Repeat("]", n) }
	if d := jsonDepth([]byte(obj(121))); d != 121 {
		t.Fatalf("jsonDepth = %d, want 121", d)
	}
	if d := jsonDepth([]byte(`{"s":"[[[{\"\\"}`)); d != 1 {
		t.Errorf("brackets in a string count: %d", d)
	}
	in := `{"command":"echo <hi>","keep":` + obj(121) + `,"deep":` + obj(122) + `,"list":` + arr(122) + `,"okList":` + arr(121) +
		`,"mixed":{"k":{"deep":` + obj(120) + `}},"n":1}`
	var got map[string]json.RawMessage
	out := deepInput(json.RawMessage(in))
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	for _, k := range []string{"keep", "okList"} {
		if got[k][0] != '{' && got[k][0] != '[' {
			t.Errorf("%s became %.40s", k, got[k])
		}
	}
	for k, want := range map[string]string{"deep": obj(122), "list": arr(122), "mixed": `{"k":{"deep":` + obj(120) + `}}`} {
		var s string
		if err := json.Unmarshal(got[k], &s); err != nil || s != want {
			t.Errorf("%s = %.60s, want a string of its JSON text", k, got[k])
		}
	}
	if string(got["command"]) != `"echo <hi>"` || string(got["n"]) != "1" {
		t.Errorf("other members changed: %s %s", got["command"], got["n"])
	}
	if !strings.HasPrefix(string(out), `{"command":"echo <hi>","keep":{`) {
		t.Errorf("order or text changed: %.60s", out)
	}
	if d := jsonDepth(out); d > maxInputDepth+1 {
		t.Errorf("the replayed input still nests %d deep", d)
	}
	// An input that is not too deep is sent byte for byte.
	plain := json.RawMessage(`{ "a" : {"b":[1,2]} }`)
	if string(deepInput(plain)) != string(plain) {
		t.Errorf("a shallow input changed")
	}
}
