package builtin

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

// testdata/reportfindings_validation.json is Claude Code 2.1.337's own
// formatter (bW) run on zod 4's issues for its ReportFindings schema.
func TestReportFindingsValidationMatchesClaudeCode(t *testing.T) {
	b, err := os.ReadFile("testdata/reportfindings_validation.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Input, Error, Data string }
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	tool := NewReportFindingsTool().(reportFindingsTool)
	for _, c := range cases {
		got := tool.Validate(context.Background(), json.RawMessage(c.Input))
		if got != c.Error {
			t.Errorf("input %s:\n got %q\nwant %q", c.Input, got, c.Error)
		}
	}
}

func TestReportFindingsResult(t *testing.T) {
	tool := NewReportFindingsTool()
	for _, c := range []struct{ in, out string }{
		{`{"findings":[]}`, "No findings reported."},
		{`{"level":"high","findings":[{"file":"a","summary":"s","failure_scenario":"f"}]}`, "1 finding reported."},
		{`{"findings":[{"file":"a","summary":"s","failure_scenario":"f","x":1},{"file":"b","summary":"s","failure_scenario":"f"}]}`, "2 findings reported."},
	} {
		r, err := tool.Execute(context.Background(), json.RawMessage(c.in))
		if err != nil || r.IsError || r.Output != c.out {
			t.Errorf("%s: %+v %v", c.in, r, err)
		}
	}
	r, _ := tool.Execute(context.Background(), json.RawMessage(`{"level":"low","findings":[{"file":"a","line":3,"summary":"s","failure_scenario":"f","extra":1}]}`))
	if r.Data["count"] != 1 || r.Data["level"] != "low" {
		t.Errorf("data %+v", r.Data)
	}
	if b, _ := json.Marshal(r.Data["findings"]); string(b) != `[{"file":"a","line":3,"summary":"s","failure_scenario":"f"}]` {
		t.Errorf("findings %s", b)
	}
	if s := tool.(reportFindingsTool).Summary(json.RawMessage(`{"findings":[{},{}]}`)); s != "2 findings" {
		t.Errorf("summary %q", s)
	}
	if !tool.Definition().ReadOnly() {
		t.Error("ReportFindings is read-only")
	}
}
