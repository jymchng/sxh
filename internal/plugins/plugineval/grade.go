package plugineval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Verdict is one grader's result on one run.
type Verdict struct {
	Name   string  `json:"name"`
	Type   string  `json:"type"`
	Weight float64 `json:"weight"`
	Passed bool    `json:"passed"`
	// Scored is false for a grader left out of the score (a two-arm
	// run's with-only graders).
	Scored bool   `json:"scored"`
	Reason string `json:"reason,omitempty"`
	// Skipped: a paid grader not run (the cost ceiling was reached).
	Skipped bool `json:"skipped,omitempty"`
}

// runView is what the graders see of a run.
type runView struct {
	trace     Trace
	workspace string
	created   []string
	mockCalls string
	caseDir   string
	evalDir   string
	plugin    string
}

// Judge answers a grading prompt with the judge model; it returns the
// answer text and its cost.
type Judge func(ctx context.Context, prompt string) (string, float64, error)

// excluded reports whether a grader is left out of a two-arm run's
// score: arm with-only, and (unless arm both) a Skill tool check or a
// check of mock calls, which only the plugin arm can pass.
func excluded(g Grader) bool {
	if g.Arm == "both" {
		return false
	}
	if g.Arm == "with-only" {
		return true
	}
	if g.Type == GradeToolUsed && g.Tool == "Skill" {
		return true
	}
	return targetName(g.Target) == "mock_calls" || targetName(g.Focus) == "mock_calls"
}

func targetName(t any) string {
	switch v := t.(type) {
	case string:
		return v
	case map[string]any:
		if s, _ := v["source"].(string); s != "" {
			return s
		}
	}
	return ""
}

// target returns the text a regex or llm grader looks at.
func (v runView) target(t any) (string, error) {
	switch name := targetName(t); name {
	case "", "last_message":
		return v.trace.LastMessage, nil
	case "trace":
		return v.trace.Text, nil
	case "files":
		return strings.Join(v.created, "\n"), nil
	case "mock_calls":
		return v.mockCalls, nil
	case "file":
		m, _ := t.(map[string]any)
		p, _ := m["path"].(string)
		abs, err := inside(v.workspace, p)
		if err != nil {
			return "", err
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			return "", fmt.Errorf("%s: no such file in the workspace", p)
		}
		return string(b), nil
	default:
		return "", fmt.Errorf("unknown target %q", name)
	}
}

// inside resolves rel under root, refusing a path that leaves it.
func inside(root, rel string) (string, error) {
	clean := filepath.Clean(rel)
	if rel == "" || filepath.IsAbs(rel) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%q must be a relative path inside the workspace", rel)
	}
	return filepath.Join(root, clean), nil
}

// grade runs one grader.
func grade(ctx context.Context, g Grader, v runView, judge Judge) (bool, string, float64) {
	switch g.Type {
	case GradeRegex:
		text, err := v.target(g.Target)
		if err != nil {
			return false, err.Error(), 0
		}
		re, err := compile(g.Pattern, g.Flags)
		if err != nil {
			return false, err.Error(), 0
		}
		n := len(re.FindAllStringIndex(text, -1))
		switch {
		case g.Match == "" || g.Match == "contains":
			return n > 0, fmt.Sprintf("%d match(es)", n), 0
		case g.Match == "not_contains":
			return n == 0, fmt.Sprintf("%d match(es)", n), 0
		case strings.HasPrefix(g.Match, "count:"):
			want, err := strconv.Atoi(strings.TrimPrefix(g.Match, "count:"))
			if err != nil {
				return false, "invalid match " + g.Match, 0
			}
			return n == want, fmt.Sprintf("%d match(es), want %d", n, want), 0
		}
		return false, "invalid match " + g.Match, 0
	case GradeToolUsed:
		n, err := countCalls(v.trace.Calls, g.Tool, g.InputMatch)
		if err != nil {
			return false, err.Error(), 0
		}
		lo, hi := 1, -1
		if g.Min != nil {
			lo = *g.Min
		}
		if g.Max != nil {
			hi = *g.Max
		}
		ok := n >= lo && (hi < 0 || n <= hi)
		return ok, fmt.Sprintf("%s called %d time(s)", g.Tool, n), 0
	case GradeToolOrder:
		b, err := firstCall(v.trace.Calls, g.Before)
		if err != nil {
			return false, err.Error(), 0
		}
		a, err := firstCall(v.trace.Calls, g.After)
		if err != nil {
			return false, err.Error(), 0
		}
		switch {
		case b < 0:
			return false, "the 'before' tool was not called", 0
		case a < 0:
			return false, "the 'after' tool was not called", 0
		}
		return b < a, fmt.Sprintf("before at call %d, after at call %d", b+1, a+1), 0
	case GradeFileExists:
		want := g.Exists == nil || *g.Exists
		found := false
		for _, f := range v.created {
			if ok, _ := filepath.Match(filepath.ToSlash(filepath.Clean(g.Path)), f); ok || f == filepath.ToSlash(filepath.Clean(g.Path)) {
				found = true
				break
			}
		}
		return found == want, map[bool]string{true: g.Path + " was created", false: g.Path + " was not created"}[found], 0
	case GradeLLM, GradeBaseline:
		return judgeVotes(ctx, g, v, judge)
	}
	return false, "unknown grader type", 0
}

// callSpec reads a tool_order side: a tool name or {tool, input_match}.
func callSpec(s any) (tool, input string, err error) {
	switch v := s.(type) {
	case string:
		return v, "", nil
	case map[string]any:
		tool, _ = v["tool"].(string)
		input, _ = v["input_match"].(string)
		if tool != "" {
			return tool, input, nil
		}
	}
	return "", "", fmt.Errorf("a tool_order side must be a tool name or {tool, input_match}")
}

func callMatches(c ToolCall, tool string, in *regexp.Regexp) bool {
	if c.Name != tool {
		return false
	}
	return in == nil || in.Match(c.Input)
}

func countCalls(calls []ToolCall, tool, inputMatch string) (int, error) {
	var re *regexp.Regexp
	if inputMatch != "" {
		var err error
		if re, err = regexp.Compile(inputMatch); err != nil {
			return 0, fmt.Errorf("invalid input_match: %v", err)
		}
	}
	n := 0
	for _, c := range calls {
		if callMatches(c, tool, re) {
			n++
		}
	}
	return n, nil
}

func firstCall(calls []ToolCall, spec any) (int, error) {
	tool, input, err := callSpec(spec)
	if err != nil {
		return -1, err
	}
	var re *regexp.Regexp
	if input != "" {
		if re, err = regexp.Compile(input); err != nil {
			return -1, fmt.Errorf("invalid input_match: %v", err)
		}
	}
	for i, c := range calls {
		if callMatches(c, tool, re) {
			return i, nil
		}
	}
	return -1, nil
}

// judgeVotes asks the judge three times; the grader passes on two PASS
// votes ("A judge model votes PASS on the rubric in at least two of three
// votes").
func judgeVotes(ctx context.Context, g Grader, v runView, judge Judge) (bool, string, float64) {
	if judge == nil {
		return false, "no judge model", 0
	}
	focus := g.Focus
	if g.Type == GradeBaseline && focus == nil {
		focus = "trace"
	}
	text, err := v.target(focus)
	if err != nil {
		return false, err.Error(), 0
	}
	var prompt string
	if g.Type == GradeBaseline {
		ref, err := v.baseline(g.BaselineFile)
		if err != nil {
			return false, err.Error(), 0
		}
		prompt = fmt.Sprintf("You are grading a run of an AI coding agent against a reference transcript.\n\nCriteria:\n%s\n\n<reference>\n%s\n</reference>\n\n<run>\n%s\n</run>\n\nDoes the run meet the criteria compared with the reference? Answer PASS or FAIL on the first line, then one sentence of reasons.", g.Criteria, ref, text)
	} else {
		prompt = fmt.Sprintf("You are grading the output of an AI coding agent.\n\nRubric:\n%s\n\n<output>\n%s\n</output>\n\nDoes the output meet the rubric? Answer PASS or FAIL on the first line, then one sentence of reasons.", g.Criteria, text)
	}
	pass, cost := 0, 0.0
	var reasons []string
	for i := 0; i < 3; i++ {
		ans, c, err := judge(ctx, prompt)
		cost += c
		if err != nil {
			reasons = append(reasons, "judge error: "+err.Error())
			continue
		}
		first := strings.ToUpper(strings.TrimSpace(strings.SplitN(strings.TrimSpace(ans), "\n", 2)[0]))
		if strings.HasPrefix(strings.Trim(first, "*# "), "PASS") {
			pass++
		}
		reasons = append(reasons, strings.TrimSpace(ans))
		if pass >= 2 || i+1-pass >= 2 {
			break
		}
	}
	reason := fmt.Sprintf("%d of 3 votes PASS", pass)
	if len(reasons) > 0 {
		reason += ": " + oneLine(reasons[len(reasons)-1])
	}
	return pass >= 2, reason, cost
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// baseline reads a baseline grader's reference transcript: a relative
// path inside the case, the suite or the plugin under test.
func (v runView) baseline(rel string) (string, error) {
	for _, root := range []string{v.caseDir, v.evalDir, v.plugin} {
		if root == "" {
			continue
		}
		abs, err := inside(root, rel)
		if err != nil {
			return "", fmt.Errorf("a baseline grader's baseline_file must be a relative path inside the suite or the plugin under test")
		}
		if b, err := os.ReadFile(abs); err == nil {
			t := ParseTrace(b)
			if t.Text != "" {
				return t.Text, nil
			}
			return string(b), nil
		}
	}
	return "", fmt.Errorf("baseline_file %s not found", rel)
}
