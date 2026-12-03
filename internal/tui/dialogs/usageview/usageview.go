// Package usageview renders the /context grid (SESS-12, CMD-13) and the
// /usage report (SESS-13, CMD-14) from daemon data only (plan D19):
// estimates are labelled as estimates, unpriced requests are said to be
// unpriced, and absent figures are left out rather than shown as zero.
package usageview

import (
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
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
	Items               int              `json:"items"`
	Compactions         int              `json:"compactions"`
}

// InstructionFile is one instructions.list row (BE-D1).
type InstructionFile struct {
	Path       string `json:"path"`
	Scope      string `json:"scope"`
	Bytes      int64  `json:"bytes"`
	Loaded     bool   `json:"loaded"`
	ImportedBy string `json:"imported_by,omitempty"`
	OnDemand   bool   `json:"on_demand,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

// MemoryEntry is one memory.list row (BE-D1).
type MemoryEntry struct {
	Scope string `json:"scope"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// category is one breakdown key in display order.
type category struct {
	key, label string
	tok        theme.Token
}

var categories = []category{
	{"system", "System prompt", theme.ModePlan},
	{"tools", "Tools", theme.Suggestion},
	{"instructions", "Instruction files", theme.Success},
	{"memory", "Memory files", theme.Warning},
	{"compaction_summary", "Compaction summary", theme.Link},
	{"messages", "Messages", theme.Accent},
}

// ContextOptions are the facts around the context report.
type ContextOptions struct {
	Instructions []InstructionFile // nil: not known (gate closed)
	Memory       []MemoryEntry     // nil: not known
	Home         string
	All          bool // /context all: every file, not only the first rows
}

// ContextLines renders the grid and legend for width w.
func ContextLines(env dialogs.Env, c Context, o ContextOptions, w int) []string {
	g, th := env.Glyphs, env.Theme
	win := c.ContextWindow
	var out []string
	if win <= 0 {
		out = append(out, "  "+kit.Dim(env, "sxh-daemon did not report a context window for this model."))
		return out
	}
	// 10×10 cells, one per percent of the window.
	const cells = 100
	type run struct {
		n     int
		glyph string
		tok   theme.Token
	}
	var runs []run
	used := 0
	for _, cat := range categories {
		v := c.Breakdown[cat.key]
		if v <= 0 {
			continue
		}
		n := int((v*cells + win - 1) / win)
		n = min(max(n, 1), cells-used)
		runs = append(runs, run{n, g.Used, cat.tok})
		used += n
	}
	buffer := 0
	if c.AutoCompact && c.Threshold > 0 && c.Threshold < win {
		buffer = int((win - c.Threshold) * cells / win)
	}
	free := max(cells-used-buffer, 0)
	runs = append(runs, run{free, g.Free, theme.Subtle})
	runs = append(runs, run{cells - used - free, g.Buffer, theme.Subtle})
	var grid []string
	var row []string
	for _, r := range runs {
		for i := 0; i < r.n; i++ {
			row = append(row, th.Render(r.tok, r.glyph))
			if len(row) == 10 {
				grid = append(grid, strings.Join(row, " "))
				row = nil
			}
		}
	}
	if len(row) > 0 {
		grid = append(grid, strings.Join(row, " "))
	}

	// Legend.
	head := fmt.Sprintf("%s · %s/%s tokens (%s)", kit.Clean(c.Model), kit.Tokens(c.EstimatedTokens), kit.Tokens(win), kit.Percent(c.EstimatedTokens, win))
	legend := []string{th.Render(theme.TextStrong, head)}
	label := "Estimated usage by category"
	if !c.Estimated {
		label = "Usage by category"
	}
	legend = append(legend, kit.Dim(env, label))
	for _, cat := range categories {
		v, ok := c.Breakdown[cat.key]
		if !ok || (v == 0 && (cat.key == "compaction_summary" || cat.key == "memory")) {
			continue
		}
		legend = append(legend, th.Render(cat.tok, g.Used)+" "+fmt.Sprintf("%s: %s tokens (%s)", cat.label, kit.Tokens(v), kit.Percent(v, win)))
	}
	freeTok := max(win-c.EstimatedTokens-(win-c.Threshold)*boolInt(buffer > 0), 0)
	legend = append(legend, th.Render(theme.Subtle, g.Free)+" "+fmt.Sprintf("Free space: %s (%s)", kit.Tokens(freeTok), kit.Percent(freeTok, win)))
	if buffer > 0 {
		legend = append(legend, th.Render(theme.Subtle, g.Buffer)+" "+fmt.Sprintf("Autocompact buffer: %s (%s)", kit.Tokens(win-c.Threshold), kit.Percent(win-c.Threshold, win)))
	}

	gridW := 19
	if w-2 >= gridW+3+30 {
		n := max(len(grid), len(legend))
		for i := 0; i < n; i++ {
			l := strings.Repeat(" ", gridW)
			if i < len(grid) {
				l = grid[i] + strings.Repeat(" ", max(gridW-term.Width(grid[i]), 0))
			}
			r := ""
			if i < len(legend) {
				r = term.Truncate(legend[i], w-2-gridW-3)
			}
			out = append(out, strings.TrimRight("  "+l+"   "+r, " "))
		}
	} else {
		for _, l := range grid {
			out = append(out, "  "+l)
		}
		out = append(out, "")
		for _, l := range legend {
			out = append(out, "  "+term.Truncate(l, w-2))
		}
	}

	// Real figures and notes.
	out = append(out, "")
	if c.LastInputTokens != nil {
		out = append(out, "  "+fmt.Sprintf("Last request: %s input tokens (reported by the provider)", kit.Tokens(*c.LastInputTokens)))
	}
	if c.Estimated {
		out = append(out, "  "+kit.Dim(env, "Estimates of the next request at 4 bytes per token."))
	}
	if c.ContextWindowSource == "default" {
		out = append(out, "  "+kit.Dim(env, "Context window: the daemon default (the model's window is not configured)."))
	}
	if c.AutoCompact && c.Threshold > 0 {
		out = append(out, "  "+kit.Dim(env, fmt.Sprintf("Auto-compacts at %s tokens · /compact to free space now", kit.Tokens(c.Threshold))))
	} else if !c.AutoCompact {
		out = append(out, "  "+kit.Dim(env, "Auto-compaction is off · /compact to free space"))
	}
	if c.Compactions > 0 {
		out = append(out, "  "+kit.Dim(env, fmt.Sprintf("%d compaction(s) so far", c.Compactions)))
	}

	if o.Instructions != nil {
		out = append(out, "", "  "+th.Render(theme.TextStrong, "Instruction files"))
		out = append(out, fileRows(env, o, instructionRows(o.Instructions), w)...)
	}
	if o.Memory != nil {
		out = append(out, "", "  "+th.Render(theme.TextStrong, "Memory files"))
		var rows [][2]string
		for _, e := range o.Memory {
			rows = append(rows, [2]string{term.HomeRel(kit.Clean(e.Path), o.Home) + " (" + kit.Clean(e.Scope) + ")", kit.Bytes(e.Bytes)})
		}
		out = append(out, fileRows(env, o, rows, w)...)
	}
	return out
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func instructionRows(files []InstructionFile) [][2]string {
	var rows [][2]string
	for _, f := range files {
		label := kit.Clean(f.Path) + " (" + kit.Clean(f.Scope) + ")"
		var notes []string
		if !f.Loaded {
			notes = append(notes, "not loaded")
		}
		if f.OnDemand {
			notes = append(notes, "on demand")
		}
		if f.Truncated {
			notes = append(notes, "truncated")
		}
		size := kit.Bytes(f.Bytes)
		if len(notes) > 0 {
			size += " · " + strings.Join(notes, ", ")
		}
		rows = append(rows, [2]string{label, size})
	}
	return rows
}

func fileRows(env dialogs.Env, o ContextOptions, rows [][2]string, w int) []string {
	if len(rows) == 0 {
		return []string{"  " + kit.Dim(env, "none")}
	}
	limit := len(rows)
	if !o.All && limit > 8 {
		limit = 7
	}
	for i := range rows {
		rows[i][0] = term.HomeRel(rows[i][0], o.Home)
	}
	out := kit.Columns(env, rows[:limit], w, 2)
	if limit < len(rows) {
		out = append(out, "  "+kit.Dim(env, fmt.Sprintf("… %d more · /context all", len(rows)-limit)))
	}
	return out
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

// cost describes a cost figure honestly.
func cost(t state.UsageTotals) string {
	switch {
	case t.Requests == 0:
		return "no model calls yet"
	case t.CostMicroUSD == nil:
		return "unpriced (no price list for these models)"
	case !t.Priced:
		return kit.USD(*t.CostMicroUSD) + fmt.Sprintf(" + %d unpriced request(s)", t.UnpricedRequests)
	}
	return kit.USD(*t.CostMicroUSD)
}

func tokens(t state.UsageTotals) string {
	return fmt.Sprintf("%s input, %s output, %s cache read, %s cache write",
		kit.Tokens(t.Input), kit.Tokens(t.Output), kit.Tokens(t.CacheRead), kit.Tokens(t.CacheWrite))
}

func modelRows(env dialogs.Env, rows []ModelUsage, w int) []string {
	var out []string
	for _, m := range rows {
		name := kit.Clean(m.Model)
		if m.Provider != "" {
			name = kit.Clean(m.Provider) + "/" + name
		}
		line := name + ": " + tokens(m.UsageTotals)
		if m.CostMicroUSD != nil {
			note := ""
			if m.Multiplier != nil && *m.Multiplier != 1 {
				note = fmt.Sprintf(", configured rates ×%g", *m.Multiplier)
			}
			line += " (" + kit.USD(*m.CostMicroUSD) + note + ")"
		} else if m.Requests > 0 {
			line += " (unpriced)"
		}
		out = append(out, kit.Para(env, line, w, 6, theme.Text)...)
	}
	return out
}

// UsageLines renders the session usage report.
func UsageLines(env dialogs.Env, u Usage, w int) []string {
	t := u.Totals
	rows := [][2]string{
		{"Total cost", cost(t)},
		{"Total duration (API)", kit.Duration(u.APIMS)},
		{"Total duration (wall)", kit.Duration(u.WallMS)},
	}
	if u.LinesAdded != nil || u.LinesRemoved != nil {
		var a, r int64
		if u.LinesAdded != nil {
			a = *u.LinesAdded
		}
		if u.LinesRemoved != nil {
			r = *u.LinesRemoved
		}
		v := fmt.Sprintf("%d lines added, %d lines removed", a, r)
		if u.LinesPartial {
			v += " (some writes not counted)"
		}
		rows = append(rows, [2]string{"Total code changes", v})
	} else {
		rows = append(rows, [2]string{"Total code changes", "not reported"})
	}
	rows = append(rows, [2]string{"Requests", fmt.Sprint(t.Requests)})
	out := kit.Columns(env, rows, w, 2)
	out = append(out, "  Usage by model:")
	if len(u.ByModel) == 0 {
		out = append(out, "      "+kit.Dim(env, "no model calls yet"))
	} else {
		out = append(out, modelRows(env, u.ByModel, w)...)
	}
	if u.IncludeChildren && len(u.Children) > 0 {
		out = append(out, "", "  "+kit.Dim(env, fmt.Sprintf("Includes %d sub-agent session(s).", len(u.Children))))
	}
	return out
}

// RuntimeLines renders daemon-wide usage (runtime.usage).
func RuntimeLines(env dialogs.Env, r RuntimeUsage, w int) []string {
	rows := [][2]string{
		{"Sessions", fmt.Sprint(r.Sessions)},
		{"Total cost", cost(r.Totals)},
		{"Total duration (API)", kit.Duration(r.Totals.APIMS)},
		{"Requests", fmt.Sprint(r.Totals.Requests)},
	}
	if r.Since != "" {
		rows = append([][2]string{{"Since", kit.Clean(r.Since)}}, rows...)
	}
	out := kit.Columns(env, rows, w, 2)
	out = append(out, "  Usage by model:")
	if len(r.ByModel) == 0 {
		out = append(out, "      "+kit.Dim(env, "no model calls yet"))
	} else {
		out = append(out, modelRows(env, r.ByModel, w)...)
	}
	return out
}
