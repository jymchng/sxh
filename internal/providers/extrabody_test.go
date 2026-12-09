package providers

import (
	"encoding/json"
	"testing"
)

// Review C item 16: CLAUDE_CODE_EXTRA_BODY adds its members to the
// request body; a value that is no JSON object changes nothing.
func TestWithExtraBody(t *testing.T) {
	env := func(v string) func(string) (string, bool) {
		return func(name string) (string, bool) {
			if name == EnvExtraBody {
				return v, true
			}
			return "", false
		}
	}
	body := []byte(`{"model":"m","max_tokens":10}`)
	var got map[string]any
	if err := json.Unmarshal(WithExtraBody(body, env(`{"top_k": 5, "max_tokens": 20, "x": {"y": 1}}`)), &got); err != nil {
		t.Fatal(err)
	}
	if got["model"] != "m" || got["top_k"] != float64(5) || got["max_tokens"] != float64(20) || got["x"].(map[string]any)["y"] != float64(1) {
		t.Fatalf("merged %v", got)
	}
	for _, bad := range []string{"", "[1]", "nope", `"x"`, "{"} {
		if out := WithExtraBody(body, env(bad)); string(out) != string(body) {
			t.Errorf("%q changed the body: %s", bad, out)
		}
	}
	if out := WithExtraBody(body, nil); string(out) != string(body) {
		t.Errorf("nil lookup changed the body")
	}
}
