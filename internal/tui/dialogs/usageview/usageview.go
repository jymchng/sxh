// Package usageview renders the /context grid (SESS-12, CMD-13) and the
// /usage report (SESS-13, CMD-14) from daemon data only (plan D19):
// estimates are labelled as estimates, unpriced requests are said to be
// unpriced, and absent figures are left out rather than shown as zero.
package usageview

import (
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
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
	Items                   int    `json:"items"`
	Compactions             int    `json:"compactions"`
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

// SessionBlock is Claude Code 2.1.337's Session block of the Usage tab
// (But): plain lines, labels padded to 23 columns, shown dim.
//
//	Estimated cost:        $0.0092
//	Total duration (API):  4s
//	Total duration (wall): 1m 12s
//	Total code changes:    12 lines added, 3 lines removed
//	Usage by model:
//	         gpt-6-luna:  1.2k input, 300 output, 0 cache read, 0 cache write ($0.0092)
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
	changes := "not reported"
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
	if l := promptCache(t); l != "" {
		out = append(out, l)
	}
	return out
}

// modelBlock is Claude Code's "Usage by model:" lines (n6s), one per
// model, the name right-aligned to 21 columns.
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
		label := name + ":"
		if n := 21 - len([]rune(label)); n > 0 {
			label = strings.Repeat(" ", n) + label
		}
		out = append(out, label+"  "+tokens(a.t)+" ("+c+")")
	}
	return out
}

// promptCache is Claude Code's "Prompt cache (main):" line from the
// session totals: the requests, the share of input read from the cache,
// or that the API reported no caching ("" before the first request).
func promptCache(t state.UsageTotals) string {
	if t.Requests == 0 {
		return ""
	}
	parts := []string{plural(t.Requests, "request", "requests")}
	in := t.Input + t.CacheRead + t.CacheWrite
	if t.CacheRead+t.CacheWrite == 0 {
		parts = append(parts, "no prompt caching reported by the API")
	} else if in > 0 {
		parts = append(parts, fmt.Sprintf("%d%% of input tokens from cache", (t.CacheRead*100+in/2)/in))
	}
	return "Prompt cache (main):   " + strings.Join(parts, " · ")
}

// SpendLimit is Claude Code's line when no spend limit is known.
const SpendLimit = "Spend limit · Shown once your gateway reports one"
