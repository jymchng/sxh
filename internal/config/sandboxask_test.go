package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The entry forms of sandbox.filesystem.ask (Claude Code 2.1.354's schema;
// live: captures cc-2.1.354/sandbox-ask). One that cannot be read closes
// the path it names for good.
func TestParseSandboxAsk(t *testing.T) {
	for _, c := range []struct {
		in       string
		want     SandboxAskList
		problems []AskProblem
	}{
		{in: `null`},
		{in: `["~/a", {"path": ["b", "c"], "access": "write", "reason": " Ask\n me ", "yesLasts": "session"}]`, want: SandboxAskList{
			{Path: "~/a"}, {Path: "b", WriteOnly: true, Reason: "Ask me", SessionOnly: true}, {Path: "c", WriteOnly: true, Reason: "Ask me", SessionOnly: true}}},
		{in: `[{"path": "a", "access": "read"}]`, want: SandboxAskList{{Path: "a", Never: true}}, problems: []AskProblem{{}}},
		{in: `[{"path": "a", "more": 1}, "b"]`, want: SandboxAskList{{Path: "a", Never: true}, {Path: "b"}}, problems: []AskProblem{{}}},
		{in: `[{"path": ["a", 1]}]`, want: SandboxAskList{{Path: "a", Never: true}}, problems: []AskProblem{{}}},
		{in: `["a", 7, {"path": []}, {}, " "]`, want: SandboxAskList{{Path: "a"}},
			problems: []AskProblem{{Index: 1, Pathless: true}, {Index: 2, Pathless: true}, {Index: 3, Pathless: true}, {Index: 4, Pathless: true}}},
		{in: `"~/a"`, problems: []AskProblem{{Index: -1, Pathless: true}}},
	} {
		var v any
		if err := json.Unmarshal([]byte(c.in), &v); err != nil {
			t.Fatal(err)
		}
		got, problems := ParseSandboxAsk(v)
		if !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(problems, c.problems) {
			t.Errorf("%s: %+v %+v", c.in, got, problems)
		}
	}
}

// An entry that names no path: the same file's lists open nothing.
func TestRepairSandboxAsk(t *testing.T) {
	top := func(ask string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal([]byte(`{"sandbox": {"filesystem": {"ask": `+ask+`, "allowRead": ["x"], "allowWrite": ["y"], "denyRead": ["z"]}}}`), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	fs := func(m map[string]any) map[string]any {
		return m["sandbox"].(map[string]any)["filesystem"].(map[string]any)
	}
	m := top(`["a"]`)
	if r := RepairSandboxAsk(m); len(r) != 0 || len(fs(m)) != 4 {
		t.Fatalf("valid: %v %v", r, m)
	}
	m = top(`[{"path": "a", "x": 1}]`)
	if r := RepairSandboxAsk(m); len(r) != 1 || len(fs(m)) != 4 {
		t.Fatalf("with a path: %v %v", r, m)
	}
	m = top(`[1]`)
	if r := RepairSandboxAsk(m); len(r) != 1 || r[0].Path != "sandbox.filesystem.ask" || fs(m)["allowRead"] != nil || fs(m)["allowWrite"] != nil || fs(m)["denyRead"] == nil {
		t.Fatalf("without a path: %v %v", r, m)
	}
}
