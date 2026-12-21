package workflow

import (
	"encoding/json"
	"testing"
)

// Claude Code 2.1.353's "launched" journal line carries
// sha256(JSON.stringify([script, args])): the values of six live runs
// (docs/cc-parity/captures/cc-2.1.353/workflow-input-sha).
func TestInputSha256MatchesClaudeCode353(t *testing.T) {
	s1 := "export const meta = {name: 'probe', description: 'Probe run'}\nreturn 1"
	s2 := "export const meta = {name: 'probe', description: 'Probe run'}\nconst p = agent('WFAGENT one', {label: 'one'})\nconst q = agent('WFAGENT two', {label: 'two'})\nreturn [await p, await q]"
	for _, tc := range []struct {
		script, args, want string
	}{
		{s1, "", "718038380251256eaf6f0bc1ef7b2cf40373a73defe6b94b29863954656708b3"},
		{s1, "null", "718038380251256eaf6f0bc1ef7b2cf40373a73defe6b94b29863954656708b3"},
		{s1, `"x"`, "f41ff466e611492c0f6cfa39736c086b4b124b54faea555a8be86338385a9b0d"},
		{s1, `{"a": 1}`, "f2c992e0a1c514b1c2ecd1470fa9956ea1369de7c8af73802b1d14dc7039c0b9"},
		{s1, `[1, 2]`, "5d42bcedc999df35d5a82134360128ee5ddf451a6257b47be7cf11085dd5213a"},
		{s2, "", "60e7d866670ddeb55472ed549f2008f6401819cbd2ffb10651224fb40a49a5ac"},
	} {
		got, err := InputSha256(tc.script, json.RawMessage(tc.args))
		if err != nil || got != tc.want {
			t.Errorf("InputSha256(%.30q, %s) = %s, %v; want %s", tc.script, tc.args, got, err, tc.want)
		}
	}
	// The line itself, in Claude Code's key order.
	b, _ := json.Marshal(JournalEntry{Type: "launched", InputSha256: "ab"})
	if string(b) != `{"type":"launched","inputSha256":"ab"}` {
		t.Errorf("launched line: %s", b)
	}
}
