package insights

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DateRange is the first and last day of the analyzed sessions.
type DateRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// SessionSummary is one row of the aggregate's session summaries.
type SessionSummary struct {
	ID      string `json:"id"`
	Date    string `json:"date"`
	Summary string `json:"summary"`
	Goal    string `json:"goal,omitempty"`
}

// MultiClauding counts sessions run in parallel.
type MultiClauding struct {
	OverlapEvents      int `json:"overlap_events"`
	SessionsInvolved   int `json:"sessions_involved"`
	UserMessagesDuring int `json:"user_messages_during"`
}

// AutoModeStats are the permission-mode stats of the recent sessions.
type AutoModeStats struct {
	AutoSessions              int  `json:"auto_sessions"`
	NonAutoSessions           int  `json:"non_auto_sessions"`
	EstimatedPromptsInNonAuto int  `json:"estimated_prompts_in_non_auto"`
	DestructiveInNonAuto      int  `json:"destructive_in_non_auto"`
	RecentAllAuto             bool `json:"recent_all_auto"`
}

// Data is the aggregate of the analyzed sessions (Claude Code's Nt).
type Data struct {
	TotalSessions          int              `json:"total_sessions"`
	SessionsWithFacets     int              `json:"sessions_with_facets"`
	DateRange              DateRange        `json:"date_range"`
	TotalMessages          int              `json:"total_messages"`
	TotalDurationHours     float64          `json:"total_duration_hours"`
	TotalInputTokens       int64            `json:"total_input_tokens"`
	TotalOutputTokens      int64            `json:"total_output_tokens"`
	ToolCounts             map[string]int   `json:"tool_counts"`
	Languages              map[string]int   `json:"languages"`
	GitCommits             int              `json:"git_commits"`
	GitPushes              int              `json:"git_pushes"`
	Projects               map[string]int   `json:"projects"`
	GoalCategories         map[string]int   `json:"goal_categories"`
	Outcomes               map[string]int   `json:"outcomes"`
	Satisfaction           map[string]int   `json:"satisfaction"`
	Helpfulness            map[string]int   `json:"helpfulness"`
	SessionTypes           map[string]int   `json:"session_types"`
	Friction               map[string]int   `json:"friction"`
	Success                map[string]int   `json:"success"`
	SessionSummaries       []SessionSummary `json:"session_summaries"`
	TotalInterruptions     int              `json:"total_interruptions"`
	TotalToolErrors        int              `json:"total_tool_errors"`
	ToolErrorCategories    map[string]int   `json:"tool_error_categories"`
	UserResponseTimes      []float64        `json:"user_response_times"`
	MedianResponseTime     float64          `json:"median_response_time"`
	AvgResponseTime        float64          `json:"avg_response_time"`
	SessionsUsingTaskAgent int              `json:"sessions_using_task_agent"`
	SessionsUsingMCP       int              `json:"sessions_using_mcp"`
	SessionsUsingWebSearch int              `json:"sessions_using_web_search"`
	SessionsUsingWebFetch  int              `json:"sessions_using_web_fetch"`
	TotalLinesAdded        int              `json:"total_lines_added"`
	TotalLinesRemoved      int              `json:"total_lines_removed"`
	TotalFilesModified     int              `json:"total_files_modified"`
	DaysActive             int              `json:"days_active"`
	MessagesPerDay         float64          `json:"messages_per_day"`
	MessageHours           []int            `json:"message_hours"`
	MultiClauding          MultiClauding    `json:"multi_clauding"`
	AutoModeStats          AutoModeStats    `json:"auto_mode_stats"`
	TotalSessionsScanned   int              `json:"total_sessions_scanned"`
	SessionsLeftOut        int              `json:"sessions_left_out"`
}

const (
	recentSessions    = 20 // Qe
	minAutoSessions   = 5  // Lt
	autoShareMin      = 0.25
	minNonAutoPrompts = 3 // Ht
)

// datePart is Claude Code's Be(s, "T").
func datePart(s string) string {
	d, _, _ := strings.Cut(s, "T")
	return d
}

func addCounts(dst map[string]int, src map[string]int) {
	for k, v := range src {
		dst[k] += v
	}
}

func addPositive(dst map[string]int, src map[string]int) {
	for k, v := range src {
		if v > 0 {
			dst[k] += v
		}
	}
}

// Aggregate computes the report data (Claude Code's Nt).
func Aggregate(metas []Meta, facets map[string]*Facets) Data {
	d := Data{
		TotalSessions: len(metas), SessionsWithFacets: len(facets),
		ToolCounts: map[string]int{}, Languages: map[string]int{}, Projects: map[string]int{},
		GoalCategories: map[string]int{}, Outcomes: map[string]int{}, Satisfaction: map[string]int{},
		Helpfulness: map[string]int{}, SessionTypes: map[string]int{}, Friction: map[string]int{},
		Success: map[string]int{}, SessionSummaries: []SessionSummary{}, ToolErrorCategories: map[string]int{},
		UserResponseTimes: []float64{}, MessageHours: []int{},
	}
	type modeRow struct {
		startTime            string
		auto                 bool
		prompts, destructive int
	}
	var starts []string
	var modes []modeRow
	for _, r := range metas {
		starts = append(starts, r.StartTime)
		d.TotalMessages += r.UserMessageCount
		d.TotalDurationHours += float64(r.DurationMinutes) / 60
		d.TotalInputTokens += r.InputTokens
		d.TotalOutputTokens += r.OutputTokens
		d.GitCommits += r.GitCommits
		d.GitPushes += r.GitPushes
		d.TotalInterruptions += r.UserInterruptions
		d.TotalToolErrors += r.ToolErrors
		addCounts(d.ToolErrorCategories, r.ToolErrorCategories)
		d.UserResponseTimes = append(d.UserResponseTimes, r.UserResponseTimes...)
		if r.UsesTaskAgent {
			d.SessionsUsingTaskAgent++
		}
		if r.UsesMCP {
			d.SessionsUsingMCP++
		}
		if r.UsesWebSearch {
			d.SessionsUsingWebSearch++
		}
		if r.UsesWebFetch {
			d.SessionsUsingWebFetch++
		}
		d.TotalLinesAdded += r.LinesAdded
		d.TotalLinesRemoved += r.LinesRemoved
		d.TotalFilesModified += r.FilesModified
		d.MessageHours = append(d.MessageHours, r.MessageHours...)
		if r.BashWouldPromptCount != nil {
			switch m := r.PermissionMode; m {
			case "auto", "default", "acceptEdits":
				row := modeRow{startTime: r.StartTime, auto: m == "auto"}
				if !row.auto {
					row.prompts = *r.BashWouldPromptCount
					if m == "default" {
						row.prompts += r.FileEditToolCount
					}
					row.destructive = r.DestructiveCommandCount
				}
				modes = append(modes, row)
			}
		}
		addCounts(d.ToolCounts, r.ToolCounts)
		addCounts(d.Languages, r.Languages)
		if r.ProjectPath != "" {
			d.Projects[r.ProjectPath]++
		}
		f := facets[r.SessionID]
		if f != nil {
			addPositive(d.GoalCategories, f.GoalCategories)
			d.Outcomes[f.Outcome]++
			addPositive(d.Satisfaction, f.UserSatisfactionCounts)
			d.Helpfulness[f.ClaudeHelpfulness]++
			d.SessionTypes[f.SessionType]++
			addPositive(d.Friction, f.FrictionCounts)
			if f.PrimarySuccess != "none" {
				d.Success[f.PrimarySuccess]++
			}
		}
		if len(d.SessionSummaries) < 50 {
			id := r.SessionID
			if len(id) > 8 {
				id = id[:8]
			}
			sum := r.Summary
			if sum == "" {
				sum = clip(r.FirstPrompt, 100)
			}
			s := SessionSummary{ID: id, Date: datePart(r.StartTime), Summary: sum}
			if f != nil {
				s.Goal = f.UnderlyingGoal
			}
			d.SessionSummaries = append(d.SessionSummaries, s)
		}
	}
	sort.Strings(starts)
	if len(starts) > 0 {
		d.DateRange = DateRange{Start: datePart(starts[0]), End: datePart(starts[len(starts)-1])}
	}
	if n := len(d.UserResponseTimes); n > 0 {
		sorted := append([]float64(nil), d.UserResponseTimes...)
		sort.Float64s(sorted)
		d.MedianResponseTime = sorted[n/2]
		sum := 0.0
		for _, v := range d.UserResponseTimes {
			sum += v
		}
		d.AvgResponseTime = sum / float64(n)
	}
	days := map[string]bool{}
	for _, s := range starts {
		days[datePart(s)] = true
	}
	d.DaysActive = len(days)
	if d.DaysActive > 0 {
		d.MessagesPerDay = roundHalfUp(float64(d.TotalMessages)/float64(d.DaysActive)*10) / 10
	}
	d.MultiClauding = multiClauding(metas)
	sort.SliceStable(modes, func(i, j int) bool { return modes[i].startTime > modes[j].startTime })
	recent := modes[:min(len(modes), recentSessions)]
	for _, r := range recent {
		if r.auto {
			d.AutoModeStats.AutoSessions++
		} else {
			d.AutoModeStats.NonAutoSessions++
			d.AutoModeStats.EstimatedPromptsInNonAuto += r.prompts
			d.AutoModeStats.DestructiveInNonAuto += r.destructive
		}
	}
	d.AutoModeStats.RecentAllAuto = len(recent) >= 3 && recent[0].auto && recent[1].auto && recent[2].auto
	return d
}

// multiClauding detects sessions used in parallel (Claude Code's Dt):
// a user message of another session between two messages of a session
// less than 30 minutes apart.
func multiClauding(metas []Meta) MultiClauding {
	type ev struct {
		ts  int64
		sid string
	}
	var s []ev
	for _, m := range metas {
		for _, t := range m.UserMessageTimestamps {
			tt, err := time.Parse(time.RFC3339Nano, t)
			if err != nil {
				continue
			}
			s = append(s, ev{tt.UnixMilli(), m.SessionID})
		}
	}
	sort.SliceStable(s, func(i, j int) bool { return s[i].ts < s[j].ts })
	pairs, msgs := map[string]bool{}, map[string]bool{}
	c := 0
	last := map[string]int{}
	key := func(e ev) string { return strconv.FormatInt(e.ts, 10) + ":" + e.sid }
	for w, r := range s {
		for c < w && r.ts-s[c].ts > 1800000 {
			if i, ok := last[s[c].sid]; ok && i == c {
				delete(last, s[c].sid)
			}
			c++
		}
		if h, ok := last[r.sid]; ok {
			for m := h + 1; m < w; m++ {
				x := s[m]
				if x.sid != r.sid {
					ids := []string{r.sid, x.sid}
					sort.Strings(ids)
					pairs[ids[0]+":"+ids[1]] = true
					msgs[key(ev{s[h].ts, r.sid})] = true
					msgs[key(x)] = true
					msgs[key(r)] = true
					break
				}
			}
		}
		last[r.sid] = w
	}
	involved := map[string]bool{}
	for p := range pairs {
		a, b, _ := strings.Cut(p, ":")
		involved[a], involved[b] = true, true
	}
	return MultiClauding{OverlapEvents: len(pairs), SessionsInvolved: len(involved), UserMessagesDuring: len(msgs)}
}

// Gates are the permission facts behind the auto-mode recommendation.
type Gates struct {
	AutoModeAvailable           bool
	CurrentSessionIsAuto        bool
	SandboxAutoAllowActive      bool
	CurrentSessionSeesNoDialogs bool
	LiveArbiterIsAutoClassifier bool
	SetupSkillAvailable         bool
	HasAutoModeEnvironment      bool
}

// Reco is the auto-mode recommendation (Claude Code's Ut).
type Reco struct {
	Kind                string // "switch_to_auto" or "run_setup"
	EstimatedPrompts    int
	NonAutoSessions     int
	DestructiveCommands int
}

// Recommend is Claude Code's Ut (nil: no recommendation).
func Recommend(d Data, g Gates) *Reco {
	if !g.AutoModeAvailable {
		return nil
	}
	s := d.AutoModeStats
	total := s.AutoSessions + s.NonAutoSessions
	if total < minAutoSessions {
		return nil
	}
	if !(g.CurrentSessionIsAuto || s.RecentAllAuto || float64(s.AutoSessions)/float64(total) >= autoShareMin) {
		if g.SandboxAutoAllowActive || g.CurrentSessionSeesNoDialogs || g.LiveArbiterIsAutoClassifier ||
			s.EstimatedPromptsInNonAuto < minNonAutoPrompts {
			return nil
		}
		return &Reco{Kind: "switch_to_auto", EstimatedPrompts: s.EstimatedPromptsInNonAuto,
			NonAutoSessions: s.NonAutoSessions, DestructiveCommands: s.DestructiveInNonAuto}
	}
	if !g.HasAutoModeEnvironment && g.SetupSkillAvailable {
		return &Reco{Kind: "run_setup"}
	}
	return nil
}

// roughly is Claude Code's Ze: two significant digits from 100 up.
func roughly(n int) int {
	if n < 100 {
		return n
	}
	o := math.Pow(10, math.Floor(math.Log10(float64(n)))-1)
	return int(roundHalfUp(float64(n)/o) * o)
}

// TipLine is Claude Code's Bt.
func TipLine(r *Reco) string {
	switch r.Kind {
	case "switch_to_auto":
		return "Tip: auto mode could have handled up to ~" + localeInt(roughly(r.EstimatedPrompts)) +
			" permission prompts across " + localeInt(r.NonAutoSessions) +
			" of your recent sessions — press Shift+Tab until the mode indicator shows auto."
	case "run_setup":
		return "Tip: you already use auto mode — run /auto-mode-setup once to teach it your environment and improve its decisions."
	}
	return ""
}

// localeInt is toLocaleString() in en-US: 1,234.
func localeInt(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
