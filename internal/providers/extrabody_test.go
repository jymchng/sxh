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

// CLAUDE_CODE_EXTRA_METADATA (best guess): its object becomes the
// request's "metadata", merged over one the body has; anything else is
// ignored.
func TestWithExtraMetadata(t *testing.T) {
	env := func(v string) func(string) (string, bool) {
		return func(name string) (string, bool) {
			if name == EnvExtraMetadata {
				return v, true
			}
			return "", false
		}
	}
	body := []byte(`{"model":"m","metadata":{"a":1}}`)
	var got map[string]any
	if err := json.Unmarshal(WithExtraMetadata(body, env(`{"team":"x","a":2}`)), &got); err != nil {
		t.Fatal(err)
	}
	meta, _ := got["metadata"].(map[string]any)
	if got["model"] != "m" || meta["team"] != "x" || meta["a"] != float64(2) {
		t.Fatalf("merged %v", got)
	}
	plain := []byte(`{"model":"m"}`)
	if err := json.Unmarshal(WithExtraMetadata(plain, env(`{"team":"x"}`)), &got); err != nil || got["metadata"].(map[string]any)["team"] != "x" {
		t.Fatalf("new metadata %v %v", got, err)
	}
	for _, bad := range []string{"", "[1]", "nope", "{"} {
		if out := WithExtraMetadata(plain, env(bad)); string(out) != string(plain) {
			t.Errorf("%q changed the body: %s", bad, out)
		}
	}
}
