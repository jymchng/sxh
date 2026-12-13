package insights

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// sectionMaxTokens is every section prompt's output limit.
const sectionMaxTokens = 8192

// Insights are the report sections the model wrote, by name, in Claude
// Code's order (failed sections are absent).
type Insights struct {
	names []string
	raw   map[string]json.RawMessage
}

// Has reports whether section name was written.
func (in *Insights) Has(name string) bool { _, ok := in.raw[name]; return ok }

// Decode decodes section name into v (false when absent or invalid).
func (in *Insights) Decode(name string, v any) bool {
	raw, ok := in.raw[name]
	return ok && json.Unmarshal(raw, v) == nil
}

func (in *Insights) set(name string, raw json.RawMessage) {
	if in.raw == nil {
		in.raw = map[string]json.RawMessage{}
	}
	if _, ok := in.raw[name]; !ok {
		in.names = append(in.names, name)
	}
	in.raw[name] = raw
}

// JSON is the sections as one object, indented by 2 (JSON.stringify(w,
// null, 2)).
func (in *Insights) JSON() string {
	var b bytes.Buffer
	if len(in.names) == 0 {
		return "{}"
	}
	b.WriteString("{\n")
	for i, n := range in.names {
		var v bytes.Buffer
		if json.Indent(&v, in.raw[n], "  ", "  ") != nil {
			v.Reset()
			v.Write(in.raw[n])
		}
		k, _ := json.Marshal(n)
		b.WriteString("  " + string(k) + ": " + v.String())
		if i < len(in.names)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}")
	return b.String()
}

// section runs one section prompt (Claude Code's Ue): the parsed JSON
// object of the answer, or nil.
func section(ctx context.Context, model Model, prompt, data string) json.RawMessage {
	// Claude Code 2.1.346 opens each /insights request with its helper
	// marker line (live capture, captures/cc-2.1.346/bundled-skills).
	text, err := model(ctx, ccprompt.HelperMarker+prompt+"\n\nDATA:\n"+data, sectionMaxTokens)
	if err != nil || text == "" {
		return nil
	}
	m := jsonObject.FindString(text)
	if m == "" || !json.Valid([]byte(m)) {
		return nil
	}
	return json.RawMessage(m)
}

func topEntries(m map[string]int, n int) [][2]any {
	e := sortedCounts(m)
	if len(e) > n {
		e = e[:n]
	}
	if e == nil {
		e = [][2]any{}
	}
	return e
}

// orderedJSON marshals key/value pairs in order, indented by 2.
func orderedJSON(kv ...any) string {
	var b bytes.Buffer
	b.WriteString("{")
	for i := 0; i < len(kv); i += 2 {
		if i > 0 {
			b.WriteString(",")
		}
		k, _ := json.Marshal(kv[i])
		v, _ := json.Marshal(kv[i+1])
		b.WriteString(string(k) + ":" + string(v))
	}
	b.WriteString("}")
	var out bytes.Buffer
	_ = json.Indent(&out, b.Bytes(), "", "  ")
	return out.String()
}

// sectionData is the DATA block of the section prompts (Claude Code's
// Gt r).
func sectionData(d Data, facets []*Facets) string {
	var sums, frictions, instructions []string
	for i, f := range facets {
		if i < 50 {
			sums = append(sums, "- "+f.BriefSummary+" ("+f.Outcome+", "+f.ClaudeHelpfulness+")")
		}
	}
	for _, f := range facets {
		if f.FrictionDetail != "" && len(frictions) < 20 {
			frictions = append(frictions, "- "+f.FrictionDetail)
		}
	}
	for _, f := range facets {
		for _, u := range f.UserInstructions {
			if len(instructions) < 15 {
				instructions = append(instructions, "- "+u)
			}
		}
	}
	instr := strings.Join(instructions, "\n")
	if instr == "" {
		instr = "None captured"
	}
	return orderedJSON(
		"sessions", d.TotalSessions, "analyzed", d.SessionsWithFacets, "date_range", d.DateRange,
		"messages", d.TotalMessages, "hours", int(math.Round(d.TotalDurationHours)), "commits", d.GitCommits,
		"top_tools", topEntries(d.ToolCounts, 8), "top_goals", topEntries(d.GoalCategories, 8),
		"outcomes", d.Outcomes, "satisfaction", d.Satisfaction, "friction", d.Friction,
		"success", d.Success, "languages", d.Languages,
	) + "\n\nSESSION SUMMARIES:\n" + strings.Join(sums, "\n") +
		"\n\nFRICTION DETAILS:\n" + strings.Join(frictions, "\n") +
		"\n\nUSER INSTRUCTIONS TO THE MODEL:\n" + instr
}

type (
	areaList struct {
		Areas []struct {
			Name         string `json:"name"`
			SessionCount any    `json:"session_count"`
			Description  string `json:"description"`
		} `json:"areas"`
	}
	interactionStyle struct {
		Narrative  string `json:"narrative"`
		KeyPattern string `json:"key_pattern"`
	}
	whatWorks struct {
		Intro     string `json:"intro"`
		Workflows []struct {
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"impressive_workflows"`
	}
	frictionAnalysis struct {
		Intro      string `json:"intro"`
		Categories []struct {
			Category    string   `json:"category"`
			Description string   `json:"description"`
			Examples    []string `json:"examples"`
		} `json:"categories"`
	}
	suggestions struct {
		ClaudeMd []struct {
			Addition       string `json:"addition"`
			Why            string `json:"why"`
			PromptScaffold string `json:"prompt_scaffold"`
			Where          string `json:"where"`
		} `json:"claude_md_additions"`
		Features []struct {
			Feature     string `json:"feature"`
			OneLiner    string `json:"one_liner"`
			WhyForYou   string `json:"why_for_you"`
			ExampleCode string `json:"example_code"`
		} `json:"features_to_try"`
		Patterns []struct {
			Title          string `json:"title"`
			Suggestion     string `json:"suggestion"`
			Detail         string `json:"detail"`
			CopyablePrompt string `json:"copyable_prompt"`
		} `json:"usage_patterns"`
	}
	horizon struct {
		Intro         string `json:"intro"`
		Opportunities []struct {
			Title          string `json:"title"`
			WhatsPossible  string `json:"whats_possible"`
			HowToTry       string `json:"how_to_try"`
			CopyablePrompt string `json:"copyable_prompt"`
		} `json:"opportunities"`
	}
	funEnding struct {
		Headline string `json:"headline"`
		Detail   string `json:"detail"`
	}
	atAGlance struct {
		WhatsWorking       string `json:"whats_working"`
		WhatsHindering     string `json:"whats_hindering"`
		QuickWins          string `json:"quick_wins"`
		AmbitiousWorkflows string `json:"ambitious_workflows"`
	}
)

// Sections asks the model for every report section, then the At a
// Glance summary from them (Claude Code's Gt).
func Sections(ctx context.Context, model Model, d Data, facets []*Facets) *Insights {
	data := sectionData(d, facets)
	results := make([]json.RawMessage, len(sectionPrompts))
	var wg sync.WaitGroup
	for i, p := range sectionPrompts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = section(ctx, model, p.prompt, data)
		}()
	}
	wg.Wait()
	in := &Insights{}
	for i, p := range sectionPrompts {
		if results[i] != nil {
			in.set(p.name, results[i])
		}
	}
	lines := func(items []string) string { return strings.Join(items, "\n") }
	var areas areaList
	var works whatWorks
	var fr frictionAnalysis
	var sug suggestions
	var hz horizon
	in.Decode("project_areas", &areas)
	in.Decode("what_works", &works)
	in.Decode("friction_analysis", &fr)
	in.Decode("suggestions", &sug)
	in.Decode("on_the_horizon", &hz)
	var x, k, dd, r, re, te []string
	for _, a := range areas.Areas {
		x = append(x, "- "+a.Name+": "+a.Description)
	}
	for _, w := range works.Workflows {
		k = append(k, "- "+w.Title+": "+w.Description)
	}
	for _, c := range fr.Categories {
		dd = append(dd, "- "+c.Category+": "+c.Description)
	}
	for _, f := range sug.Features {
		r = append(r, "- "+f.Feature+": "+f.OneLiner)
	}
	for _, p := range sug.Patterns {
		re = append(re, "- "+p.Title+": "+p.Suggestion)
	}
	for _, o := range hz.Opportunities {
		te = append(te, "- "+o.Title+": "+o.WhatsPossible)
	}
	values := []string{data, lines(x), lines(k), lines(dd), lines(r), lines(re), lines(te)}
	var b strings.Builder
	for i, part := range glanceParts {
		b.WriteString(part)
		if i < len(values) {
			b.WriteString(values[i])
		}
	}
	if g := section(ctx, model, b.String(), ""); g != nil {
		in.set("at_a_glance", g)
	}
	return in
}

// sortedKeys lists a map's keys by name.
func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
