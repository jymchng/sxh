package transcript

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TOOL-104: the ReportFindings card as Claude Code 2.1.337 draws it
// (testdata/reportfindings: tmux captures of claude at 120 and 44
// columns, with ctrl+o).
func TestReportFindingsCardMatchesClaudeCode(t *testing.T) {
	sample := `{"level":"high","findings":[{"file":"calc.py","line":3,"summary":"Loop skips xs[0].","short_summary":"average skips first element","failure_scenario":"average([2,4]) returns 2.0","category":"correctness","severity":"important","verdict":"CONFIRMED"},{"file":"calc.py","line":10,"summary":"last_n(xs,0) returns all elements.","failure_scenario":"last_n([1,2],0) returns [1,2]","category":"correctness","severity":"pre_existing","verdict":"PLAUSIBLE","outcome":"skipped"},{"file":"calc.py","line":120,"summary":"Fixed thing.","failure_scenario":"x","severity":"nit","outcome":"fixed"},{"file":"util/other.py","summary":"No line, no change needed.","failure_scenario":"y","category":"a-very-long-category-slug-here-xyz","severity":"nit","outcome":"no_change_needed"},{"file":"util/other.py","line":7,"summary":"Plain finding without severity or verdict.","failure_scenario":"z"}]}`
	low := `{"level":"low","findings":[{"file":"calc.py","line":2,"summary":"The summation loop starts at index 1, so it skips the first value and computes an incorrect average. Include index 0 in the sum.","failure_scenario":"For input [2, 4], the loop omits the first element and produces 2.0 instead of the average 3.0.","category":"correctness","severity":"important"}]}`
	for _, c := range []struct {
		golden, input string
		width         int
		detailed      bool
	}{
		{"wide120", sample, 120, false},
		{"ctrlo120", sample, 120, true},
		{"narrow44", sample, 44, false},
		{"low120", low, 120, false},
		{"empty44", `{"findings":[]}`, 44, false},
	} {
		t.Run(c.golden, func(t *testing.T) {
			want, err := os.ReadFile("testdata/reportfindings/" + c.golden + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			m := New()
			f := newFx(t).withModel(m)
			f.at = t0.Add(-time.Minute)
			f.startTurn("T1", "x")
			var args map[string]any
			if err := json.Unmarshal([]byte(c.input), &args); err != nil {
				t.Fatal(err)
			}
			f.call("T1", "c1", "ReportFindings", args)
			f.toolStarted("T1", "c1", "ReportFindings")
			f.resultWith("T1", "c1", "5 findings reported.", false, nil)
			f.toolEnded("T1", "c1", "ReportFindings", false)
			o := opts()
			o.Detailed = c.detailed
			scr := screenText(m, f.s, c.width, 60, o)
			var got []string
			in := false
			for _, l := range strings.Split(scr, "\n") {
				l = strings.TrimRight(l, " ")
				if strings.HasPrefix(l, "● Code review") {
					in = true
				} else if in && (strings.HasPrefix(l, "●") && !strings.HasPrefix(l, "● ") || l == "" || strings.HasPrefix(l, "✻")) {
					break
				}
				if in {
					got = append(got, l)
				}
			}
			// Claude Code's connector is "⎿ " and a no-break space, as sxh's.
			w := string(want)
			if g := strings.Join(got, "\n") + "\n"; g != w {
				t.Errorf("card differs from Claude Code's:\n--- got\n%s--- want\n%s", g, w)
			}
		})
	}
}

func TestReportFindingsArg(t *testing.T) {
	for in, want := range map[string]string{
		`{"findings":[]}`:                    "review · 0 findings",
		`{"level":"low","findings":[{}]}`:    "low · 1 finding",
		`{"level":"max","findings":[{},{}]}`: "max · 2 findings",
	} {
		if got := reportFindingsArg(json.RawMessage(in)); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

// The card's colours: the verdict's dot, the line and the file in the
// suggestion colour, the important tag in the error colour, the other
// tags, the category and an outcome dim, a fixed finding's green check.
func TestReportFindingsCardColours(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	var args map[string]any
	_ = json.Unmarshal([]byte(`{"level":"high","findings":[{"file":"calc.py","line":3,"summary":"A.","failure_scenario":"s","category":"correctness","severity":"important","verdict":"CONFIRMED"},{"file":"calc.py","line":10,"summary":"B.","failure_scenario":"s","severity":"pre_existing","verdict":"PLAUSIBLE","outcome":"skipped"},{"file":"calc.py","line":12,"summary":"C.","failure_scenario":"s","outcome":"fixed"}]}`), &args)
	f.call("T1", "c1", "ReportFindings", args)
	f.toolStarted("T1", "c1", "ReportFindings")
	f.resultWith("T1", "c1", "3 findings reported.", false, nil)
	f.toolEnded("T1", "c1", "ReportFindings", false)
	o := opts()
	scr := strings.Join(m.View(f.s, 120, 40, o), "\n")
	th := o.Theme
	for _, want := range []string{
		th.Render(theme.Suggestion, "calc.py"),
		th.Render(theme.Error, "●"),
		th.Render(theme.Warning, "●"),
		th.Render(theme.Success, "✓"),
		th.Render(theme.Suggestion, "3"),
		th.Render(theme.Error, "[important]"),
		th.Render(theme.Subtle, "[pre-existing]"),
		th.Render(theme.Subtle, "[correctness]"),
		th.Render(theme.Subtle, " [skipped]"),
	} {
		if !strings.Contains(scr, want) {
			t.Errorf("missing %q in:\n%s", want, scr)
		}
	}
}

// Claude Code 2.1.353, live (docs/cc-parity/captures/cc-2.1.353/
// code-review/reportfindings-row-order.txt and reportfindings-row-
// stack.txt): the findings of a stack review are grouped by file and
// branch, in the order the pairs first appear; the heading names the
// branch, a finding with no branch has the file alone, and a long
// heading wraps.
func TestReportFindingsGroupsByFileAndBranch(t *testing.T) {
	for _, name := range []string{"order", "stack"} {
		t.Run(name, func(t *testing.T) {
			dir := "../../../docs/cc-parity/captures/cc-2.1.353/code-review/"
			raw, err := os.ReadFile(dir + "stub-reportfindings-row-" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var stub struct {
				Rules []struct {
					Reply struct {
						Content []struct {
							Name  string         `json:"name"`
							Input map[string]any `json:"input"`
						} `json:"content"`
					} `json:"reply"`
				} `json:"rules"`
			}
			if err := json.Unmarshal(raw, &stub); err != nil {
				t.Fatal(err)
			}
			var args map[string]any
			for _, r := range stub.Rules {
				for _, b := range r.Reply.Content {
					if b.Name == "ReportFindings" {
						args = b.Input
					}
				}
			}
			if args == nil {
				t.Fatal("no ReportFindings call in the stub's script")
			}
			capture, err := os.ReadFile(dir + "reportfindings-row-" + name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			card := func(scr string) string {
				var got []string
				in := false
				for _, l := range strings.Split(scr, "\n") {
					l = strings.TrimRight(l, " ")
					if strings.HasPrefix(l, "● Code review") {
						in = true
					} else if in && !strings.HasPrefix(l, "  ") {
						break
					}
					if in {
						got = append(got, l)
					}
				}
				return strings.Join(got, "\n")
			}
			want := card(string(capture))
			if !strings.Contains(want, "(branch layer-a)") {
				t.Fatalf("capture has no card:\n%s", capture)
			}
			m := New()
			f := newFx(t).withModel(m)
			f.at = t0.Add(-time.Minute)
			f.startTurn("T1", "x")
			f.call("T1", "c1", "ReportFindings", args)
			f.toolStarted("T1", "c1", "ReportFindings")
			f.resultWith("T1", "c1", "Findings reported.", false, nil)
			f.toolEnded("T1", "c1", "ReportFindings", false)
			if got := card(screenText(m, f.s, 140, 60, opts())); got != want {
				t.Errorf("card differs from Claude Code's:\n--- got\n%s\n--- want\n%s", got, want)
			}
		})
	}
}
