package providers

import (
	"encoding/json"
	"strings"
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

// Fact 01:8: the merged body keeps Claude Code's key order (object
// spread): members the body has stay in place, known members take their
// slot, new members go before output_config, and output_config is
// merged with the extra members first.
func TestWithExtraBodyKeepsClaudeCodeOrder(t *testing.T) {
	env := func(vals map[string]string) func(string) (string, bool) {
		return func(name string) (string, bool) { v, ok := vals[name]; return v, ok }
	}
	body := []byte(`{"model":"m","messages":[],"system":[],"max_tokens":10,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"output_config":{"effort":"high","format":{"type":"json_schema"}},"speed":"fast","stream":true}`)
	cases := []struct{ name, extra, meta, want string }{
		{"new members go before output_config", `{"zeta":1,"alpha":{"b":2,"a":1}}`, "",
			`{"model":"m","messages":[],"system":[],"max_tokens":10,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"zeta":1,"alpha":{"b":2,"a":1},"output_config":{"effort":"high","format":{"type":"json_schema"}},"speed":"fast","stream":true}`},
		{"a member the body has keeps its place", `{"max_tokens":20,"model":"gw"}`, "",
			`{"model":"gw","messages":[],"system":[],"max_tokens":20,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"output_config":{"effort":"high","format":{"type":"json_schema"}},"speed":"fast","stream":true}`},
		// Probe 2026-12-13 (captures/cc-2.1.346/extra-body): a member
		// Claude Code always declares takes its slot; temperature and
		// tools, declared only with a value, go where the spread is.
		{"always-declared members take Claude Code's slot", `{"zeta":1,"temperature":0.5,"tool_choice":{"type":"auto"},"tools":[]}`, "",
			`{"model":"m","messages":[],"system":[],"tool_choice":{"type":"auto"},"max_tokens":10,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"zeta":1,"temperature":0.5,"tools":[],"output_config":{"effort":"high","format":{"type":"json_schema"}},"speed":"fast","stream":true}`},
		{"output_config merges, extra first and winning", `{"output_config":{"task_budget":{"type":"tokens"},"effort":"low"}}`, "",
			`{"model":"m","messages":[],"system":[],"max_tokens":10,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"output_config":{"task_budget":{"type":"tokens"},"effort":"low","format":{"type":"json_schema"}},"speed":"fast","stream":true}`},
		{"thread and afk-mode are dropped", `{"thread":{"id":"x"},"anthropic_beta":["afk-mode-2026-01-31","x-1"],"betas":"afk-mode-2026-01-31"}`, "",
			`{"model":"m","messages":[],"system":[],"max_tokens":10,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"anthropic_beta":["x-1"],"output_config":{"effort":"high","format":{"type":"json_schema"}},"speed":"fast","stream":true}`},
		{"a speed of the gateway's own is taken out", `{"speed":"turbo","top_k":3}`, "",
			`{"model":"m","messages":[],"system":[],"max_tokens":10,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"top_k":3,"output_config":{"effort":"high","format":{"type":"json_schema"}},"speed":"fast","stream":true}`},
		{"metadata sits before max_tokens", `{"top_k":3}`, `{"team":"x","n":2,"ok":true,"obj":{"a":1},"ti":"mine","cc_entrypoint":"cli"}`,
			`{"model":"m","messages":[],"system":[],"metadata":{"user_id":"{\"team\":\"x\",\"n\":2,\"ok\":true}"},"max_tokens":10,"thinking":{"type":"adaptive"},"context_management":{"edits":[]},"top_k":3,"output_config":{"effort":"high","format":{"type":"json_schema"}},"speed":"fast","stream":true}`},
	}
	for _, c := range cases {
		lookup := env(map[string]string{EnvExtraBody: c.extra, EnvExtraMetadata: c.meta})
		got := string(WithExtraBody(WithExtraMetadata(body, lookup), lookup))
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	if got := ExtraBodySpeed(env(map[string]string{EnvExtraBody: `{"speed":"turbo"}`})); got != "turbo" {
		t.Errorf("ExtraBodySpeed = %q", got)
	}
	for _, v := range []string{`{"speed":"fast"}`, `{"speed":"standard"}`, `{"speed":""}`, `{"speed":3}`, `{}`} {
		if got := ExtraBodySpeed(env(map[string]string{EnvExtraBody: v})); got != "" {
			t.Errorf("ExtraBodySpeed(%s) = %q", v, got)
		}
	}
	// No output_config in the body: the extra one goes before speed.
	plain := []byte(`{"model":"m","max_tokens":1,"stream":true}`)
	if got, want := string(WithExtraBody(plain, env(map[string]string{EnvExtraBody: `{"output_config":{"effort":"low"}}`}))), `{"model":"m","max_tokens":1,"output_config":{"effort":"low"},"stream":true}`; got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

// CLAUDE_CODE_EXTRA_METADATA (Claude Code 2.1.337 `PGt`): its string,
// number and boolean members become the JSON text of metadata.user_id;
// reserved names are dropped, an over-long text is left out, and
// anything but an object is ignored.
func TestWithExtraMetadata(t *testing.T) {
	env := func(v string) func(string) (string, bool) {
		return func(name string) (string, bool) {
			if name == EnvExtraMetadata {
				return v, true
			}
			return "", false
		}
	}
	plain := []byte(`{"model":"m","max_tokens":1}`)
	if got, want := string(WithExtraMetadata(plain, env(`{"team":"x","a":2}`))), `{"model":"m","metadata":{"user_id":"{\"team\":\"x\",\"a\":2}"},"max_tokens":1}`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	long, _ := json.Marshal(map[string]string{"k": strings.Repeat("x", 600)})
	for _, bad := range []string{"", "[1]", "nope", "{", `{"tk":"x"}`, `{"o":{}}`, string(long)} {
		if out := WithExtraMetadata(plain, env(bad)); string(out) != string(plain) {
			t.Errorf("%q changed the body: %s", bad, out)
		}
	}
}

// OWN-031 / D346-03: metadata.user_id as Claude Code 2.1.346 writes it
// (probe 2026-12-13): the extra members, device_id, account_uuid,
// session_id, then cc_entrypoint unless CLAUDE_CODE_ATTRIBUTION_HEADER
// is false or the text would pass Claude Code's caps.
func TestMetadataUserID(t *testing.T) {
	env := func(vals map[string]string) func(string) (string, bool) {
		return func(name string) (string, bool) { v, ok := vals[name]; return v, ok }
	}
	m := &Metadata{DeviceID: strings.Repeat("ab", 32), SessionID: "71306244-eb19-4b4f-93b3-f3db34901cea", Entrypoint: "sdk-cli"}
	dev := `"device_id":"` + m.DeviceID + `","account_uuid":"","session_id":"71306244-eb19-4b4f-93b3-f3db34901cea"`
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"plain", nil, `{` + dev + `,"cc_entrypoint":"sdk-cli"}`},
		{"attribution off", map[string]string{EnvAttributionHeader: "0"}, `{` + dev + `}`},
		{"attribution on", map[string]string{EnvAttributionHeader: "1"}, `{` + dev + `,"cc_entrypoint":"sdk-cli"}`},
		{"extra members first", map[string]string{EnvExtraMetadata: `{"team":"x","n":2,"device_id":"mine"}`, EnvAttributionHeader: "0"}, `{"team":"x","n":2,` + dev + `}`},
		{"extra members that pass the cap are left out", map[string]string{EnvExtraMetadata: `{"k":"` + strings.Repeat("x", 500) + `"}`}, `{` + dev + `,"cc_entrypoint":"sdk-cli"}`},
		{"no room for the entrypoint", map[string]string{EnvExtraMetadata: `{"k":"` + strings.Repeat("x", 80) + `"}`}, `{"k":"` + strings.Repeat("x", 80) + `",` + dev + `}`},
	}
	for _, c := range cases {
		if got := MetadataUserID(m, env(c.env)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	if got := MetadataUserID(nil, env(nil)); got != "" {
		t.Errorf("no metadata: %q", got)
	}
	// A teammate's requests name the lead's session (Claude Code
	// 2.1.351, parity harness teams.tui).
	mate := *m
	mate.ParentSessionID = m.SessionID
	if got, want := MetadataUserID(&mate, env(nil)), `{`+dev+`,"parent_session_id":"`+m.SessionID+`","cc_entrypoint":"sdk-cli"}`; got != want {
		t.Errorf("teammate:\n got %s\nwant %s", got, want)
	}
	body := []byte(`{"model":"m","messages":[],"tools":[],"max_tokens":1,"stream":true}`)
	var got map[string]any
	out := WithMetadata(body, m, env(nil))
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), `{"model":"m","messages":[],"tools":[],"metadata":{"user_id":"{`) {
		t.Errorf("metadata is not after tools: %s", out)
	}
}

// TestClaudeExtraBodyThinking: Claude Code 2.1.352 (D352-26, #99832):
// "CLAUDE_CODE_EXTRA_BODY failed all prompts when it turns thinking off
// on a model that allows it, and WebFetch and prompt hooks on a model
// that refuses its thinking". 2.1.353 sends no context_management when
// the extra body's thinking is {"type":"disabled"} (2.1.351 sent the
// clear_thinking edit), and a request without thinking (a prompt hook's)
// does not take the extra body's thinking, though it takes its other
// members (probes of 2026-12-21). sxh did as 2.1.351.
func TestClaudeExtraBodyThinking(t *testing.T) {
	env := func(v string) func(string) (string, bool) {
		return func(name string) (string, bool) { return v, name == EnvExtraBody }
	}
	const main = `{"model":"m","messages":[],"max_tokens":10,"thinking":{"type":"adaptive","display":"omitted"},"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},"output_config":{"effort":"medium"},"stream":true}`
	const side = `{"model":"m","messages":[],"max_tokens":10,"output_config":{"format":{"type":"json_schema"}},"stream":true}`
	for _, c := range []struct{ name, body, extra, want string }{
		{"thinking off: no clear_thinking edit", main, `{"thinking":{"type":"disabled"}}`,
			`{"model":"m","messages":[],"max_tokens":10,"thinking":{"type":"disabled"},"output_config":{"effort":"medium"},"stream":true}`},
		{"thinking off: another edit stays",
			`{"model":"m","thinking":{"type":"adaptive"},"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"},{"type":"clear_tool_uses_20250919"}]},"stream":true}`,
			`{"thinking":{"type":"disabled"}}`,
			`{"model":"m","thinking":{"type":"disabled"},"context_management":{"edits":[{"type":"clear_tool_uses_20250919"}]},"stream":true}`},
		{"another thinking keeps the edit", main, `{"thinking":{"type":"enabled","budget_tokens":2000},"zeta":1}`,
			`{"model":"m","messages":[],"max_tokens":10,"thinking":{"type":"enabled","budget_tokens":2000},"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},"zeta":1,"output_config":{"effort":"medium"},"stream":true}`},
		{"a side request takes no thinking", side, `{"thinking":{"type":"enabled","budget_tokens":2000},"zeta":1}`,
			`{"model":"m","messages":[],"max_tokens":10,"zeta":1,"output_config":{"format":{"type":"json_schema"}},"stream":true}`},
		{"a side request, thinking off", side, `{"thinking":{"type":"disabled"}}`, side},
	} {
		if got := string(WithClaudeExtraBody([]byte(c.body), env(c.extra))); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	// Another API's body (WithExtraBody) is merged as before.
	if got := string(WithExtraBody([]byte(side), env(`{"thinking":{"type":"disabled"}}`))); !strings.Contains(got, `"thinking":{"type":"disabled"}`) {
		t.Errorf("WithExtraBody dropped thinking: %s", got)
	}
}
