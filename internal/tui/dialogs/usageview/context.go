package usageview

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /context as Claude Code 2.1.337 renders it (module vn, V, Ujr): the
// "Context usage" title, the grid beside the model and the "Estimated
// tokens by category" legend, the auto-compact window, the detail
// sections (collapsed in fullscreen to counts and "/context all to
// expand") and the Suggestions; ContextMeta is the markdown the model
// reads in place of the grid.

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

// ContextOptions are the facts around the context report.
type ContextOptions struct {
	Instructions []InstructionFile // nil: not known (gate closed)
	Memory       []MemoryEntry     // nil: not known
	Home         string
	// All expands the detail sections (/context all); Claude Code's
	// fullscreen collapses them otherwise.
	All bool
	// ModelName is the model's display name, ModelID its id ("" = the
	// session.context model).
	ModelName, ModelID string
	// Narrow is a terminal under 80 columns (a 5×5 grid).
	Narrow bool
	// Unbounded lists every row of ContextMeta's tables (Claude Code's
	// print-mode /context report); otherwise ten, then "and N more".
	Unbounded bool
}

// Category is one row of the legend: Claude Code's categories, in its
// order, from session.context's breakdown.
type Category struct {
	Name   string
	Tokens int64
	Tok    theme.Token
	// Kind is "used", "free", "buffer" or "deferred" (definitions that
	// are not loaded: outside the total and the grid).
	Kind string
}

// compactBuffer is Claude Code's reserve with auto-compact off (N4r).
const compactBuffer = 3000

// Categories maps the breakdown to Claude Code's categories, in its
// order: System prompt, System tools, MCP tools, MCP server
// instructions, MCP tools (deferred), System tools (deferred), Custom
// agents, Memory files (sxh's instruction files and memory, Claude
// Code's CLAUDE.md and auto memory), Skills, Messages (the compaction
// summary included), then the buffer and Free space.
func Categories(c Context) []Category {
	b := c.Breakdown
	var out []Category
	add := func(name string, n int64, tok theme.Token) {
		if n > 0 {
			out = append(out, Category{Name: name, Tokens: n, Tok: tok, Kind: "used"})
		}
	}
	deferred := func(name string, n int64) {
		if n > 0 {
			out = append(out, Category{Name: name, Tokens: n, Tok: theme.Subtle, Kind: "deferred"})
		}
	}
	add("System prompt", b["system"], theme.Rule)
	add("System tools", b["tools"], theme.Subtle)
	add("MCP tools", b["mcp_tools"], theme.Agent6)
	add("MCP server instructions", b["mcp_instructions"], theme.Agent3)
	deferred("MCP tools (deferred)", b["mcp_tools_deferred"])
	deferred("System tools (deferred)", b["system_tools_deferred"])
	add("Custom agents", b["custom_agents"], theme.Suggestion)
	add("Memory files", b["instructions"]+b["memory"], theme.Accent)
	add("Skills", b["skills"], theme.Warning)
	add("Messages", b["messages"]+b["compaction_summary"], theme.ModeAcceptEdits)
	var used int64
	for _, x := range out {
		if x.Kind == "used" {
			used += x.Tokens
		}
	}
	win := c.Window()
	var buf Category
	switch {
	case c.AutoCompact && c.Threshold > 0 && c.Threshold < win:
		buf = Category{Name: "Autocompact buffer", Tokens: win - c.Threshold, Tok: theme.Subtle, Kind: "buffer"}
	case !c.AutoCompact:
		buf = Category{Name: "Compact buffer", Tokens: compactBuffer, Tok: theme.Subtle, Kind: "buffer"}
	}
	if buf.Kind != "" {
		out = append(out, buf)
	}
	return append(out, Category{Name: "Free space", Tokens: max(win-used-buf.Tokens, 0), Tok: theme.Rule, Kind: "free"})
}

// pct is Claude Code's share format (S_n): <0.1%, 2.5%, 21%.
func pct(part, whole int64) string {
	if whole <= 0 {
		return "0%"
	}
	e := float64(part) * 100 / float64(whole)
	switch {
	case e > 0 && e < 0.05:
		return "<0.1%"
	case e < 0.95:
		return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.1f", e), "0"), ".") + "%"
	}
	return fmt.Sprintf("%d%%", int64(math.Round(e)))
}

// cellOf is one grid square.
type cellOf struct {
	tok  theme.Token
	kind string
	full float64
}

// grid lays out Claude Code's squares: each used category gets at least
// one (its last one partly full), free space fills the rest, the buffer
// comes last.
func grid(c Context, cats []Category, narrow bool) [][]cellOf {
	win := c.Window()
	cols, rows := 10, 10
	switch {
	case narrow:
		cols, rows = 5, 5
	case win >= 1_000_000:
		cols, rows = 20, 10
	}
	total := cols * rows
	squares := func(x Category) int {
		n := int(math.Round(float64(x.Tokens) / float64(win) * float64(total)))
		if x.Kind != "free" {
			n = max(n, 1)
		}
		return n
	}
	fill := func(x Category) []cellOf {
		exact := float64(x.Tokens) / float64(win) * float64(total)
		whole := int(math.Floor(exact))
		frac := exact - float64(whole)
		var out []cellOf
		for i := 0; i < squares(x); i++ {
			f := 1.0
			if i == whole && frac > 0 {
				f = frac
			}
			out = append(out, cellOf{x.Tok, x.Kind, f})
		}
		return out
	}
	var cells []cellOf
	var buf *Category
	for i, x := range cats {
		switch x.Kind {
		case "used":
			for _, s := range fill(x) {
				if len(cells) < total {
					cells = append(cells, s)
				}
			}
		case "buffer":
			buf = &cats[i]
		}
	}
	bufN := 0
	if buf != nil {
		bufN = squares(*buf)
	}
	for len(cells) < total-bufN {
		cells = append(cells, cellOf{theme.Rule, "free", 1})
	}
	if buf != nil {
		for _, s := range fill(*buf) {
			if len(cells) < total {
				cells = append(cells, s)
			}
		}
	}
	var out [][]cellOf
	for r := 0; r < rows; r++ {
		lo, hi := r*cols, min((r+1)*cols, len(cells))
		if lo >= hi {
			break
		}
		out = append(out, cells[lo:hi])
	}
	return out
}

// memoryItems are the Memory files rows: the loaded instruction files
// and the memory entries, their tokens estimated by the daemon (history.EstimateText).
func memoryItems(o ContextOptions) []struct {
	path, typ string
	tokens    int64
} {
	var out []struct {
		path, typ string
		tokens    int64
	}
	for _, f := range o.Instructions {
		if f.Loaded {
			out = append(out, struct {
				path, typ string
				tokens    int64
			}{term.HomeRel(kit.Clean(f.Path), o.Home), scopeType(f.Scope), (f.Bytes + 3) / 4})
		}
	}
	for _, e := range o.Memory {
		out = append(out, struct {
			path, typ string
			tokens    int64
		}{term.HomeRel(kit.Clean(e.Path), o.Home), "AutoMem", (e.Bytes + 3) / 4})
	}
	return out
}

// sourceLabel is Claude Code's label of a definition's source (HSr).
func sourceLabel(s string) string {
	switch s {
	case "project":
		return "Project"
	case "user":
		return "User"
	case "local":
		return "Local"
	case "managed", "policy":
		return "Managed"
	case "plugin":
		return "Plugin"
	case "mcp":
		return "MCP"
	case "builtin", "bundled", "built-in":
		return "Built-in"
	case "":
		return "Other"
	}
	return s
}

// groupOrder is Claude Code's order of the source groups (et), then the
// others by name.
func groupOrder(groups map[string][]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range []string{"Project", "User", "Managed", "Plugin", "MCP", "Built-in"} {
		if len(groups[l]) > 0 {
			out = append(out, l)
			seen[l] = true
		}
	}
	var rest []string
	for l := range groups {
		if !seen[l] {
			rest = append(rest, l)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// approxTokens is Claude Code's format of a skill's estimate (Dae).
func approxTokens(n int64) string {
	if n < 20 {
		return "< 20"
	}
	return "~" + kit.Tokens((n+5)/10*10)
}

func scopeType(s string) string {
	switch s {
	case "project":
		return "Project"
	case "user":
		return "User"
	case "local":
		return "Local"
	case "managed":
		return "Managed"
	}
	return kit.Clean(s)
}

// overLimit is Claude Code's error line past the window ($jr).
func overLimit(c Context, total int64) string {
	if total <= c.Window() {
		return ""
	}
	cmd := "/compact"
	if c.CompactDisabled {
		cmd = "/clear"
	}
	return fmt.Sprintf("Context is %s tokens past the %s-token compaction window — run %s to reduce usage.",
		kit.Tokens(total-c.Window()), kit.Tokens(c.Window()), cmd)
}

// windowRow is Claude Code's "Auto-compact window" row (shown when the
// window is not the automatic one).
func windowRow(c Context) string {
	switch {
	case c.LoadRaise != nil:
		return LoadRaiseText(*c.LoadRaise)
	case c.ContextWindowSource == "default":
		return kit.Tokens(c.ContextWindow) + " tokens (default for an unrecognized model)"
	case c.AutoCompactWindowSource != "" && c.AutoCompactWindowSource != "auto":
		if c.AutoCompactWindow > 0 {
			return kit.Tokens(c.AutoCompactWindow) + " tokens"
		}
		return kit.Tokens(c.ContextWindow) + " tokens"
	case c.ContextWindowModelDefault:
		return kit.Tokens(c.ContextWindow) + " tokens (default for this model)"
	case c.AutoCompactAutoWindow > 0:
		return "auto (" + kit.Tokens(c.AutoCompactAutoWindow) + " tokens)"
	}
	return ""
}

// LoadRaiseText is Claude Code's wording of a raised auto-compact
// window (2.1.337, the /context row and its markdown).
func LoadRaiseText(r LoadRaise) string {
	return "raised from " + kit.Tokens(r.FromWindow) + " to " + kit.Tokens(r.ToWindow) + " tokens in this conversation, to fit what loads with every request"
}

// Suggestion is one entry of Claude Code's Suggestions box (Fe).
type Suggestion struct {
	Warning       bool
	Title, Detail string
	Save          int64
}

// Suggestions are Claude Code's suggestions that sxh's figures support:
// a nearly full context, large memory files, auto-compact off.
func Suggestions(c Context, o ContextOptions) []Suggestion {
	win := c.Window()
	total := c.EstimatedTokens
	p := int64(math.Round(float64(total) * 100 / float64(win)))
	var out []Suggestion
	if total <= win && p >= 80 {
		d := "Auto-compact will soon summarize older messages. Run /compact now to choose what's kept."
		switch {
		case c.CompactDisabled:
			d = "Compaction is off."
		case !c.AutoCompact:
			d = "Auto-compact is off. Run /compact to free space, or turn it on in /config."
		}
		out = append(out, Suggestion{Warning: true, Title: fmt.Sprintf("Context is %d%% full", p), Detail: d})
	}
	items := memoryItems(o)
	var mem int64
	for _, it := range items {
		mem += it.tokens
	}
	if share := float64(mem) * 100 / float64(win); share >= 5 && mem >= 5000 {
		sort.SliceStable(items, func(i, j int) bool { return items[i].tokens > items[j].tokens })
		var big []string
		for _, it := range items[:min(3, len(items))] {
			big = append(big, fmt.Sprintf("%s (%s)", it.path, kit.Tokens(it.tokens)))
		}
		out = append(out, Suggestion{Title: fmt.Sprintf("Memory files using %s tokens (%.0f%%)", kit.Tokens(mem), share),
			Detail: "Largest: " + strings.Join(big, ", ") + ". Use /memory to review and prune stale entries.", Save: mem * 3 / 10})
	}
	if !c.AutoCompact && !c.CompactDisabled && p >= 50 && p < 80 {
		out = append(out, Suggestion{Title: "Auto-compact is off",
			Detail: "Without auto-compact, the session stops at the context limit. Turn it on in /config or run /compact."})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Warning != out[j].Warning {
			return out[i].Warning
		}
		return out[i].Save > out[j].Save
	})
	return out
}

func boldText(s string) string { return theme.Spec{Bold: true}.Render(s) }

// ContextLines renders the /context output for width w.
func ContextLines(env dialogs.Env, c Context, o ContextOptions, w int) []string {
	g, th := env.Glyphs, env.Theme
	win := c.Window()
	out := []string{boldText("Context usage")}
	if win <= 0 {
		return append(out, kit.Dim(env, "sxh-daemon did not report a context window for this model."))
	}
	total := c.EstimatedTokens
	if e := overLimit(c, total); e != "" {
		out = append(out, th.Render(theme.Error, g.Cross+" "+e))
	}
	cats := Categories(c)
	var gridRows []string
	partial := g.Used
	if partial == "⛁" {
		partial = "⛀"
	}
	for _, r := range grid(c, cats, o.Narrow) {
		var b strings.Builder
		for _, s := range r {
			switch s.kind {
			case "free":
				b.WriteString(kit.Dim(env, g.Free) + " ")
			case "buffer":
				b.WriteString(th.Render(s.tok, g.Buffer) + " ")
			default:
				glyph := g.Used
				if s.full < 0.7 {
					glyph = partial
				}
				b.WriteString(th.Render(s.tok, glyph) + " ")
			}
		}
		gridRows = append(gridRows, strings.TrimRight(b.String(), " "))
	}
	name, id := o.ModelName, o.ModelID
	if id == "" {
		id = c.Model
	}
	if name == "" {
		name = id
	}
	var legend []string
	legend = append(legend, kit.Clean(name))
	if id != name {
		legend = append(legend, kit.Dim(env, kit.Clean(id)))
	}
	legend = append(legend, kit.Dim(env, fmt.Sprintf("%s/%s tokens (%s)", kit.Tokens(total), kit.Tokens(win), pct(total, win))),
		"", kit.Dim(env, "Estimated tokens by category"))
	for _, x := range cats {
		// The terminal's list has no deferred rows (Claude Code 2.1.358,
		// live with deferred system and MCP tools; `-p /context` lists
		// them: Markdown below).
		if x.Kind != "used" {
			continue
		}
		legend = append(legend, th.Render(x.Tok, g.Used)+" "+x.Name+": "+kit.Dim(env, fmt.Sprintf("%s (%s)", kit.Tokens(x.Tokens), pct(x.Tokens, win))))
	}
	for _, kind := range []string{"free", "buffer"} {
		for _, x := range cats {
			if x.Kind != kind || x.Tokens <= 0 {
				continue
			}
			mark, label := kit.Dim(env, g.Free), x.Name+": "
			if kind == "buffer" {
				mark, label = th.Render(x.Tok, g.Buffer), kit.Dim(env, x.Name+": ")
			}
			legend = append(legend, mark+" "+label+kit.Dim(env, fmt.Sprintf("%s (%s)", kit.Tokens(x.Tokens), pct(x.Tokens, win))))
		}
	}
	gridW := 0
	for _, r := range gridRows {
		gridW = max(gridW, term.Width(r))
	}
	// Three cells between the grid and the legend (Claude Code 2.1.341).
	if w >= gridW+3+23 {
		for i := 0; i < max(len(gridRows), len(legend)); i++ {
			l := strings.Repeat(" ", gridW)
			if i < len(gridRows) {
				l = gridRows[i] + strings.Repeat(" ", gridW-term.Width(gridRows[i]))
			}
			r := ""
			if i < len(legend) {
				r = term.Truncate(legend[i], w-gridW-3)
			}
			out = append(out, strings.TrimRight(l+"   "+r, " "))
		}
	} else {
		out = append(out, gridRows...)
		out = append(out, legend...)
	}
	if v := windowRow(c); v != "" {
		// Two spaces after the colon, as Claude Code 2.1.341 prints it.
		out = append(out, "", "Auto-compact window:  "+v)
	}
	items := memoryItems(o)
	tree := func(rows []string) {
		for i, r := range rows {
			branch := "├ "
			if i == len(rows)-1 {
				branch = "└ "
			}
			out = append(out, kit.Dim(env, branch)+r)
		}
	}
	section := func(title, note string) {
		out = append(out, "", boldText(title)+kit.Dim(env, " · "+note))
	}
	label := func(l string) { out = append(out, "", kit.Dim(env, l)) }
	valued := func(name, tokens string) string { return kit.Clean(name) + ": " + kit.Dim(env, tokens+" tokens") }
	if o.All {
		if len(c.MCPTools) > 0 {
			note := "/mcp"
			if c.ToolSearch {
				note += " (loaded on-demand)"
			}
			section("MCP tools", note)
			var loaded, avail []string
			// By name (Claude Code 2.1.358, live: echo, fail,
			// long_output, picture for a server that lists echo,
			// picture, fail, long_output).
			tools := append([]ContextTool(nil), c.MCPTools...)
			sort.SliceStable(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
			for _, t := range tools {
				if t.Loaded || !c.ToolSearch {
					loaded = append(loaded, valued(t.Name, kit.Tokens(t.Tokens)))
				} else {
					avail = append(avail, kit.Dim(env, kit.Clean(t.Name)))
				}
			}
			if c.ToolSearch {
				if len(loaded) > 0 {
					label("Loaded")
					tree(loaded)
				}
				if len(avail) > 0 {
					label("Available")
					tree(avail)
				}
			} else {
				tree(loaded)
			}
		}
		if len(c.Agents) > 0 {
			section("Custom agents", ".claude/agents/")
			groups := map[string][]string{}
			for _, a := range c.Agents {
				l := sourceLabel(a.Source)
				groups[l] = append(groups[l], valued(a.Name, kit.Tokens(a.Tokens)))
			}
			for _, l := range groupOrder(groups) {
				label(l)
				tree(groups[l])
			}
		}
		if len(items) > 0 {
			section("Memory files", "/memory")
			rows := make([]string, 0, len(items))
			for _, it := range items {
				rows = append(rows, it.path+": "+kit.Dim(env, kit.Tokens(it.tokens)+" tokens"))
			}
			tree(rows)
		}
		if len(c.Skills) > 0 && c.Breakdown["skills"] > 0 {
			section("Skills", "/skills")
			groups := map[string][]string{}
			// Largest first (Claude Code 2.1.358, live: dataviz ~480,
			// claude-api ~400, code-review ~360, … init ~20).
			skills := append([]ContextSkill(nil), c.Skills...)
			sort.SliceStable(skills, func(i, j int) bool { return skills[i].Tokens > skills[j].Tokens })
			for _, k := range skills {
				l := sourceLabel(k.Source)
				groups[l] = append(groups[l], valued(k.Name, approxTokens(k.Tokens)))
			}
			for _, l := range groupOrder(groups) {
				label(l)
				tree(groups[l])
			}
		}
	} else {
		var counts []string
		count := func(n int, noun, extra string) {
			if n <= 0 {
				return
			}
			if n != 1 {
				noun += "s"
			}
			counts = append(counts, fmt.Sprintf("%d %s%s", n, noun, extra))
		}
		onDemand := ""
		if c.ToolSearch {
			onDemand = " (loaded on-demand)"
		}
		count(len(c.MCPTools), "MCP tool", onDemand)
		count(len(c.Agents), "agent", "")
		count(len(items), "memory file", "")
		count(len(c.Skills), "skill", "")
		if len(counts) > 0 {
			out = append(out, "", kit.Dim(env, strings.Join(counts, " · ")), kit.Dim(env, "/context all to expand"))
		}
	}
	if sug := Suggestions(c, o); len(sug) > 0 {
		out = append(out, "", boldText("Suggestions"))
		for _, s := range sug {
			icon := th.Render(theme.Suggestion, "ℹ")
			if s.Warning {
				icon = th.Render(theme.Warning, g.Warning)
			}
			line := icon + " " + boldText(s.Title)
			if s.Save > 0 {
				line += kit.Dim(env, " → save ~"+kit.Tokens(s.Save))
			}
			out = append(out, line)
			for _, d := range term.Wrap(s.Detail, max(w-2, 10)) {
				out = append(out, "  "+kit.Dim(env, d))
			}
		}
	}
	return out
}

// ContextMeta is the markdown the model reads for a /context record
// (Claude Code's Ujr meta message).
func ContextMeta(c Context, o ContextOptions) string {
	win := c.Window()
	total := c.EstimatedTokens
	name := o.ModelName
	if name == "" {
		name = c.Model
	}
	var b strings.Builder
	b.WriteString("## Context Usage\n\n")
	fmt.Fprintf(&b, "**Model:** %s  \n", name)
	p := int64(0)
	if win > 0 {
		p = int64(math.Round(float64(total) * 100 / float64(win)))
	}
	fmt.Fprintf(&b, "**Tokens:** %s / %s (%d%%)\n", kit.Tokens(total), kit.Tokens(win), p)
	if c.LoadRaise != nil {
		fmt.Fprintf(&b, "\n**Auto-compact window:** %s\n", LoadRaiseText(*c.LoadRaise))
	}
	if e := overLimit(c, total); e != "" && win > 0 {
		if c.LoadRaise != nil {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "**Over limit:** %s\n", e)
	}
	b.WriteString("\n")
	if win <= 0 {
		return b.String()
	}
	cats := Categories(c)
	b.WriteString("### Estimated usage by category\n\n| Category | Tokens | Percentage |\n|----------|--------|------------|\n")
	row := func(x Category) {
		fmt.Fprintf(&b, "| %s | %s | %.1f%% |\n", x.Name, kit.Tokens(x.Tokens), float64(x.Tokens)*100/float64(win))
	}
	for _, x := range cats {
		if x.Kind == "used" || x.Kind == "deferred" {
			row(x)
		}
	}
	for _, kind := range []string{"free", "buffer"} {
		for _, x := range cats {
			if x.Kind == kind && x.Tokens > 0 {
				row(x)
			}
		}
	}
	b.WriteString("\n")
	metaBound := 10
	if o.Unbounded {
		metaBound = math.MaxInt
	}
	deferredShown := c.Breakdown["mcp_tools_deferred"] > 0
	var mcpRows []ContextTool
	for _, t := range c.MCPTools {
		if !deferredShown || t.Loaded {
			mcpRows = append(mcpRows, t)
		}
	}
	if len(mcpRows) > 0 {
		sort.SliceStable(mcpRows, func(i, j int) bool { return mcpRows[i].Tokens > mcpRows[j].Tokens })
		b.WriteString("### MCP Tools\n\n| Tool | Server | Tokens |\n|------|--------|--------|\n")
		for _, t := range mcpRows[:min(metaBound, len(mcpRows))] {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", t.Name, t.Server, kit.Tokens(t.Tokens))
		}
		if len(mcpRows) > metaBound {
			var rest int64
			for _, t := range mcpRows[metaBound:] {
				rest += t.Tokens
			}
			fmt.Fprintf(&b, "| and %d more |  | %s |\n", len(mcpRows)-metaBound, kit.Tokens(rest))
		}
		b.WriteString("\n")
	}
	if deferredShown {
		type srv struct {
			name   string
			count  int
			tokens int64
		}
		var servers []srv
		at := map[string]int{}
		for _, t := range c.MCPTools {
			if t.Loaded {
				continue
			}
			i, ok := at[t.Server]
			if !ok {
				i = len(servers)
				at[t.Server] = i
				servers = append(servers, srv{name: t.Server})
			}
			servers[i].count++
			servers[i].tokens += t.Tokens
		}
		if len(servers) > 0 {
			sort.SliceStable(servers, func(i, j int) bool { return servers[i].tokens > servers[j].tokens })
			b.WriteString("### Other MCP tools, by server\n\n| Server | Tools | Tokens if all were loaded |\n|--------|-------|---------------------------|\n")
			for _, x := range servers[:min(metaBound, len(servers))] {
				fmt.Fprintf(&b, "| %s | %d | %s |\n", x.name, x.count, kit.Tokens(x.tokens))
			}
			if len(servers) > metaBound {
				var rest int64
				for _, x := range servers[metaBound:] {
					rest += x.tokens
				}
				fmt.Fprintf(&b, "| and %d more |  | %s |\n", len(servers)-metaBound, kit.Tokens(rest))
			}
			b.WriteString("\n")
		}
	}
	if len(c.Agents) > 0 {
		b.WriteString("### Custom Agents\n\n| Agent Type | Source | Tokens |\n|------------|--------|--------|\n")
		for _, a := range c.Agents[:min(metaBound, len(c.Agents))] {
			l := sourceLabel(a.Source)
			if l == "Managed" {
				l = "Policy"
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", a.Name, l, kit.Tokens(a.Tokens))
		}
		if len(c.Agents) > metaBound {
			var rest int64
			for _, a := range c.Agents[metaBound:] {
				rest += a.Tokens
			}
			fmt.Fprintf(&b, "| and %d more |  | %s |\n", len(c.Agents)-metaBound, kit.Tokens(rest))
		}
		b.WriteString("\n")
	}
	if items := memoryItems(o); len(items) > 0 {
		b.WriteString("### Memory Files\n\n| Type | Path | Tokens |\n|------|------|--------|\n")
		sort.SliceStable(items, func(i, j int) bool { return items[i].tokens > items[j].tokens })
		bound := metaBound
		for _, it := range items[:min(bound, len(items))] {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", it.typ, it.path, kit.Tokens(it.tokens))
		}
		if len(items) > bound {
			var rest int64
			for _, it := range items[bound:] {
				rest += it.tokens
			}
			fmt.Fprintf(&b, "| and %d more |  | %s |\n", len(items)-bound, kit.Tokens(rest))
		}
		b.WriteString("\n")
	}
	if len(c.Skills) > 0 && c.Breakdown["skills"] > 0 {
		b.WriteString("### Skills\n\n| Skill | Source | Tokens |\n|-------|--------|--------|\n")
		for _, k := range c.Skills[:min(metaBound, len(c.Skills))] {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", k.Name, sourceLabel(k.Source), approxTokens(k.Tokens))
		}
		if len(c.Skills) > metaBound {
			var rest int64
			for _, k := range c.Skills[metaBound:] {
				rest += k.Tokens
			}
			fmt.Fprintf(&b, "| and %d more |  | %s |\n", len(c.Skills)-metaBound, approxTokens(rest))
		}
		b.WriteString("\n")
	}
	return b.String()
}
