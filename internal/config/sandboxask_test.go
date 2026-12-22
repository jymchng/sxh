package config

import (
	"encoding/json"
	"reflect"
	"strings"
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
		{in: `"~/a"`, want: SandboxAskList{{Path: "~/a"}}, problems: []AskProblem{{Index: -1, Pathless: true}}},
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

// The entry forms of sandbox.filesystem.deny and allow (Claude Code
// 2.1.354): a deny that cannot be read closes its path for reading too,
// an allow that cannot be read opens nothing.
func TestParseSandboxDenyAndAllow(t *testing.T) {
	var v any
	in := `["~/a", {"path": ["b", "c"], "access": "write"}, {"path": "d", "access": "read"}, {"path": "e", "reason": "x"}, {"path": "f"}, 7]`
	if err := json.Unmarshal([]byte(in), &v); err != nil {
		t.Fatal(err)
	}
	deny, problems := ParseSandboxDeny(v)
	if want := (SandboxDenyList{{Path: "~/a"}, {Path: "b", WriteOnly: true}, {Path: "c", WriteOnly: true}, {Path: "d"}, {Path: "e"}, {Path: "f"}}); !reflect.DeepEqual(deny, want) {
		t.Errorf("deny: %+v", deny)
	}
	if want := []AskProblem{{Index: 2}, {Index: 3}, {Index: 5, Pathless: true}}; !reflect.DeepEqual(problems, want) {
		t.Errorf("deny problems: %+v", problems)
	}
	allow, problems := ParseSandboxAllow(v)
	if want := (SandboxAllowList{"~/a", "f"}); !reflect.DeepEqual(allow, want) || len(problems) != 4 {
		t.Errorf("allow: %+v %+v", allow, problems)
	}
	// Not a list: a path is closed all the same, and opened not at all.
	if deny, problems := ParseSandboxDeny("~/a"); len(deny) != 1 || deny[0].Path != "~/a" || len(problems) != 1 || !problems[0].Pathless {
		t.Errorf("no list: %+v %+v", deny, problems)
	}
	if allow, problems := ParseSandboxAllow("~/a"); allow != nil || len(problems) != 1 {
		t.Errorf("no list: %+v %+v", allow, problems)
	}
}

// A deny that names no path withholds the file's allow lists; an allow
// that cannot be read withholds nothing.
func TestRepairSandboxDeny(t *testing.T) {
	for in, keep := range map[string]bool{
		`{"deny": [7], "allow": ["x"], "allowRead": ["x"], "allowWrite": ["y"], "denyRead": ["z"]}`:                      false,
		`{"deny": "~/p", "allow": ["x"], "allowRead": ["x"], "allowWrite": ["y"], "denyRead": ["z"]}`:                    false,
		`{"deny": [{"path": "a", "x": 1}], "allow": ["x"], "allowRead": ["x"], "allowWrite": ["y"], "denyRead": ["z"]}`:  true,
		`{"allow": ["x", {"path": "a", "access": "write"}], "allowRead": ["x"], "allowWrite": ["y"], "denyRead": ["z"]}`: true,
	} {
		var fs map[string]any
		if err := json.Unmarshal([]byte(in), &fs); err != nil {
			t.Fatal(err)
		}
		r := RepairSandboxAsk(map[string]any{"sandbox": map[string]any{"filesystem": fs}})
		if len(r) != 1 || (fs["allow"] != nil) != keep || (fs["allowRead"] != nil) != keep || (fs["allowWrite"] != nil) != keep || fs["denyRead"] == nil {
			t.Errorf("%s: %v %v", in, r, fs)
		}
	}
}

// The daemon's own reading of a settings file does not open again what an
// unreadable entry closes: allowWrite beside "deny": [7] came back through
// it. The file's other keys keep their order.
func TestDaemonReadsUnreadableDeny(t *testing.T) {
	for _, deny := range []string{`[7]`, `"~/priv"`} {
		cfg := Default()
		src := Source{Label: SourceUser, Path: "/u/settings.json", Doc: json.RawMessage(`{"model": "m", "sandbox": {"filesystem": {"deny": ` + deny + `, "allow": ["~/b"], "allowRead": ["~/c"], "allowWrite": ["~/a"], "denyRead": ["~/d"]}}}`)}
		if err := applySources(&cfg, []Source{src}); err != nil {
			t.Fatal(err)
		}
		if f := cfg.Sandbox.Filesystem; len(f.AllowWrite)+len(f.AllowRead)+len(f.Allow) != 0 || len(f.DenyRead) != 1 {
			t.Errorf("deny %s: %+v", deny, f)
		}
	}
	doc := json.RawMessage(`{"z": 1, "a": 2, "sandbox": {"network": {"deny": "x.test"}}}`)
	if got := string(repairAskDoc(doc)); strings.Index(got, `"z"`) > strings.Index(got, `"a"`) || !strings.Contains(got, `["x.test"]`) {
		t.Errorf("repaired: %s", got)
	}
}
