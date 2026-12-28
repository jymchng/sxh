// Package usageview renders the /context grid (SESS-12, CMD-13) and the
// /usage report (SESS-13, CMD-14) from daemon data only (plan D19):
// estimates are labelled as estimates, unpriced requests are said to be
// unpriced, and absent figures are left out rather than shown as zero.
package usageview

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Context is the session.context result (BE-B, docs/protocol/history.md §2).
type Context struct {
	SessionID           string           `json:"session_id"`
	Provider            string           `json:"provider"`
	Model               string           `json:"model"`
	ContextWindow       int64            `json:"context_window"`
	ContextWindowSource string           `json:"context_window_source"`
	EstimatedTokens     int64            `json:"estimated_tokens"`
	Estimated           bool             `json:"estimated"`
	LastInputTokens     *int64           `json:"last_input_tokens,omitempty"`
	Threshold           int64            `json:"threshold"`
	AutoCompact         bool             `json:"auto_compact"`
	AutoCompactRatio    float64          `json:"auto_compact_ratio"`
	Breakdown           map[string]int64 `json:"breakdown"`
	// BlockingLimit, CompactDisabled and AutoCompactWindowSource are
	// session.context's context_level fields (0, false, "" when absent).
	BlockingLimit           int64  `json:"blocking_limit,omitempty"`
	CompactDisabled         bool   `json:"compact_disabled,omitempty"`
	AutoCompactWindow       int64  `json:"auto_compact_window,omitempty"`
	AutoCompactWindowSource string `json:"auto_compact_window_source,omitempty"`
	// AutoCompactAutoWindow is the window "auto" stands for when it is
	// below the model's (Claude Code: "auto (400k tokens)");
	// ContextWindowModelDefault words the window as the model's default.
	AutoCompactAutoWindow     int64 `json:"auto_compact_auto_window,omitempty"`
	ContextWindowModelDefault bool  `json:"context_window_model_default,omitempty"`
	// LoadRaise is present while the auto-compact window is raised to
	// fit what loads with every request (feature context_load_raise).
	LoadRaise   *LoadRaise `json:"load_raise,omitempty"`
	Items       int        `json:"items"`
	Compactions int        `json:"compactions"`
	// The details of feature context_categories: MCP tools (loaded and
	// deferred), custom agent types, listed skills; ToolSearch: tool
	// definitions load on demand.
	MCPTools   []ContextTool  `json:"mcp_tools,omitempty"`
	Agents     []ContextAgent `json:"agents,omitempty"`
	Skills     []ContextSkill `json:"skills,omitempty"`
	ToolSearch bool           `json:"tool_search,omitempty"`
}

// ContextTool is one MCP tool of session.context.
type ContextTool struct {
	Name   string `json:"name"`
	Server string `json:"server"`
	Tokens int64  `json:"tokens"`
	Loaded bool   `json:"loaded"`
}

// ContextAgent is one custom agent type of session.context.
type ContextAgent struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Tokens int64  `json:"tokens"`
}

// ContextSkill is one listed skill of session.context.
type ContextSkill struct {
	Name   string `json:"name"`
	Source string `json:"source,omitempty"`
	Tokens int64  `json:"tokens"`
}

// Usage is the session.usage result (BE-C, docs/protocol/models.md).
type Usage struct {
	SessionID       string            `json:"session_id"`
	Totals          state.UsageTotals `json:"totals"`
	ByModel         []ModelUsage      `json:"by_model"`
	WallMS          int64             `json:"wall_ms"`
	APIMS           int64             `json:"api_ms"`
	LinesAdded      *int64            `json:"lines_added,omitempty"`
	LinesRemoved    *int64            `json:"lines_removed,omitempty"`
	LinesPartial    bool              `json:"lines_partial,omitempty"`
	IncludeChildren bool              `json:"include_children"`
	Children        []string          `json:"children,omitempty"`
	// PromptCache is the conversation's cache state (feature
	// prompt_cache_state); RateLimits its provider's windows.
	PromptCache *state.PromptCache `json:"prompt_cache,omitempty"`
	RateLimits  []state.RateLimit  `json:"rate_limits,omitempty"`
	// Now is the time the report is drawn at (zero: time.Now()).
	Now time.Time `json:"-"`
}

// ModelUsage is one by_model row.
type ModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// CostBasis is "configured", "partial" or "unpriced" (SESS-27);
	// Multiplier is the configured price multiplier, when one applies.
	CostBasis  string   `json:"cost_basis,omitempty"`
	Multiplier *float64 `json:"multiplier,omitempty"`
	state.UsageTotals
}

// RuntimeUsage is the runtime.usage result.
type RuntimeUsage struct {
	Since    string            `json:"since,omitempty"`
	Totals   state.UsageTotals `json:"totals"`
	ByModel  []ModelUsage      `json:"by_model"`
	Sessions int               `json:"sessions"`
}

func tokens(t state.UsageTotals) string {
	return fmt.Sprintf("%s input, %s output, %s cache read, %s cache write",
		kit.Tokens(t.Input), kit.Tokens(t.Output), kit.Tokens(t.CacheRead), kit.Tokens(t.CacheWrite))
}

// USD is Claude Code's cost format (W6): two decimals above $0.50, four
// below.
func USD(micro int64) string {
	d := float64(micro) / 1e6
	if d > 0.5 {
		return fmt.Sprintf("$%.2f", float64(int64(d*100+0.5))/100)
	}
	return fmt.Sprintf("$%.4f", d)
}

// plural is "1 line" / "2 lines".
func plural(n int64, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// SessionBlock is Claude Code's Session block of the Usage tab (But):
// plain lines, labels padded to 23 columns (the app draws them as Claude
// Code 2.1.341 does: see Styled).
//
//	Estimated cost:        $0.0092
//	Total duration (API):  4s
//	Total duration (wall): 1m 12s
//	Total code changes:    12 lines added, 3 lines removed
//	Usage by model:
//	gpt-6-luna:<tab>1.2k input, 300 output, 0 cache read, 0 cache write ($0.0092)
//	Prompt cache (main):   2 requests · 40% of input tokens from cache
//
// sxh says what it cannot price: unpriced calls add Claude Code's
// "costs may be inaccurate due to usage of unknown models", and an
// unpriced model shows "(unpriced)" rather than $0.
func SessionBlock(u Usage) []string {
	t := u.Totals
	var notes []string
	if t.Requests > 0 && (t.CostMicroUSD == nil || !t.Priced) {
		notes = append(notes, "costs may be inaccurate due to usage of unknown models")
	}
	for _, m := range u.ByModel {
		if m.CostBasis == "configured" || (m.Multiplier != nil && *m.Multiplier != 1) {
			notes = append(notes, "at your organization's configured rates")
			break
		}
	}
	var c int64
	if t.CostMicroUSD != nil {
		c = *t.CostMicroUSD
	}
	cost := USD(c)
	if len(notes) > 0 {
		cost += " (" + strings.Join(notes, "; ") + ")"
	}
	// No edit yet: Claude Code 2.1.341 (live) says "0 lines added, 0
	// lines removed".
	changes := "0 lines added, 0 lines removed"
	if u.LinesAdded != nil || u.LinesRemoved != nil {
		var a, r int64
		if u.LinesAdded != nil {
			a = *u.LinesAdded
		}
		if u.LinesRemoved != nil {
			r = *u.LinesRemoved
		}
		changes = plural(a, "line", "lines") + " added, " + plural(r, "line", "lines") + " removed"
		if u.LinesPartial {
			changes += " (some writes not counted)"
		}
	}
	out := []string{
		"Estimated cost:        " + cost,
		"Total duration (API):  " + kit.Duration(u.APIMS),
		"Total duration (wall): " + kit.Duration(u.WallMS),
		"Total code changes:    " + changes,
	}
	out = append(out, modelBlock(u.ByModel)...)
	now := u.Now
	if now.IsZero() {
		now = time.Now()
	}
	if l := PromptCacheLine(u.PromptCache, now); l != "" {
		out = append(out, l)
	}
	return out
}

// modelBlock is Claude Code's "Usage by model:" lines (n6s), one per
// model: "<model>:\t<tokens> (<cost>)".
func modelBlock(rows []ModelUsage) []string {
	type agg struct {
		t      state.UsageTotals
		cost   int64
		priced bool
		mult   *float64
	}
	var order []string
	by := map[string]*agg{}
	for _, m := range rows {
		name := kit.Clean(m.Model)
		a := by[name]
		if a == nil {
			a = &agg{priced: true}
			by[name] = a
			order = append(order, name)
		}
		a.t.Input += m.Input
		a.t.Output += m.Output
		a.t.CacheRead += m.CacheRead
		a.t.CacheWrite += m.CacheWrite
		if m.CostMicroUSD != nil {
			a.cost += *m.CostMicroUSD
		}
		if m.CostMicroUSD == nil || !m.Priced {
			a.priced = false
		}
		if m.Multiplier != nil && *m.Multiplier != 1 {
			a.mult = m.Multiplier
		}
	}
	if len(order) == 0 {
		return []string{"Usage:                 0 input, 0 output, 0 cache read, 0 cache write"}
	}
	out := []string{"Usage by model:"}
	for _, name := range order {
		a := by[name]
		c := USD(a.cost)
		if !a.priced && a.cost == 0 {
			c = "unpriced"
		}
		if a.mult != nil {
			// SESS-27: the configured price multiplier.
			c += fmt.Sprintf(", configured rates ×%g", *a.mult)
		}
		// Claude Code 2.1.358 (live, OWN-122): the model is a label at
		// the margin like the rows above it ("claude-opus-5-6:  200
		// input, …"). The tab ends the label (a model id may hold a
		// colon); Styled puts the value in the value column.
		out = append(out, name+":\t"+tokens(a.t)+" ("+c+")")
	}
	return out
}

// cacheCauses are Claude Code's labels of the miss causes (qhd).
var cacheCauses = map[string]string{
	"system_prompt_changed":      "system prompt changed",
	"tools_changed":              "tool definitions changed",
	"model_changed":              "model changed",
	"fast_mode_changed":          "fast mode toggled",
	"cache_scope_or_ttl_changed": "cache scope or TTL changed",
	"betas_changed":              "beta headers changed",
	"effort_changed":             "effort changed",
	"thinking_mode_changed":      "thinking toggled",
	"thinking_display_changed":   "thinking display changed",
	"auto_mode_changed":          "auto mode toggled",
	"overage_changed":            "usage-limit state changed",
	"extra_body_changed":         "extra request fields changed",
	"defer_loading_changed":      "deferred tool loading changed",
	"messages_rewritten":         "earlier messages changed",
	"ttl_expired_5m":             "idle past the 5m TTL",
	"ttl_expired_1h":             "idle past the 1h TTL",
	"likely_server_side":         "prompt unchanged — likely server-side",
	"unknown":                    "unknown",
}

// PromptCacheLine is Claude Code's "Prompt cache (main):" line (r6s,
// s6s) from the daemon's prompt-cache state ("" before its first
// request).
func PromptCacheLine(p *state.PromptCache, now time.Time) string {
	if p == nil || p.Requests == 0 || p.LastActivityAt == nil {
		return ""
	}
	since := func(at int64) string { return kit.Duration(max(now.Unix()-at, 0) * 1000) }
	parts := []string{plural(p.Requests, "request", "requests")}
	if p.HitRatio != nil {
		parts = append(parts, fmt.Sprintf("%d%% of input tokens from cache", int64(*p.HitRatio*100+0.5)))
	}
	if p.Misses == 0 {
		parts = append(parts, "no misses")
	} else {
		last := now.Unix()
		if p.LastMissAt != nil {
			last = *p.LastMissAt
		}
		parts = append(parts, fmt.Sprintf("%s (last %s ago%s, %s tokens re-cached)",
			plural(p.Misses, "miss", "misses"), since(last), missCause(p.LastMissCause), kit.Tokens(p.MissRecacheTokens)))
	}
	if p.ExpectedRebuilds > 0 {
		parts = append(parts, fmt.Sprintf("%s (compaction or tool-result clearing)",
			plural(p.ExpectedRebuilds, "expected rebuild", "expected rebuilds")))
	}
	idle := since(*p.LastActivityAt)
	switch {
	case !p.CachingObserved:
		parts = append(parts, "no prompt caching reported by the API")
	case p.WarmAt(now):
		parts = append(parts, fmt.Sprintf("warm (%s TTL, last activity %s ago)", p.TTL, idle))
	case p.RecacheTokensIfCold == nil:
		parts = append(parts, "cold — idle "+idle+", next turn re-caches the compacted prompt")
	default:
		parts = append(parts, fmt.Sprintf("cold — idle %s, next turn re-caches ~%s tokens", idle, kit.Tokens(*p.RecacheTokensIfCold)))
	}
	return "Prompt cache (main):   " + strings.Join(parts, " · ")
}

// missCause is s6s: " — likely cause: <causes>".
func missCause(c *state.MissCause) string {
	if c == nil || len(c.Causes) == 0 {
		return ""
	}
	out := make([]string, 0, len(c.Causes))
	for _, k := range c.Causes {
		label, ok := cacheCauses[k]
		if !ok {
			label = kit.Clean(k)
		}
		switch {
		case k == "tools_changed" && c.ToolsAdded != nil:
			var r int64
			if c.ToolsRemoved != nil {
				r = *c.ToolsRemoved
			}
			label += fmt.Sprintf(" (+%d/-%d)", *c.ToolsAdded, r)
		case k == "system_prompt_changed" && c.SystemCharDelta != nil && *c.SystemCharDelta != 0:
			d := *c.SystemCharDelta
			sign := ""
			if d > 0 {
				sign = "+"
			} else {
				sign = "-"
				d = -d
			}
			label += fmt.Sprintf(" (%s%s chars)", sign, kit.Tokens(d))
		}
		out = append(out, label)
	}
	return " — likely cause: " + strings.Join(out, ", ")
}

// LimitLines are the provider-reported rate-limit windows (SESS-26),
// one per window as Claude Code lists its plan limits ("Current
// session: N% used · resets <time>"): "<label>: N% used · resets
// <time>", the provider named when several report windows.
func LimitLines(ls []state.RateLimit, now time.Time, resetTime func(at, now time.Time) string) []string {
	provs := map[string]bool{}
	for _, l := range ls {
		provs[l.Provider] = true
	}
	var out []string
	for _, l := range ls {
		label := kit.Clean(l.Label)
		if label == "" {
			label = kit.Clean(strings.ReplaceAll(l.Name, "_", " ")) + " limit"
		}
		label = strings.ToUpper(label[:1]) + label[1:]
		if len(provs) > 1 {
			label = kit.Clean(l.Provider) + " " + label
		}
		line := fmt.Sprintf("%s: %d%% used", label, int64(min(l.UsedPercentage, 100)))
		if l.Limit > 0 {
			line += fmt.Sprintf(" (%s of %s left)", kit.Tokens(l.Remaining), kit.Tokens(l.Limit))
		}
		if l.ResetsAt != nil {
			line += " · resets " + resetTime(time.Unix(*l.ResetsAt, 0), now)
		}
		out = append(out, line)
	}
	return out
}

// SpendLimit is Claude Code's line when no spend limit is known.
const SpendLimit = "Spend limit · Shown once your gateway reports one"

// sessionLabel matches a Session block row: a label at the margin, its
// colon and the padding before the value.
var sessionLabel = regexp.MustCompile(`^([A-Z][^:]{0,40}:)( +)(.*)$`)

// labelled splits a Session block row into its label ("Estimated
// cost:") and value; ok is false for a row without a label.
func labelled(l string) (label, value string, ok bool) {
	if a, b, found := strings.Cut(l, "\t"); found {
		return a, b, true
	}
	if m := sessionLabel.FindStringSubmatch(l); m != nil {
		return m[1], m[3], true
	}
	return "", "", false
}

// Styled draws the Session block rows as Claude Code 2.1.341 (live): the
// label bold, the value in the default colour at the column two cells
// after the longest label; other rows unchanged.
func Styled(lines []string) []string { return StyledWrapped(lines, 0) }

// StyledWrapped is Styled for a pane w cells wide (0: no wrapping): a
// value too long for its row goes on under the value column, as Claude
// Code 2.1.358 draws "Prompt cache (main):" (live, OWN-122).
func StyledWrapped(lines []string, w int) []string {
	col := 0
	for _, l := range lines {
		if label, _, ok := labelled(l); ok {
			col = max(col, len([]rune(label))+2)
		}
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		label, value, ok := labelled(l)
		if !ok {
			out = append(out, l)
			continue
		}
		head := theme.Spec{Bold: true}.Render(label) + strings.Repeat(" ", col-len([]rune(label)))
		if w-col < 20 || term.Width(value) <= w-col {
			out = append(out, strings.TrimRight(head+value, " "))
			continue
		}
		for i, part := range term.WrapWords(value, w-col) {
			if i == 0 {
				out = append(out, head+part)
			} else {
				out = append(out, strings.Repeat(" ", col)+part)
			}
		}
	}
	return out
}

// Window is the auto-compact window in force, which Claude Code's
// /context measures the context against ("23.1k/400k tokens" for Opus
// 5.5 on auto): a configured window below the model's, else the tuned
// auto window, else the model's.
func (c Context) Window() int64 {
	w := c.ContextWindow
	switch {
	case c.AutoCompactWindowSource != "" && c.AutoCompactWindowSource != "auto":
		if c.AutoCompactWindow > 0 && c.AutoCompactWindow < w {
			w = c.AutoCompactWindow
		}
	case c.AutoCompactAutoWindow > 0 && c.AutoCompactAutoWindow < w:
		w = c.AutoCompactAutoWindow
	}
	return w
}

// LoadRaise is a raised auto-compact window (session.context load_raise).
type LoadRaise struct {
	FromWindow int64 `json:"from_window"`
	ToWindow   int64 `json:"to_window"`
}
