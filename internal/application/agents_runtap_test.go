package application

import (
	"encoding/json"
	"testing"
)

// PERF-WIRE-04: runTap reads its fields from a struct instead of a map
// of the whole payload; the values are the ones the map lookups gave
// (a field of another JSON type reads as empty or zero).
func TestTapPayloadMatchesMapLookups(t *testing.T) {
	for _, raw := range []string{
		`{"phase":"tool_call","tool":"Bash","command":"ls","call_id":"c1","summary":"s","background":true,"turn_id":"t1"}`,
		`{"phase":"awaiting_approval","tool":"Edit","turn_id":"t2","delta":"x","index":3}`,
		`{"output_tokens":1234,"turn_id":"t3"}`,
		`{"turn_id":7,"tool":["x"],"command":{"a":1},"background":"yes","output_tokens":"12"}`,
		`{}`,
		`not json`,
	} {
		var m map[string]any
		_ = json.Unmarshal([]byte(raw), &m)
		str := func(k string) string { v, _ := m[k].(string); return v }
		bg, _ := m["background"].(bool)
		n, _ := m["output_tokens"].(float64)
		var p tapPayload
		_ = json.Unmarshal([]byte(raw), &p)
		want := tapPayload{TurnID: str("turn_id"), Phase: str("phase"), Tool: str("tool"), Command: str("command"),
			CallID: str("call_id"), Summary: str("summary"), Background: bg, OutputTokens: n}
		if p != want {
			t.Errorf("%s: struct %+v, map %+v", raw, p, want)
		}
	}
}
