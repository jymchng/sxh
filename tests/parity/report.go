package parity

import (
	"fmt"
	"sort"
	"strings"
)

// RunSummary is one run in the report.
type RunSummary struct {
	Run      string `json:"run"`
	Desc     string `json:"description,omitempty"`
	CCExit   int    `json:"cc_exit"`
	SxhExit  int    `json:"sxh_exit"`
	CCReqs   int    `json:"cc_requests"`
	SxhReqs  int    `json:"sxh_requests"`
	Diffs    int    `json:"diffs"`
	CCError  string `json:"cc_error,omitempty"`
	SxhError string `json:"sxh_error,omitempty"`
	Mode     string `json:"mode"`
	// Screens of interactive runs, normalized.
	CCScreens  map[string]string `json:"cc_screens,omitempty"`
	SxhScreens map[string]string `json:"sxh_screens,omitempty"`
}

// Report is the machine-readable report.
type Report struct {
	Generated string       `json:"generated"`
	CCVersion string       `json:"cc_version"`
	SxhCommit string       `json:"sxh_version"`
	Runs      []RunSummary `json:"runs"`
	Diffs     []Diff       `json:"diffs"`
	Known     []*Known     `json:"known"`
}

var classTitles = map[string]string{
	"a": "sxh bugs (class a)",
	"":  "Not yet classified",
	"b": "Owner-approved deviations (class b, docs/differences-from-cc.md)",
	"c": "Environment differences (class c)",
	"i": "Information: Claude Code facts the harness recorded (class i)",
}

// Markdown renders the report.
func (r *Report) Markdown(intro string) string {
	var b strings.Builder
	b.WriteString(intro)
	fmt.Fprintf(&b, "\nGenerated %s from Claude Code %s and sxh %s.\n\n", r.Generated, r.CCVersion, r.SxhCommit)

	counts := map[string]int{}
	groups := map[string]int{}
	seen := map[string]bool{}
	for _, d := range r.Diffs {
		counts[d.Class]++
		key := d.Class + "|" + groupKey(d)
		if !seen[key] {
			seen[key] = true
			groups[d.Class]++
		}
	}
	b.WriteString("## Summary\n\n| Class | Findings | Differences |\n|---|---|---|\n")
	for _, c := range []string{"a", "", "b", "c", "i"} {
		fmt.Fprintf(&b, "| %s | %d | %d |\n", classTitles[c], groups[c], counts[c])
	}
	b.WriteString("\nA finding groups the differences one cause explains (one entry of tests/parity/known.json, or one field when unclassified); the differences count every run and request it shows in.\n\n")

	b.WriteString("## Runs\n\n| Run | Claude Code exit | sxh exit | Requests (CC / sxh) | Differences |\n|---|---|---|---|---|\n")
	for _, s := range r.Runs {
		ex := func(code int, errText string) string {
			if errText != "" {
				return "error: " + mdCell(errText)
			}
			if s.Mode == ModeTUI {
				return "-"
			}
			return fmt.Sprint(code)
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %d / %d | %d |\n", s.Run, ex(s.CCExit, s.CCError), ex(s.SxhExit, s.SxhError), s.CCReqs, s.SxhReqs, s.Diffs)
	}
	b.WriteString("\n")

	for _, c := range []string{"a", "", "b", "c", "i"} {
		ds := filter(r.Diffs, c)
		if len(ds) == 0 {
			continue
		}
		fmt.Fprintf(&b, "## %s\n\n", classTitles[c])
		for _, g := range grouped(ds) {
			first := g[0]
			title := first.Note
			if title == "" {
				title = "`" + first.Field + "`"
			}
			fmt.Fprintf(&b, "### %s\n\n", title)
			if first.Known != "" {
				fmt.Fprintf(&b, "- Id: `%s`\n", first.Known)
			}
			if first.Location != "" {
				fmt.Fprintf(&b, "- Location: %s\n", first.Location)
			}
			if k := r.known(first.Known); k != nil && k.Note != "" {
				fmt.Fprintf(&b, "- %s\n", k.Note)
			}
			runs := map[string]bool{}
			fields := map[string]bool{}
			for _, d := range g {
				runs[d.Run] = true
				fields[d.Field] = true
			}
			fmt.Fprintf(&b, "- Runs (%d): %s\n", len(runs), codeList(keysOf(runs), 12))
			fmt.Fprintf(&b, "- Fields (%d): %s\n", len(fields), codeList(keysOf(fields), 8))
			// One example per distinct field, at most four.
			shown := map[string]bool{}
			n := 0
			for _, d := range g {
				if shown[d.Field] || n == 4 {
					continue
				}
				shown[d.Field] = true
				n++
				fmt.Fprintf(&b, "\n  `%s` in `%s` (%s):\n", d.Field, d.Run, d.Where)
				if strings.HasPrefix(d.Field, "screen.") {
					continue // the screens are in the appendix
				}
				if d.Detail != "" && (len(d.CC) > 300 || len(d.Sxh) > 300) {
					fmt.Fprintf(&b, "\n  ```\n%s\n  ```\n", indent(d.Detail))
					continue
				}
				fmt.Fprintf(&b, "  - Claude Code: %s\n  - sxh: %s\n", value(d.CC), value(d.Sxh))
				if d.Detail != "" {
					fmt.Fprintf(&b, "  - %s\n", strings.ReplaceAll(d.Detail, "\n", "; "))
				}
			}
			b.WriteString("\n")
		}
	}

	var tui []RunSummary
	for _, s := range r.Runs {
		if s.Mode == ModeTUI {
			tui = append(tui, s)
		}
	}
	if len(tui) > 0 {
		b.WriteString("## Appendix: screens\n\nThe screens of the interactive runs (120x40, tmux), normalized.\n\n")
		for _, s := range tui {
			fmt.Fprintf(&b, "### `%s`\n\n", s.Run)
			for _, name := range union(keysOf(s.CCScreens), keysOf(s.SxhScreens)) {
				fmt.Fprintf(&b, "<details><summary>%s</summary>\n\nClaude Code:\n\n```\n%s\n```\n\nsxh:\n\n```\n%s\n```\n\n</details>\n\n", name, s.CCScreens[name], s.SxhScreens[name])
			}
		}
	}
	return b.String()
}

func (r *Report) known(id string) *Known {
	for _, k := range r.Known {
		if k.ID == id {
			return k
		}
	}
	return nil
}

func groupKey(d Diff) string {
	if d.Known != "" {
		return "k:" + d.Known
	}
	return "f:" + d.Field
}

func filter(ds []Diff, class string) []Diff {
	var out []Diff
	for _, d := range ds {
		if d.Class == class {
			out = append(out, d)
		}
	}
	return out
}

func grouped(ds []Diff) [][]Diff {
	m := map[string][]Diff{}
	var order []string
	for _, d := range ds {
		k := groupKey(d)
		if _, ok := m[k]; !ok {
			order = append(order, k)
		}
		m[k] = append(m[k], d)
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i] < order[j] })
	out := make([][]Diff, 0, len(order))
	for _, k := range order {
		out = append(out, m[k])
	}
	return out
}

func codeList(l []string, max int) string {
	var out []string
	for i, s := range l {
		if i == max {
			out = append(out, fmt.Sprintf("and %d more", len(l)-max))
			break
		}
		out = append(out, "`"+s+"`")
	}
	return strings.Join(out, ", ")
}

func value(s string) string {
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	if s == absent {
		return "(absent)"
	}
	return "`" + strings.ReplaceAll(strings.ReplaceAll(s, "`", "'"), "\n", "⏎") + "`"
}

func mdCell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ")
}

func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n")
}

// Finding is one group of differences in the JSON report.
type Finding struct {
	Class    string   `json:"class"`
	Known    string   `json:"known,omitempty"`
	Title    string   `json:"title"`
	Location string   `json:"location,omitempty"`
	Note     string   `json:"note,omitempty"`
	Count    int      `json:"count"`
	Runs     []string `json:"runs"`
	Fields   []string `json:"fields"`
	Example  Diff     `json:"example"`
}

// CompactReport is the JSON report: the findings with their runs,
// fields and one example each (every difference with its values is in
// the runs' files).
type CompactReport struct {
	Generated string       `json:"generated"`
	CCVersion string       `json:"cc_version"`
	SxhCommit string       `json:"sxh_version"`
	Runs      []RunSummary `json:"runs"`
	Findings  []Finding    `json:"findings"`
}

// Compact builds the JSON report.
func (r *Report) Compact() *CompactReport {
	out := &CompactReport{Generated: r.Generated, CCVersion: r.CCVersion, SxhCommit: r.SxhCommit}
	for _, s := range r.Runs {
		s.CCScreens, s.SxhScreens = nil, nil
		out.Runs = append(out.Runs, s)
	}
	for _, c := range []string{"a", "", "b", "c", "i"} {
		for _, g := range grouped(filter(r.Diffs, c)) {
			first := g[0]
			f := Finding{Class: c, Known: first.Known, Title: first.Note, Location: first.Location, Count: len(g)}
			if f.Title == "" {
				f.Title = first.Field
			}
			if k := r.known(first.Known); k != nil {
				f.Note = k.Note
			}
			runs, fields := map[string]bool{}, map[string]bool{}
			for _, d := range g {
				runs[d.Run], fields[d.Field] = true, true
			}
			f.Runs, f.Fields = keysOf(runs), keysOf(fields)
			ex := first
			ex.CC, ex.Sxh, ex.Detail = clipText(ex.CC, 600), clipText(ex.Sxh, 600), clipText(ex.Detail, 1500)
			f.Example = ex
			out.Findings = append(out.Findings, f)
		}
	}
	return out
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n] + "…"
}
