package plugineval

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
)

// WriteTable prints the human summary (docs plugin-evals):
//
//	CASE        WITH  W/OUT Δ      RUNS COST    NOTES
//	first-case  1.00  0.33  +0.67  6    $0.41
//
//	1 case(s) · mean Δ +0.67 · 74s · $0.41
//
// A single-arm run has SCORE and PASS% columns instead.
func WriteTable(w io.Writer, res *Result) {
	tw := tabwriter.NewWriter(w, 0, 0, 1, ' ', 0)
	two := res.Ablation == AblationWithWithout
	if two {
		fmt.Fprintln(tw, "CASE\tWITH \tW/OUT\tΔ     \tRUNS\tCOST   \tNOTES")
	} else {
		fmt.Fprintln(tw, "CASE\tSCORE\tPASS%\tRUNS\tCOST   \tNOTES")
	}
	for _, c := range res.Cases {
		runs := started(c.Arms.With) + started(c.Arms.Without)
		notes := caseNotes(c)
		if two {
			wo, d := "-", "-"
			if c.Aggregates.ScoreWithout != nil {
				wo = fmt.Sprintf("%.2f", *c.Aggregates.ScoreWithout)
			}
			if c.Aggregates.Delta != nil {
				d = signed(*c.Aggregates.Delta)
			}
			fmt.Fprintf(tw, "%s\t%.2f \t%s \t%s \t%d\t$%.2f  \t%s\n", c.Name, c.Aggregates.Score, wo, d, runs, c.CostUSD, notes)
		} else {
			fmt.Fprintf(tw, "%s\t%.2f \t%3.0f%% \t%d\t$%.2f  \t%s\n", c.Name, c.Aggregates.Score, c.Aggregates.PassRate*100, runs, c.CostUSD, notes)
		}
	}
	_ = tw.Flush()
	fmt.Fprintln(w)
	line := fmt.Sprintf("%d case(s)", len(res.Cases))
	if res.Aggregates.MeanDelta != nil {
		line += " · mean Δ " + signed(*res.Aggregates.MeanDelta)
	} else {
		line += fmt.Sprintf(" · %d passed", res.Aggregates.CasesPassed)
	}
	line += fmt.Sprintf(" · %ds · $%.2f", int(math.Round(res.DurationSeconds)), res.CostUSD)
	if res.Partial {
		line += " · ⚠ partial (" + res.PartialReason + ")"
	}
	fmt.Fprintln(w, line)
}

func signed(f float64) string {
	if f >= 0 {
		return fmt.Sprintf("+%.2f", f)
	}
	return fmt.Sprintf("%.2f", f)
}

// caseNotes summarises what went wrong in a case's runs.
func caseNotes(c CaseResult) string {
	var notes []string
	errs, aborted, skipped, notStarted := 0, 0, 0, 0
	for _, r := range append(append([]RunResult(nil), c.Arms.With...), c.Arms.Without...) {
		switch {
		case r.NotStarted:
			notStarted++
		case r.Aborted:
			aborted++
		case r.Error != "":
			errs++
		}
		if r.SkippedPaidGraders {
			skipped++
		}
	}
	if errs > 0 {
		notes = append(notes, fmt.Sprintf("%d error", errs))
	}
	if aborted > 0 {
		notes = append(notes, fmt.Sprintf("%d aborted", aborted))
	}
	if notStarted > 0 {
		notes = append(notes, fmt.Sprintf("%d not started", notStarted))
	}
	if skipped > 0 {
		notes = append(notes, fmt.Sprintf("%d without paid graders", skipped))
	}
	notes = append(notes, c.Notes...)
	return strings.Join(notes, "; ")
}

// WriteFiles writes aggregate-result.json and report.html into the
// results folder and returns the report's path.
func WriteFiles(res *Result, dir, reportPath string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "aggregate-result.json"), append(b, '\n'), 0o644); err != nil {
		return "", err
	}
	if reportPath == "" {
		reportPath = filepath.Join(dir, "report.html")
	}
	if err := os.MkdirAll(filepath.Dir(reportPath), 0o755); err != nil {
		return "", err
	}
	return reportPath, os.WriteFile(reportPath, []byte(HTML(res)), 0o644)
}

// HTML is the self-contained report: the verdict, the totals and one
// card per case with its prompt, graders and runs.
func HTML(res *Result) string {
	var b strings.Builder
	e := html.EscapeString
	b.WriteString(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Plugin eval: ` + e(res.Plugin.Name) + `</title><style>
body{font:14px/1.5 system-ui,sans-serif;margin:2rem auto;max-width:960px;padding:0 1rem;color:#222}
.tiles{display:flex;gap:1rem;flex-wrap:wrap}.tile{border:1px solid #ddd;border-radius:8px;padding:.5rem 1rem}
.card{border:1px solid #ddd;border-radius:8px;padding:1rem;margin:1rem 0}.chip{border-radius:4px;padding:0 .4rem;font-size:12px}
.chip-pass{background:#dcfce7;color:#166534}.chip-fail{background:#fee2e2;color:#991b1b}pre{white-space:pre-wrap;background:#f6f6f6;padding:.5rem;border-radius:6px}
table{border-collapse:collapse}td,th{padding:2px 8px;text-align:left;border-bottom:1px solid #eee}</style></head><body>`)
	passed := res.Aggregates.CasesPassed == res.Aggregates.CasesTotal && !res.Partial
	verdict := map[bool]string{true: `<span class="chip chip-pass">✓ pass</span>`, false: `<span class="chip chip-fail">✗ fail</span>`}[passed]
	fmt.Fprintf(&b, "<h1>%s %s</h1><p>%d of %d case(s) at or above the threshold %.2f.", e(res.Plugin.Name), verdict, res.Aggregates.CasesPassed, res.Aggregates.CasesTotal, res.Threshold)
	if res.Partial {
		fmt.Fprintf(&b, " Partial run (%s).", e(res.PartialReason))
	}
	b.WriteString("</p><div class=\"tiles\">")
	fmt.Fprintf(&b, `<div class="tile">Score<br><b>%.2f</b></div>`, res.Aggregates.OverallScore)
	if res.Aggregates.MeanDelta != nil {
		fmt.Fprintf(&b, `<div class="tile">Mean Δ<br><b>%s</b></div>`, signed(*res.Aggregates.MeanDelta))
	}
	fmt.Fprintf(&b, `<div class="tile">Cost<br><b>$%.2f</b></div><div class="tile">Time<br><b>%ds</b></div></div>`, res.CostUSD, int(math.Round(res.DurationSeconds)))
	for _, c := range res.Cases {
		chip := map[bool]string{true: `<span class="chip chip-pass">✓ pass</span>`, false: `<span class="chip chip-fail">✗ fail</span>`}[c.Aggregates.Passed]
		fmt.Fprintf(&b, `<div class="card"><h2>%s %s</h2><p>Score %.2f`, e(c.Name), chip, c.Aggregates.Score)
		if c.Aggregates.Delta != nil {
			fmt.Fprintf(&b, " · without the plugin %.2f · Δ %s", *c.Aggregates.ScoreWithout, signed(*c.Aggregates.Delta))
		}
		fmt.Fprintf(&b, " · $%.2f</p>", c.CostUSD)
		if c.Description != "" {
			fmt.Fprintf(&b, "<p>%s</p>", e(c.Description))
		}
		fmt.Fprintf(&b, "<h3>Prompt</h3><pre>%s</pre><h3>Graders</h3><ul>", e(c.Prompt))
		for _, g := range c.Graders {
			fmt.Fprintf(&b, "<li><b>%s</b> (%s, weight %g)</li>", e(g.Name), e(g.Type), g.Weight)
		}
		b.WriteString("</ul><h3>Runs</h3><table><tr><th>Arm</th><th>Run</th><th>Score</th><th>Graders</th><th>Cost</th><th>Notes</th></tr>")
		row := func(arm string, rs []RunResult) {
			for _, r := range rs {
				var gs []string
				for _, v := range r.Graders {
					mark := map[bool]string{true: "✓", false: "✗"}[v.Passed]
					if !v.Scored {
						mark += " (not scored)"
					}
					gs = append(gs, e(v.Name)+" "+mark+" — "+e(v.Reason))
				}
				note := r.Error
				if r.Aborted {
					note = "aborted: " + r.AbortReason
				}
				fmt.Fprintf(&b, "<tr><td>%s</td><td>%d</td><td>%.2f</td><td>%s</td><td>$%.2f</td><td>%s</td></tr>", arm, r.Index+1, r.Score, strings.Join(gs, "<br>"), r.CostUSD, e(note))
			}
		}
		row(ArmWith, c.Arms.With)
		row(ArmWithout, c.Arms.Without)
		b.WriteString("</table></div>")
	}
	for _, le := range res.LoadErrors {
		fmt.Fprintf(&b, `<div class="card"><h2>%s <span class="chip chip-fail">✗ not loaded</span></h2><pre>%s</pre></div>`, e(filepath.Base(le.Dir)), e(le.Error))
	}
	b.WriteString("</body></html>\n")
	return b.String()
}
