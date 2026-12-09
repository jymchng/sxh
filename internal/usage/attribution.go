package usage

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Usage attribution (SESS-25) follows Claude Code 2.1.337's "What's
// contributing to your usage?" (the local scan W8l / Se / Re and the
// recommendations Den), labelled "Approximate · sessions on this machine
// only · shares overlap" as 2.1.339 shows it for API-key and third-party
// sessions. Claude Code scans the transcripts saved on the machine; sxh
// reads the daemon's usage records, which carry the same attribution
// (agent type, skill, plugin, MCP server, schedule, effort). A request's
// weight is Claude Code's cost proxy (d4s): cache reads + 10 × uncached
// input + 12.5 × cache writes + 50 × output, times the model tier.

// Claude Code's thresholds (chunk constants Ve, Qe, Je, Ze, en, tn, on,
// JBt, B, Gt).
const (
	attrCacheMissTokens = 100_000 // Ve
	attrLongContext     = 150_000 // Qe
	attrSubagentCount   = 3       // Je
	attrSubagentShare   = 0.5     // Ze
	attrBucket          = 5 * time.Minute
	attrParallel        = 4  // tn
	attrHours           = 8  // on
	attrMinPct          = 10 // JBt
	attrMaxRecs         = 5  // B
	attrAlwaysOnMin     = 40_000
	attrLargeResult     = 10_000
)

// AttrMaxRows is how many rows a top list shows (Gt).
const AttrMaxRows = 8

func modelTier(model string) float64 {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "fable"):
		return 10
	case strings.Contains(m, "opus"):
		return 5
	case strings.Contains(m, "haiku"):
		return 1
	}
	return 3
}

type attrRecord struct {
	sqlite.AttributedUsage
	root     string
	recached int64
	weight   float64
}

func (r *attrRecord) context() int64 { return r.CacheReadTokens + r.CacheWriteTokens + r.InputTokens }

type attrSession struct {
	cost, subCost     float64
	requests, subReqs int64
	hours             map[int64]bool
}

type attrBucketAcc struct {
	sids  map[string]bool
	cost  float64
	count int64
}

type attrLoop struct {
	prompt, cron string
	interval     time.Duration
	dynamic      bool
	turns        map[string]bool
	tokens       int64
	last         time.Time
}

type attrWindow struct {
	total                   float64
	requests                int64
	cacheMiss, longCtx      float64
	cacheMissN, longCtxN    int64
	maxEffort, workflow     float64
	maxEffortN, workflowN   int64
	alwaysOn, largeTool     float64
	alwaysOnN, largeToolN   int64
	scheduled               float64
	sessions                map[string]*attrSession
	buckets                 map[int64]*attrBucketAcc
	agents, skills, plugins map[string]float64
	mcp                     map[string]float64
	loops                   map[string]*attrLoop
}

func newAttrWindow() *attrWindow {
	return &attrWindow{
		sessions: map[string]*attrSession{}, buckets: map[int64]*attrBucketAcc{},
		agents: map[string]float64{}, skills: map[string]float64{}, plugins: map[string]float64{},
		mcp: map[string]float64{}, loops: map[string]*attrLoop{},
	}
}

// add is Claude Code's Se.
func (w *attrWindow) add(r *attrRecord) {
	s := r.weight
	a := r.Attribution
	w.total += s
	w.requests++
	if a.AgentType != "" {
		name := a.AgentType
		if a.Skill != "" {
			name = a.Skill
		}
		w.agents[name] += s
	} else if a.Skill != "" {
		w.skills[a.Skill] += s
	}
	if a.Plugin != "" {
		w.plugins[a.Plugin] += s
	}
	if a.MCPServer != "" {
		w.mcp[a.MCPServer] += s
	}
	if a.ScheduleID != "" {
		w.scheduled += s
		if r.SchedulePrompt != "" {
			lp := w.loops[r.SchedulePrompt]
			if lp == nil {
				lp = &attrLoop{prompt: r.SchedulePrompt, turns: map[string]bool{}}
				w.loops[r.SchedulePrompt] = lp
			}
			lp.turns[r.TurnID] = true
			lp.tokens += r.context() + r.OutputTokens
			if !r.At.Before(lp.last) {
				lp.last = r.At
				lp.cron, lp.interval, lp.dynamic = r.ScheduleCron, r.ScheduleInterval, r.ScheduleDynamic
			}
		}
	}
	ctx := r.context()
	if r.InputTokens+r.recached > attrCacheMissTokens {
		w.cacheMiss += s
		w.cacheMissN++
	}
	if ctx > attrLongContext {
		w.longCtx += s
		w.longCtxN++
	}
	if a.Effort == "max" {
		w.maxEffort += s
		w.maxEffortN++
	}
	if a.Workflow {
		w.workflow += s
		w.workflowN++
	}
	in := s - float64(r.OutputTokens)*50*modelTier(r.Model)
	if a.AlwaysOnTokens > 0 && ctx > 0 {
		w.alwaysOn += in * min(1, float64(a.AlwaysOnTokens)/float64(ctx))
		w.alwaysOnN++
	}
	if a.LargeToolResultTokens > 0 && ctx > 0 {
		w.largeTool += in * min(1, float64(a.LargeToolResultTokens)/float64(ctx))
		w.largeToolN++
	}
	ss := w.sessions[r.root]
	if ss == nil {
		ss = &attrSession{hours: map[int64]bool{}}
		w.sessions[r.root] = ss
	}
	ss.cost += s
	ss.requests++
	if a.Subagent {
		ss.subCost += s
		ss.subReqs++
	}
	ss.hours[r.At.Unix()/3600] = true
	bk := r.At.UnixNano() / int64(attrBucket)
	b := w.buckets[bk]
	if b == nil {
		b = &attrBucketAcc{sids: map[string]bool{}}
		w.buckets[bk] = b
	}
	b.sids[r.root] = true
	b.cost += s
	b.count++
}

// report is Claude Code's Re.
func (w *attrWindow) report() dto.UsageBehaviors {
	var parCost float64
	var parN, peak int64
	for _, b := range w.buckets {
		peak = max(peak, int64(len(b.sids)))
		if len(b.sids) >= attrParallel {
			parCost += b.cost
			parN += b.count
		}
	}
	var subCost, hourCost float64
	var subN, hourN int64
	for _, s := range w.sessions {
		if s.subReqs >= attrSubagentCount || s.cost > 0 && s.subCost/s.cost > attrSubagentShare {
			subCost += s.cost
			subN++
		}
		if len(s.hours) >= attrHours {
			hourCost += s.cost
			hourN++
		}
	}
	type beh struct {
		key  string
		cost float64
		n    int64
	}
	bs := []beh{
		{"cache_miss", w.cacheMiss, w.cacheMissN}, {"long_context", w.longCtx, w.longCtxN},
		{"subagent_heavy", subCost, subN}, {"high_parallel", parCost, parN}, {"cron", hourCost, hourN},
		{"max_effort", w.maxEffort, w.maxEffortN}, {"workflow", w.workflow, w.workflowN},
		{"always_on_context", w.alwaysOn, w.alwaysOnN}, {"large_tool_results", w.largeTool, w.largeToolN},
	}
	sort.SliceStable(bs, func(i, j int) bool { return bs[i].cost > bs[j].cost })
	out := dto.UsageBehaviors{
		TotalWeight: w.total, Requests: w.requests, Sessions: int64(len(w.sessions)), PeakParallel: peak,
		Behaviors: []dto.UsageBehavior{},
		Agents:    shares(w.agents, w.total), Skills: shares(w.skills, w.total),
		Plugins: shares(w.plugins, w.total), MCPServers: shares(w.mcp, w.total),
		Loops: []dto.UsageLoop{},
	}
	for _, b := range bs {
		row := dto.UsageBehavior{Key: b.key, Count: b.n, Weight: b.cost}
		if w.total > 0 {
			row.Pct = pctOf(b.cost, w.total)
		}
		out.Behaviors = append(out.Behaviors, row)
	}
	for _, lp := range w.loops {
		l := dto.UsageLoop{Prompt: lp.prompt, Cron: lp.cron, Dynamic: lp.dynamic, Runs: int64(len(lp.turns)), Tokens: lp.tokens}
		if lp.interval > 0 {
			l.IntervalS = int64(lp.interval / time.Second)
		}
		if !lp.last.IsZero() {
			l.LastRunAt = lp.last.Unix()
		}
		out.Loops = append(out.Loops, l)
	}
	sort.Slice(out.Loops, func(i, j int) bool { return out.Loops[i].Tokens > out.Loops[j].Tokens })
	return out
}

func pctOf(v, total float64) int64 {
	if total <= 0 {
		return 0
	}
	return int64(v/total*100 + 0.5)
}

// shares is Claude Code's U: names by share, the zero shares dropped.
func shares(m map[string]float64, total float64) []dto.UsageShare {
	out := []dto.UsageShare{}
	if total == 0 {
		return out
	}
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if m[names[i]] != m[names[j]] {
			return m[names[i]] > m[names[j]]
		}
		return names[i] < names[j]
	})
	for _, n := range names {
		if p := pctOf(m[n], total); p > 0 {
			out = append(out, dto.UsageShare{Name: n, Pct: p})
		}
	}
	return out
}

// AttributionOptions tune the recommendations to the asking session
// (Claude Code's live state, Men).
type AttributionOptions struct {
	// Effort is the session's current effort; "max" makes the max-effort
	// recommendation name the level below it.
	Effort string
	// BelowMax is the effort to switch to from max ("" = high).
	BelowMax string
}

// Attribution builds the 24-hour and 7-day breakdowns at now.
func (s *Service) Attribution(ctx context.Context, opt AttributionOptions) (*dto.UsageAttribution, error) {
	now := s.now()
	rows, err := s.repo.AttributedSinceTx(ctx, s.db, now.Add(-7*24*time.Hour))
	if err != nil {
		return nil, err
	}
	parents, err := s.repo.SessionParentsTx(ctx, s.db)
	if err != nil {
		return nil, err
	}
	root := func(id string) string {
		for i := 0; i < 64; i++ {
			p, ok := parents[id]
			if !ok || p == "" {
				return id
			}
			id = p
		}
		return id
	}
	day, week := newAttrWindow(), newAttrWindow()
	type stream struct{ cached, write, uncached, recached int64 }
	prev := map[string]*stream{}
	daySince := now.Add(-24 * time.Hour)
	for _, u := range rows {
		r := &attrRecord{AttributedUsage: u, root: root(u.SessionID)}
		r.weight = (float64(u.CacheReadTokens) + float64(u.InputTokens)*10 + float64(u.CacheWriteTokens)*12.5 +
			float64(u.OutputTokens)*50) * modelTier(u.Model)
		// The tokens a request wrote again that the previous request of
		// the same conversation had cached (Claude Code's recached).
		if p := prev[u.SessionID]; p != nil {
			if p.cached == u.CacheReadTokens && p.write == u.CacheWriteTokens && p.uncached == u.InputTokens {
				r.recached = p.recached
			} else {
				r.recached = min(u.CacheWriteTokens, max(0, p.cached+p.write-u.CacheReadTokens))
			}
		}
		prev[u.SessionID] = &stream{u.CacheReadTokens, u.CacheWriteTokens, u.InputTokens, r.recached}
		week.add(r)
		if !u.At.Before(daySince) {
			day.add(r)
		}
	}
	out := &dto.UsageAttribution{Day: day.report(), Week: week.report()}
	out.Day.Recommendations = recommendations(out.Day, opt)
	out.Week.Recommendations = recommendations(out.Week, opt)
	out.Text = AttributionText(out)
	return out, nil
}

// AttributionTitle and AttributionSubtitle head the text report (Claude
// Code 2.1.339's /usage text for a session without a subscription).
const (
	AttributionTitle    = "What's contributing to your usage?"
	AttributionSubtitle = "Approximate · sessions on this machine only · shares overlap"
)

// AttributionText is Claude Code's formatBehaviors: the breakdown as
// plain text, for clients without the Usage tab (print mode, scripts).
// "" when neither window has a recommendation or a top list.
//
//	What's contributing to your usage?
//	Approximate · sessions on this machine only · shares overlap
//
//	Last 24h · 12 requests · 2 sessions
//	  34%  Compact before you step away · 3 cache misses
//	  Top skills: /review 12%, /deploy 4%
//	  Top MCP servers: github 9%
//
//	Last 7d · …
func AttributionText(a *dto.UsageAttribution) string {
	if a == nil {
		return ""
	}
	var blocks []string
	for _, w := range []struct {
		label string
		b     dto.UsageBehaviors
	}{{"Last 24h", a.Day}, {"Last 7d", a.Week}} {
		if t := attributionBlock(w.label, w.b); t != "" {
			blocks = append(blocks, t)
		}
	}
	if len(blocks) == 0 {
		return ""
	}
	return strings.Join([]string{AttributionTitle, AttributionSubtitle, "", strings.Join(blocks, "\n\n")}, "\n")
}

func plural(n int64, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// attributionBlock is Claude Code's h.
func attributionBlock(label string, b dto.UsageBehaviors) string {
	var lists []string
	for _, l := range []struct {
		title  string
		rows   []dto.UsageShare
		prefix string
	}{{"Top skills", b.Skills, "/"}, {"Top subagents", b.Agents, ""}, {"Top plugins", b.Plugins, ""}, {"Top MCP servers", b.MCPServers, ""}} {
		if len(l.rows) == 0 {
			continue
		}
		var parts []string
		for i, r := range l.rows {
			if i == AttrMaxRows {
				break
			}
			parts = append(parts, fmt.Sprintf("%s%s %d%%", l.prefix, r.Name, r.Pct))
		}
		line := l.title + ": " + strings.Join(parts, ", ")
		if more := len(l.rows) - AttrMaxRows; more > 0 {
			line += fmt.Sprintf(", +%d more", more)
		}
		lists = append(lists, line)
	}
	if len(b.Recommendations) == 0 && len(lists) == 0 {
		return ""
	}
	out := []string{fmt.Sprintf("%s · %d %s · %d %s", label, b.Requests, plural(b.Requests, "request"), b.Sessions, plural(b.Sessions, "session"))}
	for _, r := range b.Recommendations {
		line := fmt.Sprintf("  %2d%%  %s", r.Pct, r.Title)
		if r.Detail != "" {
			line += " · " + r.Detail
		}
		out = append(out, line)
	}
	for _, l := range lists {
		out = append(out, "  "+l)
	}
	return strings.Join(out, "\n")
}

// attrNameRe is Claude Code's check (R) that a name is safe to quote.
var attrNameRe = regexp.MustCompile(`^\w[\w/-]*(?:@[\w-]+|(?::[A-Za-z][\w-]*)*)$`)

func quotable(sh []dto.UsageShare) *dto.UsageShare {
	if len(sh) == 0 {
		return nil
	}
	s := sh[0]
	if len(s.Name) > 64 || !attrNameRe.MatchString(s.Name) || s.Pct < attrMinPct {
		return nil
	}
	return &s
}

// recommendations is Claude Code's Den: the behaviours over 10% of the
// window and the top agent, skill, plugin and MCP server, at most five,
// largest first.
func recommendations(b dto.UsageBehaviors, opt AttributionOptions) []dto.UsageRecommendation {
	if b.TotalWeight == 0 {
		return []dto.UsageRecommendation{}
	}
	var recs []dto.UsageRecommendation
	workflow := false
	for _, x := range b.Behaviors {
		if x.Weight/b.TotalWeight*100 < attrMinPct {
			continue
		}
		r := behaviourRec(x.Key, b, opt)
		r.Key, r.Pct = x.Key, x.Pct
		recs = append(recs, r)
		if x.Key == "workflow" {
			workflow = true
		}
	}
	var agent *dto.UsageShare
	for _, a := range b.Agents {
		if workflow && a.Name == "workflow" {
			continue
		}
		agent = quotable([]dto.UsageShare{a})
		break
	}
	if agent != nil {
		recs = append(recs, dto.UsageRecommendation{Key: "agent", Pct: agent.Pct,
			Title:  fmt.Sprintf("Check which model %q subagents use", agent.Name),
			Prompt: fmt.Sprintf("Subagents under `%s` were %d%% of my usage. Check which model they run on, and if a cheaper one fits their work, set it in the agent file or skill that defines them. If they are built in, tell me what I can change.", agent.Name, agent.Pct)})
	}
	if s := quotable(b.Skills); s != nil {
		recs = append(recs, dto.UsageRecommendation{Key: "skill", Pct: s.Pct,
			Title:  fmt.Sprintf("Run /%s on a cheaper model", s.Name),
			Prompt: fmt.Sprintf("The `/%s` skill was %d%% of my usage. Make its SKILL.md cheaper: a smaller model, fewer steps or fewer subagents.", s.Name, s.Pct)})
	}
	if p := quotable(b.Plugins); p != nil {
		recs = append(recs, dto.UsageRecommendation{Key: "plugin", Pct: p.Pct,
			Title:  fmt.Sprintf("Review the %q plugin", p.Name),
			Prompt: fmt.Sprintf("The `%s` plugin was %d%% of my usage. List what it loads, and turn it off in the projects that do not use it.", p.Name, p.Pct)})
	}
	if m := quotable(b.MCPServers); m != nil {
		recs = append(recs, dto.UsageRecommendation{Key: "mcp_server", Pct: m.Pct,
			Title:  fmt.Sprintf("Turn off %s when you don't need it", m.Name),
			Prompt: fmt.Sprintf("The `%s` MCP server was %d%% of my usage. Check which projects still need it, and turn it off in the rest.", m.Name, m.Pct)})
	}
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].Pct > recs[j].Pct })
	var noSub []dto.UsageRecommendation
	for _, r := range recs {
		if r.Key != "subagent_heavy" {
			noSub = append(noSub, r)
		}
	}
	pick := recs
	if len(noSub) > attrMaxRecs {
		noSub = noSub[:attrMaxRecs]
	}
	for _, r := range noSub {
		if r.Key == "agent" {
			pick = noSub
			break
		}
	}
	if len(pick) > attrMaxRecs {
		pick = pick[:attrMaxRecs]
	}
	out := make([]dto.UsageRecommendation, 0, len(pick))
	for _, r := range pick {
		switch {
		case r.Command != "" && r.Switch:
			r.Detail = r.Command
		case r.Command != "":
			r.Detail = "run " + r.Command
		}
		out = append(out, r)
	}
	return out
}

// behaviourRec is Claude Code's ie.
func behaviourRec(key string, b dto.UsageBehaviors, opt AttributionOptions) dto.UsageRecommendation {
	switch key {
	case "max_effort":
		if opt.Effort != "max" {
			return dto.UsageRecommendation{Title: "Save max effort for hard tasks"}
		}
		below := opt.BelowMax
		if below == "" || below == "max" {
			below = "high"
		}
		return dto.UsageRecommendation{Title: "Switch from max to " + below + " effort", Command: "/effort " + below, Switch: true}
	case "workflow":
		return dto.UsageRecommendation{Title: "Save workflows for big tasks"}
	case "always_on_context":
		return dto.UsageRecommendation{Title: "See what fills your context", Command: "/context"}
	case "large_tool_results":
		return dto.UsageRecommendation{Title: "Ask for narrower reads and searches", Detail: "some results were over 10k tokens"}
	case "cache_miss":
		return dto.UsageRecommendation{Title: "Compact before you step away", Command: "/compact"}
	case "long_context":
		return dto.UsageRecommendation{Title: "Start fresh when you switch tasks", Command: "/clear"}
	case "subagent_heavy":
		return dto.UsageRecommendation{Title: "Check which models your subagents use", Detail: "share covers whole sessions, not only subagents",
			Prompt: "Check which models my subagents use. Where a cheaper one fits their work, set it in the agent file or skill that defines them. If they are built in, tell me what I can change."}
	case "high_parallel":
		r := dto.UsageRecommendation{Title: "Run fewer sessions at once"}
		if b.PeakParallel > 1 {
			r.Detail = fmt.Sprintf("up to %d at once", b.PeakParallel)
		}
		return r
	case "cron":
		return dto.UsageRecommendation{Title: "Review sessions active over many hours", Detail: "whole sessions with requests in 8 or more separate hours"}
	}
	return dto.UsageRecommendation{Title: key}
}
