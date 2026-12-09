package insights

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// esc is Claude Code's Bm: HTML escaping.
var esc = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace

var (
	boldRe   = regexp.MustCompile(`\*\*(.+?)\*\*`)
	bulletRe = regexp.MustCompile(`(?m)^- `)
)

// bold is Claude Code's Ce: escape, then **x** in bold.
func bold(s string) string { return boldRe.ReplaceAllString(esc(s), "<strong>$1</strong>") }

// plural is Claude Code's O.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// jsNum prints a number as JavaScript does.
func jsNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// labels are Claude Code's lt.
var labels = map[string]string{
	"debug_investigate": "Debug/Investigate", "implement_feature": "Implement Feature", "fix_bug": "Fix Bug",
	"write_script_tool": "Write Script/Tool", "refactor_code": "Refactor Code", "configure_system": "Configure System",
	"create_pr_commit": "Create PR/Commit", "analyze_data": "Analyze Data", "understand_codebase": "Understand Codebase",
	"write_tests": "Write Tests", "write_docs": "Write Docs", "deploy_infra": "Deploy/Infra", "warmup_minimal": "Cache Warmup",
	"fast_accurate_search": "Fast/Accurate Search", "correct_code_edits": "Correct Code Edits",
	"good_explanations": "Good Explanations", "proactive_help": "Proactive Help", "multi_file_changes": "Multi-file Changes",
	"handled_complexity": "Multi-file Changes", "good_debugging": "Good Debugging",
	"misunderstood_request": "Misunderstood Request", "wrong_approach": "Wrong Approach", "buggy_code": "Buggy Code",
	"user_rejected_action": "User Rejected Action", "claude_got_blocked": "Model Got Blocked",
	"user_stopped_early": "User Stopped Early", "wrong_file_or_location": "Wrong File/Location",
	"excessive_changes": "Excessive Changes", "slow_or_verbose": "Slow/Verbose", "tool_failed": "Tool Failed",
	"user_unclear": "User Unclear", "external_issue": "External Issue", "frustrated": "Frustrated",
	"dissatisfied": "Dissatisfied", "likely_satisfied": "Likely Satisfied", "satisfied": "Satisfied", "happy": "Happy",
	"unsure": "Unsure", "neutral": "Neutral", "delighted": "Delighted", "single_task": "Single Task",
	"multi_task": "Multi Task", "iterative_refinement": "Iterative Refinement", "exploration": "Exploration",
	"quick_question": "Quick Question", "fully_achieved": "Fully Achieved", "mostly_achieved": "Mostly Achieved",
	"partially_achieved": "Partially Achieved", "not_achieved": "Not Achieved", "unclear_from_transcript": "Unclear",
	"unhelpful": "Unhelpful", "slightly_helpful": "Slightly Helpful", "moderately_helpful": "Moderately Helpful",
	"very_helpful": "Very Helpful", "essential": "Essential",
}

// satisfactionOrder and outcomeOrder are Claude Code's Jt and Vt.
var (
	satisfactionOrder = []string{"frustrated", "dissatisfied", "likely_satisfied", "satisfied", "happy", "unsure"}
	outcomeOrder      = []string{"not_achieved", "partially_achieved", "mostly_achieved", "fully_achieved", "unclear_from_transcript"}
)

var wordStart = regexp.MustCompile(`\b\w`)

func label(k string) string {
	if l, ok := labels[k]; ok {
		return l
	}
	return wordStart.ReplaceAllStringFunc(strings.ReplaceAll(k, "_", " "), strings.ToUpper)
}

func barRow(label, value string, width float64, color string) string {
	return `<div class="bar-row">
        <div class="bar-label">` + label + `</div>
        <div class="bar-track"><div class="bar-fill" style="width:` + jsNum(width) + `%;background:` + color + `"></div></div>
        <div class="bar-value">` + value + `</div>
      </div>`
}

// bars is Claude Code's de: a bar chart of the top 6 counts, or of the
// given keys in order.
func bars(m map[string]int, color string, order []string) string {
	var rows [][2]any
	if order != nil {
		for _, k := range order {
			if v, ok := m[k]; ok && v > 0 {
				rows = append(rows, [2]any{k, v})
			}
		}
	} else {
		rows = sortedCounts(m)
		if len(rows) > 6 {
			rows = rows[:6]
		}
	}
	if len(rows) == 0 {
		return `<p class="empty">No data</p>`
	}
	top := 0
	for _, r := range rows {
		top = max(top, r[1].(int))
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		v := r[1].(int)
		out[i] = barRow(esc(label(r[0].(string))), strconv.Itoa(v), float64(v)/float64(top)*100, color)
	}
	return strings.Join(out, "\n")
}

// responseBars is Claude Code's qt.
func responseBars(times []float64) string {
	if len(times) == 0 {
		return `<p class="empty">No response time data</p>`
	}
	names := []string{"2-10s", "10-30s", "30s-1m", "1-2m", "2-5m", "5-15m", ">15m"}
	limits := []float64{10, 30, 60, 120, 300, 900}
	counts := make([]int, len(names))
	for _, t := range times {
		i := sort.SearchFloat64s(limits, t)
		if i < len(limits) && limits[i] == t {
			i++
		}
		counts[i]++
	}
	top := 0
	for _, c := range counts {
		top = max(top, c)
	}
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = barRow(n, strconv.Itoa(counts[i]), float64(counts[i])/float64(top)*100, "#6366f1")
	}
	return strings.Join(out, "\n")
}

// hourBars is Claude Code's Kt.
func hourBars(hours []int) string {
	if len(hours) == 0 {
		return `<p class="empty">No time data</p>`
	}
	periods := []struct {
		label string
		from  int
	}{{"Morning (6-12)", 6}, {"Afternoon (12-18)", 12}, {"Evening (18-24)", 18}, {"Night (0-6)", 0}}
	counts := make([]int, len(periods))
	for _, h := range hours {
		for i, p := range periods {
			if h >= p.from && h < p.from+6 {
				counts[i]++
			}
		}
	}
	top := 0
	for _, c := range counts {
		top = max(top, c)
	}
	if top == 0 {
		top = 1
	}
	out := make([]string, len(periods))
	for i, p := range periods {
		out[i] = "\n      " + barRow(p.label, strconv.Itoa(counts[i]), float64(counts[i])/float64(top)*100, "#8b5cf6")
	}
	return `<div id="hour-histogram">` + strings.Join(out, "\n") + `</div>`
}

// hourCounts is Claude Code's Xt: {"hour":count} in hour order.
func hourCounts(hours []int) string {
	c := map[int]int{}
	for _, h := range hours {
		c[h]++
	}
	keys := make([]int, 0, len(c))
	for h := range c {
		keys = append(keys, h)
	}
	sort.Ints(keys)
	parts := make([]string, len(keys))
	for i, h := range keys {
		parts[i] = fmt.Sprintf("%q:%d", strconv.Itoa(h), c[h])
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// paragraphs is Claude Code's narrative formatter (Qt a).
func paragraphs(s string) string {
	if s == "" {
		return ""
	}
	var out []string
	for _, p := range strings.Split(s, "\n\n") {
		g := boldRe.ReplaceAllString(esc(p), "<strong>$1</strong>")
		g = bulletRe.ReplaceAllString(g, "\u2022 ")
		g = strings.ReplaceAll(g, "\n", "<br>")
		out = append(out, "<p>"+g+"</p>")
	}
	return strings.Join(out, "\n")
}

func when(ok bool, s string) string {
	if ok {
		return s
	}
	return ""
}

// glanceHTML is the At a Glance card.
func glanceHTML(in *Insights) string {
	var g atAGlance
	if !in.Decode("at_a_glance", &g) {
		return ""
	}
	return `
    <div class="at-a-glance">
      <div class="glance-title">At a Glance</div>
      <div class="glance-sections">
        ` + when(g.WhatsWorking != "", `<div class="glance-section"><strong>What's working:</strong> `+bold(g.WhatsWorking)+` <a href="#section-wins" class="see-more">Impressive Things You Did `+"→"+`</a></div>`) + `
        ` + when(g.WhatsHindering != "", `<div class="glance-section"><strong>What's hindering you:</strong> `+bold(g.WhatsHindering)+` <a href="#section-friction" class="see-more">Where Things Go Wrong `+"→"+`</a></div>`) + `
        ` + when(g.QuickWins != "", `<div class="glance-section"><strong>Quick wins to try:</strong> `+bold(g.QuickWins)+` <a href="#section-features" class="see-more">Features to Try `+"→"+`</a></div>`) + `
        ` + when(g.AmbitiousWorkflows != "", `<div class="glance-section"><strong>Ambitious workflows:</strong> `+bold(g.AmbitiousWorkflows)+` <a href="#section-horizon" class="see-more">On the Horizon `+"→"+`</a></div>`) + `
      </div>
    </div>
    `
}

// recoHTML is the auto-mode card.
func recoHTML(r *Reco) string {
	if r == nil {
		return ""
	}
	if r.Kind == "switch_to_auto" {
		return `
    <div class="auto-mode-card" id="section-auto-mode">
      <div class="auto-mode-title">Auto mode could have handled up to ~` + localeInt(roughly(r.EstimatedPrompts)) + ` permission prompts for you</div>
      <div class="auto-mode-desc">Across ` + localeInt(r.NonAutoSessions) + ` recent sessions, roughly that many tool calls fell outside sxh's always-safe set ` + "—" + ` each one a potential "can I run this?" interruption. Auto mode approves routine actions automatically and only checks in on risky ones. Press <code>Shift+Tab</code> in any session until the mode indicator shows auto.</div>
      ` + when(r.DestructiveCommands > 0, `<div class="auto-mode-note">It stays careful: `+localeInt(r.DestructiveCommands)+` of those commands looked potentially destructive (force-deletes, history rewrites, and the like) `+"—"+` auto mode reviews actions like these instead of waving them through.</div>`) + `
      <div class="auto-mode-fineprint">Estimated from your local session history; the actual number depends on your allowlist rules.</div>
    </div>
    `
	}
	return `
    <div class="auto-mode-card" id="section-auto-mode">
      <div class="auto-mode-title">Make auto mode smarter: run /auto-mode-setup</div>
      <div class="auto-mode-desc">You already use auto mode, but it doesn't know your environment yet. <code>/auto-mode-setup</code> spends a few minutes mapping your repos, trusted services, and routine commands, then writes the result to your settings ` + "—" + ` auto mode's decisions get noticeably better. One approval at the end, and you can re-run it anytime.</div>
    </div>
    `
}

// sessionCount renders an area's session_count as String() does, and
// its Number() value.
func sessionCount(v any) (string, float64) {
	switch n := v.(type) {
	case float64:
		return jsNum(n), n
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil {
			return n, 0 // NaN: plural
		}
		return n, f
	case nil:
		return "undefined", 0
	}
	return fmt.Sprint(v), 0
}

func areasHTML(in *Insights) string {
	var a areaList
	in.Decode("project_areas", &a)
	if len(a.Areas) == 0 {
		return ""
	}
	var b strings.Builder
	for _, area := range a.Areas {
		s, n := sessionCount(area.SessionCount)
		word := "sessions"
		if n == 1 {
			word = "session"
		}
		b.WriteString(`
        <div class="project-area">
          <div class="area-header">
            <span class="area-name">` + esc(area.Name) + `</span>
            <span class="area-count">~` + esc(s) + ` ` + word + `</span>
          </div>
          <div class="area-desc">` + esc(area.Description) + `</div>
        </div>
      `)
	}
	return `
    <h2 id="section-work">What You Work On</h2>
    <div class="project-areas">
      ` + b.String() + `
    </div>
    `
}

func usageHTML(in *Insights) string {
	var r interactionStyle
	if !in.Decode("interaction_style", &r) || r.Narrative == "" {
		return ""
	}
	return `
    <h2 id="section-usage">How You Use sxh</h2>
    <div class="narrative">
      ` + paragraphs(r.Narrative) + `
      ` + when(r.KeyPattern != "", `<div class="key-insight"><strong>Key pattern:</strong> `+esc(r.KeyPattern)+`</div>`) + `
    </div>
    `
}

func winsHTML(in *Insights) string {
	var m whatWorks
	in.Decode("what_works", &m)
	if len(m.Workflows) == 0 {
		return ""
	}
	var b strings.Builder
	for _, w := range m.Workflows {
		b.WriteString(`
        <div class="big-win">
          <div class="big-win-title">` + esc(w.Title) + `</div>
          <div class="big-win-desc">` + esc(w.Description) + `</div>
        </div>
      `)
	}
	return `
    <h2 id="section-wins">Impressive Things You Did</h2>
    ` + when(m.Intro != "", `<p class="section-intro">`+esc(m.Intro)+`</p>`) + `
    <div class="big-wins">
      ` + b.String() + `
    </div>
    `
}

func frictionHTML(in *Insights) string {
	var k frictionAnalysis
	in.Decode("friction_analysis", &k)
	if len(k.Categories) == 0 {
		return ""
	}
	var b strings.Builder
	for _, c := range k.Categories {
		ex := ""
		if c.Examples != nil {
			var li strings.Builder
			for _, e := range c.Examples {
				li.WriteString("<li>" + esc(e) + "</li>")
			}
			ex = `<ul class="friction-examples">` + li.String() + `</ul>`
		}
		b.WriteString(`
        <div class="friction-category">
          <div class="friction-title">` + esc(c.Category) + `</div>
          <div class="friction-desc">` + esc(c.Description) + `</div>
          ` + ex + `
        </div>
      `)
	}
	return `
    <h2 id="section-friction">Where Things Go Wrong</h2>
    ` + when(k.Intro != "", `<p class="section-intro">`+esc(k.Intro)+`</p>`) + `
    <div class="friction-categories">
      ` + b.String() + `
    </div>
    `
}

func suggestionsHTML(in *Insights) string {
	if !in.Has("suggestions") {
		return ""
	}
	var r suggestions
	in.Decode("suggestions", &r)
	var md, ft, up string
	if len(r.ClaudeMd) > 0 {
		var b strings.Builder
		for n, a := range r.ClaudeMd {
			head := a.PromptScaffold
			if head == "" {
				head = a.Where
			}
			if head == "" {
				head = "Add to CLAUDE.md"
			}
			i := strconv.Itoa(n)
			b.WriteString(`
        <div class="claude-md-item">
          <input type="checkbox" id="cmd-` + i + `" class="cmd-checkbox" checked data-text="` + esc(head) + `\n\n` + esc(a.Addition) + `">
          <label for="cmd-` + i + `">
            <code class="cmd-code">` + esc(a.Addition) + `</code>
            <button class="copy-btn" onclick="copyCmdItem(` + i + `)">Copy</button>
          </label>
          <div class="cmd-why">` + esc(a.Why) + `</div>
        </div>
      `)
		}
		md = `
    <h2 id="section-features">Existing sxh Features to Try</h2>
    <div class="claude-md-section">
      <h3>Suggested CLAUDE.md Additions</h3>
      <p style="font-size: 12px; color: #64748b; margin-bottom: 12px;">Just copy this into sxh to add it to your CLAUDE.md.</p>
      <div class="claude-md-actions">
        <button class="copy-all-btn" onclick="copyAllCheckedClaudeMd()">Copy All Checked</button>
      </div>
      ` + b.String() + `
    </div>
    `
	}
	if len(r.Features) > 0 {
		var b strings.Builder
		for _, f := range r.Features {
			b.WriteString(`
        <div class="feature-card">
          <div class="feature-title">` + esc(f.Feature) + `</div>
          <div class="feature-oneliner">` + esc(f.OneLiner) + `</div>
          <div class="feature-why"><strong>Why for you:</strong> ` + esc(f.WhyForYou) + `</div>
          ` + when(f.ExampleCode != "", `
          <div class="feature-examples">
            <div class="feature-example">
              <div class="example-code-row">
                <code class="example-code">`+esc(f.ExampleCode)+`</code>
                <button class="copy-btn" onclick="copyText(this)">Copy</button>
              </div>
            </div>
          </div>
          `) + `
        </div>
      `)
		}
		ft = `
    <p style="font-size: 13px; color: #64748b; margin-bottom: 12px;">Just copy this into sxh and it'll set it up for you.</p>
    <div class="features-section">
      ` + b.String() + `
    </div>
    `
	}
	if len(r.Patterns) > 0 {
		var b strings.Builder
		for _, p := range r.Patterns {
			b.WriteString(`
        <div class="pattern-card">
          <div class="pattern-title">` + esc(p.Title) + `</div>
          <div class="pattern-summary">` + esc(p.Suggestion) + `</div>
          ` + when(p.Detail != "", `<div class="pattern-detail">`+esc(p.Detail)+`</div>`) + `
          ` + when(p.CopyablePrompt != "", `
          <div class="copyable-prompt-section">
            <div class="prompt-label">Paste into sxh:</div>
            <div class="copyable-prompt-row">
              <code class="copyable-prompt">`+esc(p.CopyablePrompt)+`</code>
              <button class="copy-btn" onclick="copyText(this)">Copy</button>
            </div>
          </div>
          `) + `
        </div>
      `)
		}
		up = `
    <h2 id="section-patterns">New Ways to Use sxh</h2>
    <p style="font-size: 13px; color: #64748b; margin-bottom: 12px;">Just copy this into sxh and it'll walk you through it.</p>
    <div class="patterns-section">
      ` + b.String() + `
    </div>
    `
	}
	return `
    ` + md + `
    ` + ft + `
    ` + up + `
    `
}

func horizonHTML(in *Insights) string {
	var te horizon
	in.Decode("on_the_horizon", &te)
	if len(te.Opportunities) == 0 {
		return ""
	}
	var b strings.Builder
	for _, o := range te.Opportunities {
		b.WriteString(`
        <div class="horizon-card">
          <div class="horizon-title">` + esc(o.Title) + `</div>
          <div class="horizon-possible">` + esc(o.WhatsPossible) + `</div>
          ` + when(o.HowToTry != "", `<div class="horizon-tip"><strong>Getting started:</strong> `+esc(o.HowToTry)+`</div>`) + `
          ` + when(o.CopyablePrompt != "", `<div class="pattern-prompt"><div class="prompt-label">Paste into sxh:</div><code>`+esc(o.CopyablePrompt)+`</code><button class="copy-btn" onclick="copyText(this)">Copy</button></div>`) + `
        </div>
      `)
	}
	return `
    <h2 id="section-horizon">On the Horizon</h2>
    ` + when(te.Intro != "", `<p class="section-intro">`+esc(te.Intro)+`</p>`) + `
    <div class="horizon-section">
      ` + b.String() + `
    </div>
    `
}

func funHTML(in *Insights) string {
	var f funEnding
	if !in.Decode("fun_ending", &f) || f.Headline == "" {
		return ""
	}
	return `
    <div class="fun-ending">
      <div class="fun-headline">"` + esc(f.Headline) + `"</div>
      ` + when(f.Detail != "", `<div class="fun-detail">`+esc(f.Detail)+`</div>`) + `
    </div>
    `
}

func multiClaudingHTML(d Data) string {
	mc := d.MultiClauding
	if mc.OverlapEvents == 0 {
		return `
        <p style="font-size: 14px; color: #64748b; padding: 8px 0;">
          No parallel session usage detected. You typically work with one sxh session at a time.
        </p>
      `
	}
	pct := 0
	if d.TotalMessages > 0 {
		pct = int(roundHalfUp(100 * float64(mc.UserMessagesDuring) / float64(d.TotalMessages)))
	}
	return `
        <div style="display: flex; gap: 24px; margin: 12px 0;">
          <div style="text-align: center;">
            <div style="font-size: 24px; font-weight: 700; color: #7c3aed;">` + strconv.Itoa(mc.OverlapEvents) + `</div>
            <div style="font-size: 11px; color: #64748b; text-transform: uppercase;">Overlap Events</div>
          </div>
          <div style="text-align: center;">
            <div style="font-size: 24px; font-weight: 700; color: #7c3aed;">` + strconv.Itoa(mc.SessionsInvolved) + `</div>
            <div style="font-size: 11px; color: #64748b; text-transform: uppercase;">Sessions Involved</div>
          </div>
          <div style="text-align: center;">
            <div style="font-size: 24px; font-weight: 700; color: #7c3aed;">` + strconv.Itoa(pct) + `%</div>
            <div style="font-size: 11px; color: #64748b; text-transform: uppercase;">Of Messages</div>
          </div>
        </div>
        <p style="font-size: 13px; color: #475569; margin-top: 12px;">
          You run multiple sxh sessions simultaneously. Multi-clauding is detected when sessions
          overlap in time, suggesting parallel workflows.
        </p>
      `
}

// scriptJS is the page script (Claude Code's q).
func scriptJS(d Data) string { return scriptParts[0] + hourCounts(d.MessageHours) + scriptParts[1] }

// ReportHTML renders the report page (Claude Code's Qt).
func ReportHTML(d Data, in *Insights, reco *Reco) string {
	scanned := ""
	if d.TotalSessionsScanned > d.TotalSessions {
		scanned = " (" + localeInt(d.TotalSessionsScanned) + " total)"
	}
	errs := `<p class="empty">No tool errors</p>`
	if len(d.ToolErrorCategories) > 0 {
		errs = bars(d.ToolErrorCategories, "#dc2626", nil)
	}
	values := []string{
		localeInt(d.TotalMessages), strconv.Itoa(d.TotalSessions), plural(d.TotalSessions, "session"), scanned,
		esc(d.DateRange.Start), esc(d.DateRange.End),
		glanceHTML(in), recoHTML(reco),
		localeInt(d.TotalMessages), localeInt(d.TotalLinesAdded), localeInt(d.TotalLinesRemoved),
		strconv.Itoa(d.TotalFilesModified), strconv.Itoa(d.DaysActive), jsNum(d.MessagesPerDay),
		areasHTML(in),
		bars(d.GoalCategories, "#2563eb", nil), bars(d.ToolCounts, "#0891b2", nil),
		bars(d.Languages, "#10b981", nil), bars(d.SessionTypes, "#8b5cf6", nil),
		usageHTML(in),
		responseBars(d.UserResponseTimes),
		fmt.Sprintf("%.1f", d.MedianResponseTime), fmt.Sprintf("%.1f", d.AvgResponseTime),
		multiClaudingHTML(d),
		hourBars(d.MessageHours), errs,
		winsHTML(in),
		bars(d.Success, "#16a34a", nil), bars(d.Outcomes, "#8b5cf6", outcomeOrder),
		frictionHTML(in),
		bars(d.Friction, "#dc2626", nil), bars(d.Satisfaction, "#eab308", satisfactionOrder),
		suggestionsHTML(in), horizonHTML(in), funHTML(in),
		"", // feedback for Anthropic teams: never filled
		scriptJS(d),
	}
	var b strings.Builder
	for i, p := range pageParts {
		b.WriteString(p)
		if i < len(values) {
			b.WriteString(values[i])
		}
	}
	return b.String()
}
