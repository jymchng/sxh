package usageview

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The Stats tab of the Settings dialog (Claude Code 2.1.337's /stats,
// SESS-24) from runtime.usage {stats: true} (docs/protocol/models.md).

// Stats is runtime.usage's stats aggregate.
type Stats struct {
	Timezone      string      `json:"timezone"`
	Days          []StatsDay  `json:"days"`
	Hours         []int64     `json:"hours"`
	TotalTokens   int64       `json:"total_tokens"`
	Sessions      int64       `json:"sessions"`
	ActiveDays    int64       `json:"active_days"`
	RangeDays     int64       `json:"range_days"`
	CurrentStreak int64       `json:"current_streak"`
	LongestStreak int64       `json:"longest_streak"`
	FavoriteModel *StatsModel `json:"favorite_model,omitempty"`
	MostActiveDay *struct {
		Date   string `json:"date"`
		Tokens int64  `json:"tokens"`
	} `json:"most_active_day,omitempty"`
	PeakHour       *int `json:"peak_hour,omitempty"`
	LongestSession *struct {
		SessionID  string `json:"session_id"`
		DurationMS int64  `json:"duration_ms"`
	} `json:"longest_session,omitempty"`
}

// StatsDay is one active day.
type StatsDay struct {
	Date       string       `json:"date"`
	Input      int64        `json:"input"`
	Output     int64        `json:"output"`
	CacheRead  int64        `json:"cache_read"`
	CacheWrite int64        `json:"cache_write"`
	Tokens     int64        `json:"tokens"`
	Requests   int64        `json:"requests"`
	Sessions   int64        `json:"sessions"`
	ByModel    []StatsModel `json:"by_model"`
}

// StatsModel is a model's token count.
type StatsModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Tokens   int64  `json:"tokens"`
}

// StatsUsage is the runtime.usage result with the stats aggregate.
type StatsUsage struct {
	RuntimeUsage
	Stats *Stats `json:"stats,omitempty"`
}

// Ranges are Claude Code's date ranges, in its cycling order ("r"), and
// the runtime.usage since value of each.
var Ranges = []struct{ Key, Label, Since string }{
	{"all", "All time", ""},
	{"7d", "Last 7 days", "7d"},
	{"30d", "Last 30 days", "30d"},
}

// books and spans are Claude Code's fun-fact comparisons (kf, vf).
var books = []struct {
	name   string
	tokens int64
}{
	{"The Little Prince", 22000}, {"The Old Man and the Sea", 35000}, {"A Christmas Carol", 37000},
	{"Animal Farm", 39000}, {"Fahrenheit 451", 60000}, {"The Great Gatsby", 62000},
	{"Slaughterhouse-Five", 64000}, {"Brave New World", 83000}, {"The Catcher in the Rye", 95000},
	{"Harry Potter and the Philosopher's Stone", 103000}, {"The Hobbit", 123000}, {"1984", 123000},
	{"To Kill a Mockingbird", 130000}, {"Pride and Prejudice", 156000}, {"Dune", 244000},
	{"Moby-Dick", 268000}, {"Crime and Punishment", 274000}, {"A Game of Thrones", 381000},
	{"Anna Karenina", 468000}, {"Don Quixote", 520000}, {"The Lord of the Rings", 576000},
	{"The Count of Monte Cristo", 603000}, {"Les Misérables", 689000}, {"War and Peace", 730000},
}

var spans = []struct {
	name    string
	minutes float64
}{
	{"a TED talk", 18}, {"an episode of The Office", 22}, {"listening to Abbey Road", 47},
	{"a yoga class", 60}, {"a World Cup soccer match", 90}, {"a half marathon (average time)", 120},
	{"the movie Inception", 148}, {"watching Titanic", 195}, {"a transatlantic flight", 420},
	{"a full night of sleep", 480},
}

// FunFacts are Claude Code's comparisons for the stats (Ca); the tab
// shows one of them at random.
func FunFacts(r RuntimeUsage, st *Stats) []string {
	var out []string
	io := r.Totals.Input + r.Totals.Output
	if io > 0 {
		for _, b := range books {
			if io < b.tokens {
				continue
			}
			if x := float64(io) / float64(b.tokens); x >= 2 {
				out = append(out, fmt.Sprintf("Your input and output are ~%dx the tokens in %s", int64(x), b.name))
			} else {
				out = append(out, "Your input and output are about as many tokens as "+b.name)
			}
		}
	}
	if st != nil && st.LongestSession != nil {
		min := float64(st.LongestSession.DurationMS) / 60000
		for _, s := range spans {
			if x := min / s.minutes; x >= 2 {
				out = append(out, fmt.Sprintf("Your longest session is ~%dx longer than %s", int64(x), s.name))
			}
		}
	}
	return out
}

// StatsView is what the Stats tab shows.
type StatsView struct {
	Usage *StatsUsage
	// Range indexes Ranges.
	Range int
	// Fact is the fun fact ("" = none).
	Fact string
	// Now is the current time (today in the stats' zone).
	Now time.Time
}

func accent(env dialogs.Env, s string, bold bool) string {
	sp := env.Theme.Spec(theme.Accent)
	sp.Bold = bold
	return sp.Render(s)
}

func bold(s string) string { return theme.Spec{Bold: true}.Render(s) }

// cell is Claude Code's 28-column "Label: value" cell (nt).
func cell(env dialogs.Env, label, value, tail string, b bool) string {
	if value == "" {
		return ""
	}
	return label + ": " + accent(env, value, b) + tail
}

// pair lays two cells side by side, 4 columns apart (Claude Code's $t).
func pair(a, b string) string {
	if b == "" {
		return "  " + a
	}
	return "  " + a + strings.Repeat(" ", max(28-term.Width(a), 1)+4) + b
}

func days(n int64) string {
	if n == 1 {
		return " day"
	}
	return " days"
}

// shortDate is Claude Code's "Dec 1" (fa).
func shortDate(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return kit.Clean(d)
	}
	return t.Format("Jan 2")
}

// RangeLine is Claude Code's date range selector (Cn): the chosen range
// bold in the accent colour, the others dim.
func RangeLine(env dialogs.Env, chosen int) string {
	var parts []string
	for i, r := range Ranges {
		if i == chosen {
			parts = append(parts, accent(env, r.Label, true))
		} else {
			parts = append(parts, kit.Dim(env, r.Label))
		}
	}
	return "  " + strings.Join(parts, kit.Dim(env, " · "))
}

// ModelName is a model as Claude Code's Stats names it: "Sonnet 5.5" for
// a Claude model id, else the id.
func ModelName(id string) string {
	if cm, ok := ccprompt.LookupClaudeModel(id); ok {
		return cm.Name
	}
	return kit.Clean(id)
}

// StatsLines renders the Stats tab's Overview: the heatmap, the range
// line and the facts (Claude Code 2.1.341 puts Models on its own sub-tab:
// ModelsLines).
func StatsLines(env dialogs.Env, v StatsView, w int) []string {
	u := v.Usage
	st := u.Stats
	var out []string
	if st == nil {
		return []string{"  " + kit.Dim(env, "Stats aren't available on this daemon")}
	}
	if len(st.Days) > 0 {
		for _, l := range Heatmap(env, st, w-2, v.Now) {
			out = append(out, "  "+l)
		}
		out = append(out, "")
	}
	out = append(out, RangeLine(env, v.Range), "")
	fav := ""
	if st.FavoriteModel != nil {
		fav = ModelName(st.FavoriteModel.Model)
	}
	out = append(out, pair(cell(env, "Favorite model", fav, "", true), cell(env, "Total tokens", kit.Tokens(st.TotalTokens), "", false)), "")
	longest := ""
	if st.LongestSession != nil {
		longest = kit.Duration(st.LongestSession.DurationMS)
	}
	most := ""
	if st.MostActiveDay != nil {
		most = shortDate(st.MostActiveDay.Date)
	}
	out = append(out,
		pair(cell(env, "Sessions", kit.Tokens(st.Sessions), "", false), cell(env, "Longest session", longest, "", false)),
		pair(cell(env, "Active days", fmt.Sprint(st.ActiveDays), kit.Dim(env, fmt.Sprintf("/%d", st.RangeDays)), false),
			cell(env, "Longest streak", fmt.Sprint(st.LongestStreak), days(st.LongestStreak), true)),
		pair(cell(env, "Most active day", most, "", false), cell(env, "Current streak", fmt.Sprint(st.CurrentStreak), days(st.CurrentStreak), true)))
	if st.TotalTokens > 0 {
		var in, outT, cr, cw int64
		for _, d := range st.Days {
			in, outT, cr, cw = in+d.Input, outT+d.Output, cr+d.CacheRead, cw+d.CacheWrite
		}
		out = append(out, "  "+kit.Dim(env, fmt.Sprintf("Input %s · Output %s · Cache read %s · Cache write %s",
			kit.Tokens(in), kit.Tokens(outT), kit.Tokens(cr), kit.Tokens(cw))))
	}
	if v.Fact != "" {
		out = append(out, "")
		out = append(out, kit.Para(env, v.Fact, w, 2, theme.Suggestion)...)
	}
	return out
}

// ModelsLines is the Models sub-tab: the range line, then Claude Code's
// Models view.
func ModelsLines(env dialogs.Env, v StatsView, w int) []string {
	if v.Usage.Stats == nil {
		return []string{"  " + kit.Dim(env, "Stats aren't available on this daemon")}
	}
	return append([]string{RangeLine(env, v.Range), ""}, modelsLines(env, v.Usage, w)...)
}

// modelsLines is Claude Code's Models view (wa): the "Tokens per day"
// chart of the top three models, then each model's share and tokens.
func modelsLines(env dialogs.Env, u *StatsUsage, w int) []string {
	models := append([]ModelUsage(nil), u.ByModel...)
	tot := func(m ModelUsage) int64 { return m.Input + m.Output + m.CacheRead + m.CacheWrite }
	sort.SliceStable(models, func(i, j int) bool { return tot(models[i]) > tot(models[j]) })
	if len(models) == 0 {
		return []string{"  " + kit.Dim(env, "No model usage in this period")}
	}
	var out []string
	if chart := TokensChart(env, u.Stats.Days, models, w-2); chart != nil {
		out = append(out, "  "+bold("Tokens per day"))
		for _, l := range chart {
			out = append(out, "  "+l)
		}
		out = append(out, "")
	}
	var total int64
	for _, m := range models {
		total += tot(m)
	}
	for _, m := range models {
		// Claude Code 2.1.341 (live): "● Sonnet 5.5 (100%)".
		out = append(out,
			"  "+env.Glyphs.Bullet+" "+bold(ModelName(m.Model))+kit.Dim(env, " ("+kit.Percent(tot(m), total)+")"),
			"  "+kit.Dim(env, fmt.Sprintf("  In: %s · Out: %s", kit.Tokens(m.Input), kit.Tokens(m.Output))),
			"  "+kit.Dim(env, fmt.Sprintf("  Cache: %s read · %s write", kit.Tokens(m.CacheRead), kit.Tokens(m.CacheWrite))))
	}
	return out
}

// Heatmap is Claude Code's activity grid (ks): a column per week (up to
// 52), a row per weekday, ░▒▓█ by quartile of the day's requests, month
// labels on top and the "Less … More" legend below.
func Heatmap(env dialogs.Env, st *Stats, w int, now time.Time) []string {
	loc, err := time.LoadLocation(st.Timezone)
	if err != nil || st.Timezone == "" {
		loc = time.UTC
	}
	today := now.In(loc)
	today = time.Date(today.Year(), today.Month(), today.Day(), 12, 0, 0, 0, loc)
	weeks := min(52, max(10, w-4))
	byDate := map[string]int64{}
	var counts []int64
	for _, d := range st.Days {
		byDate[d.Date] = d.Requests
		if d.Requests > 0 {
			counts = append(counts, d.Requests)
		}
	}
	sort.Slice(counts, func(i, j int) bool { return counts[i] < counts[j] })
	level := func(n int64) int {
		if n == 0 || len(counts) == 0 {
			return 0
		}
		q := func(f float64) int64 { return counts[int(float64(len(counts))*f)] }
		switch {
		case n >= q(0.75):
			return 4
		case n >= q(0.5):
			return 3
		case n >= q(0.25):
			return 2
		}
		return 1
	}
	shade := func(l int) string {
		switch l {
		case 1:
			return env.Theme.Render(theme.Accent, "░")
		case 2:
			return env.Theme.Render(theme.Accent, "▒")
		case 3:
			return env.Theme.Render(theme.Accent, "▓")
		case 4:
			return env.Theme.Render(theme.Accent, "█")
		}
		return kit.Dim(env, "·")
	}
	weekStart := today.AddDate(0, 0, -int(today.Weekday()))
	start := weekStart.AddDate(0, 0, -(weeks-1)*7)
	grid := make([][]string, 7)
	var months []time.Month
	var at []int // the week each month starts in
	last := time.Month(0)
	day := start
	for j := 0; j < weeks; j++ {
		for z := 0; z < 7; z++ {
			if day.After(today) {
				grid[z] = append(grid[z], " ")
				day = day.AddDate(0, 0, 1)
				continue
			}
			if z == 0 && day.Month() != last {
				if j > 0 {
					months = append(months, day.Month())
					at = append(at, j)
				}
				last = day.Month()
			}
			grid[z] = append(grid[z], shade(level(byDate[day.Format("2006-01-02")])))
			day = day.AddDate(0, 0, 1)
		}
	}
	var out []string
	// Claude Code 2.1.341 (live): each month's name over the week it
	// starts in ("Jan Feb Mar  Apr"), none for the month the grid opens
	// in, a name that would touch the previous one left out.
	var hdr strings.Builder
	col := 0
	for i, mo := range months {
		if at[i] < col {
			continue
		}
		hdr.WriteString(strings.Repeat(" ", at[i]-col) + mo.String()[:3])
		col = at[i] + 4
	}
	out = append(out, "    "+strings.TrimRight(hdr.String(), " "))
	names := []string{"   ", "Mon", "   ", "Wed", "   ", "Fri", "   "}
	for z := 0; z < 7; z++ {
		out = append(out, names[z]+" "+strings.Join(grid[z], ""))
	}
	return append(out, "", "    Less "+strings.Join([]string{shade(1), shade(2), shade(3), shade(4)}, " ")+" More")
}

// chartTokens is Claude Code's chart axis format: 1.2B, 3.4M, 12k, 950,
// padded to 6 columns.
func chartTokens(v float64) string {
	var s string
	switch {
	case v >= 999950000:
		s = fmt.Sprintf("%.1fB", v/1e9)
	case v >= 1e6:
		s = fmt.Sprintf("%.1fM", v/1e6)
	case v >= 1000:
		s = fmt.Sprintf("%.0fk", v/1000)
	default:
		s = fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%6s", s)
}

// TokensChart is Claude Code's "Tokens per day" chart (ka): an 8-row
// line chart of the top three models' daily tokens (suggestion, success
// and warning colours), its date labels and the legend; nil with fewer
// than two active days.
func TokensChart(env dialogs.Env, ds []StatsDay, models []ModelUsage, w int) []string {
	if len(ds) < 2 || len(models) == 0 {
		return nil
	}
	cols := min(52, max(20, w-7))
	var pts []StatsDay
	if len(ds) >= cols {
		pts = ds[len(ds)-cols:]
	} else {
		rep := cols / len(ds)
		for _, d := range ds {
			for i := 0; i < rep; i++ {
				pts = append(pts, d)
			}
		}
	}
	toks := []theme.Token{theme.Suggestion, theme.Success, theme.Warning}
	var series [][]float64
	var legend []string
	for _, m := range models[:min(3, len(models))] {
		s := make([]float64, len(pts))
		any := false
		for i, d := range pts {
			for _, bm := range d.ByModel {
				if bm.Model == m.Model && (m.Provider == "" || bm.Provider == m.Provider) {
					s[i] += float64(bm.Tokens)
				}
			}
			any = any || s[i] > 0
		}
		if any {
			legend = append(legend, env.Theme.Render(toks[len(series)%3], "●")+" "+kit.Clean(m.Model))
			series = append(series, s)
		}
	}
	if len(series) == 0 {
		return nil
	}
	out := plot(env, series, toks, 8)
	out = append(out, kit.Dim(env, axisLabels(pts, 7)), strings.Join(legend, " · "))
	return out
}

// plot draws series as an asciichart line chart of height rows.
func plot(env dialogs.Env, series [][]float64, toks []theme.Token, height int) []string {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range series {
		for _, v := range s {
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	rng := hi - lo
	if rng == 0 {
		rng = 1
	}
	ratio := float64(height) / rng
	min2, max2 := int(math.Round(lo*ratio)), int(math.Round(hi*ratio))
	rows := max(max2-min2, 0)
	width := len(series[0])
	const off = 7
	grid := make([][]string, rows+1)
	for y := range grid {
		grid[y] = make([]string, width+off)
		for x := range grid[y] {
			grid[y][x] = " "
		}
	}
	for y := min2; y <= max2; y++ {
		label := chartTokens(hi - float64(y-min2)*rng/float64(max(rows, 1)))
		r := grid[y-min2]
		for i, c := range []rune(label) {
			if i < off-1 {
				r[i] = string(c)
			}
		}
		if y == 0 {
			r[off-1] = "┼"
		} else {
			r[off-1] = "┤"
		}
	}
	for si, s := range series {
		paint := func(y, x int, c string) {
			if y >= 0 && y <= rows {
				grid[y][x] = env.Theme.Render(toks[si%len(toks)], c)
			}
		}
		at := func(v float64) int { return int(math.Round(v*ratio)) - min2 }
		paint(rows-at(s[0]), off-1, "┼")
		for x := 0; x+1 < len(s); x++ {
			y0, y1 := at(s[x]), at(s[x+1])
			if y0 == y1 {
				paint(rows-y0, x+off, "─")
				continue
			}
			if y0 > y1 {
				paint(rows-y1, x+off, "╰")
				paint(rows-y0, x+off, "╮")
			} else {
				paint(rows-y1, x+off, "╭")
				paint(rows-y0, x+off, "╯")
			}
			for y := min(y0, y1) + 1; y < max(y0, y1); y++ {
				paint(rows-y, x+off, "│")
			}
		}
	}
	out := make([]string, len(grid))
	for i, r := range grid {
		out[i] = strings.TrimRight(strings.Join(r, ""), " ")
	}
	return out
}

// axisLabels is Claude Code's date row under the chart (Vf): two to four
// "Dec 1" labels spread along the columns.
func axisLabels(pts []StatsDay, off int) string {
	if len(pts) == 0 {
		return ""
	}
	n := min(4, max(2, len(pts)/8))
	span := len(pts) - 6
	step := max(span/max(n-1, 1), 1)
	line := strings.Repeat(" ", off)
	at := 0
	for i := 0; i < n; i++ {
		pos := min(i*step, len(pts)-1)
		label := shortDate(pts[pos].Date)
		gap := max(1, pos-at)
		if i == 0 {
			gap = pos
		}
		line += strings.Repeat(" ", gap) + label
		at = pos + len(label)
	}
	return line
}
