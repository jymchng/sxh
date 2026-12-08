// Package insights is sxh's /insights report, ported from Claude Code
// 2.1.337 (its insights command module): per-session metadata, facets
// extracted by the model, the aggregate, the report sections the model
// writes, the HTML report under <sxh home>/usage-data and the prompt that
// hands the report to the conversation.
//
// Claude Code reads its JSONL transcripts; sxh reads the daemon's
// sessions, given to Run as Logs (the caller maps conversation items onto
// Messages).
package insights

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Message is one transcript entry, as Claude Code's insights reads it.
type Message struct {
	// Role is "user" or "assistant".
	Role string
	Time time.Time
	// Texts are the text blocks (a user prompt, an assistant reply).
	Texts []string
	// ToolUses are the assistant's tool calls.
	ToolUses []ToolUse
	// ToolResults are the user-side tool results.
	ToolResults []ToolResult
	// CompactSummary marks a summary of earlier conversation.
	CompactSummary bool
}

// ToolUse is a tool call: its name and input.
type ToolUse struct {
	Name  string
	Input map[string]any
}

// ToolResult is a tool result.
type ToolResult struct {
	IsError bool
	Content string
}

// Log is one session's transcript (Claude Code's log object).
type Log struct {
	SessionID      string
	ProjectPath    string
	Created        time.Time
	Modified       time.Time
	FirstPrompt    string
	Summary        string
	PermissionMode string
	Messages       []Message
	// InputTokens and OutputTokens are the session's model usage (Claude
	// Code adds the usage of its assistant messages).
	InputTokens  int64
	OutputTokens int64
	// Mtime is the session's last change, in milliseconds (the
	// transcript file's mtime in Claude Code).
	Mtime int64
}

// Meta is a session's metadata, cached in usage-data/session-meta
// (Claude Code's schema, in its order).
type Meta struct {
	SessionID               string         `json:"session_id"`
	ProjectPath             string         `json:"project_path"`
	StartTime               string         `json:"start_time"`
	DurationMinutes         int            `json:"duration_minutes"`
	UserMessageCount        int            `json:"user_message_count"`
	AssistantMessageCount   int            `json:"assistant_message_count"`
	ToolCounts              map[string]int `json:"tool_counts"`
	Languages               map[string]int `json:"languages"`
	GitCommits              int            `json:"git_commits"`
	GitPushes               int            `json:"git_pushes"`
	InputTokens             int64          `json:"input_tokens"`
	OutputTokens            int64          `json:"output_tokens"`
	FirstPrompt             string         `json:"first_prompt"`
	Summary                 string         `json:"summary,omitempty"`
	UserInterruptions       int            `json:"user_interruptions"`
	UserResponseTimes       []float64      `json:"user_response_times"`
	ToolErrors              int            `json:"tool_errors"`
	ToolErrorCategories     map[string]int `json:"tool_error_categories"`
	UsesTaskAgent           bool           `json:"uses_task_agent"`
	UsesMCP                 bool           `json:"uses_mcp"`
	UsesWebSearch           bool           `json:"uses_web_search"`
	UsesWebFetch            bool           `json:"uses_web_fetch"`
	LinesAdded              int            `json:"lines_added"`
	LinesRemoved            int            `json:"lines_removed"`
	FilesModified           int            `json:"files_modified"`
	MessageHours            []int          `json:"message_hours"`
	UserMessageTimestamps   []string       `json:"user_message_timestamps"`
	PermissionMode          string         `json:"permission_mode,omitempty"`
	BashWouldPromptCount    *int           `json:"bash_would_prompt_count,omitempty"`
	FileEditToolCount       int            `json:"file_edit_tool_count"`
	DestructiveCommandCount int            `json:"destructive_command_count"`
	TranscriptMtime         *int64         `json:"transcript_mtime,omitempty"`
}

// normalize fills the defaults of an older cached record (Claude Code's
// Ke).
func (m *Meta) normalize() {
	if m.ToolCounts == nil {
		m.ToolCounts = map[string]int{}
	}
	if m.Languages == nil {
		m.Languages = map[string]int{}
	}
	if m.ToolErrorCategories == nil {
		m.ToolErrorCategories = map[string]int{}
	}
	if m.UserResponseTimes == nil {
		m.UserResponseTimes = []float64{}
	}
	if m.MessageHours == nil {
		m.MessageHours = []int{}
	}
	if m.UserMessageTimestamps == nil {
		m.UserMessageTimestamps = []string{}
	}
}

// languages maps file extensions to languages (Claude Code's it).
var languages = map[string]string{
	".ts": "TypeScript", ".tsx": "TypeScript", ".js": "JavaScript", ".jsx": "JavaScript",
	".py": "Python", ".rb": "Ruby", ".go": "Go", ".rs": "Rust", ".java": "Java",
	".c": "C", ".h": "C", ".cpp": "C++", ".cc": "C++", ".cxx": "C++", ".hpp": "C++",
	".hh": "C++", ".hxx": "C++", ".ipp": "C++", ".md": "Markdown", ".json": "JSON",
	".yaml": "YAML", ".yml": "YAML", ".sh": "Shell", ".css": "CSS", ".html": "HTML",
}

// errorCategories classify tool errors (Claude Code's gt).
var errorCategories = []struct {
	needles []string
	name    string
}{
	{[]string{"exit code"}, "Command Failed"},
	{[]string{"rejected", "doesn't want"}, "User Rejected"},
	{[]string{"string to replace not found", "no changes"}, "Edit Failed"},
	{[]string{"modified since read"}, "File Changed"},
	{[]string{"exceeds maximum", "too large"}, "File Too Large"},
	{[]string{"file not found", "does not exist"}, "File Not Found"},
}

func errorCategory(content string) string {
	c := strings.ToLower(content)
	for _, e := range errorCategories {
		for _, n := range e.needles {
			if strings.Contains(c, n) {
				return e.name
			}
		}
	}
	return "Other"
}

// interruptedMarker is the text a user interruption leaves.
const interruptedMarker = "[Request interrupted by user"

// ReadOnlyCommand reports whether a Bash command runs without a
// permission prompt (Claude Code's offline estimate Ct); the caller sets
// it to sxh's read-only classifier.
var ReadOnlyCommand = func(string) bool { return false }

// destructive are Claude Code's destructive command patterns (HRe).
var destructive = []*regexp.Regexp{
	regexp.MustCompile(`\bgit\s+reset\s+--hard\b`),
	regexp.MustCompile(`\bgit\s+push\b[^;&|\n]*[ \t](--force|--force-with-lease|-f)\b`),
	nil, // git clean -f without -n/--dry-run: gitCleanForce
	regexp.MustCompile(`\bgit\s+checkout\s+(--\s+)?\.[ \t]*($|[;&|\n])`),
	regexp.MustCompile(`\bgit\s+restore\s+(--\s+)?\.[ \t]*($|[;&|\n])`),
	regexp.MustCompile(`\bgit\s+stash[ \t]+(drop|clear)\b`),
	regexp.MustCompile(`\bgit\s+branch\s+(-D[ \t]|--delete\s+--force|--force\s+--delete)\b`),
	regexp.MustCompile(`\bgit\s+(commit|push|merge)\b[^;&|\n]*--no-verify\b`),
	regexp.MustCompile(`\bgit\s+commit\b[^;&|\n]*--amend\b`),
	regexp.MustCompile(`(^|[;&|\n][ \t]*)rm\s+-[a-qs-zA-QS-Z]*[rR][a-zA-Z]*f|(^|[;&|\n][ \t]*)rm\s+-[a-eg-zA-Z]*f[a-zA-Z]*[rR]`),
	regexp.MustCompile(`(^|[;&|\n][ \t]*)rm\s+-[a-zA-Z]*[rR]`),
	regexp.MustCompile(`(^|[;&|\n][ \t]*)rm\s+-[a-zA-Z]*f`),
	regexp.MustCompile(`(?i)\b(DROP|TRUNCATE)\s+(TABLE|DATABASE|SCHEMA)\b`),
	regexp.MustCompile(`(?i)\bDELETE\s+FROM\s+\w+[ \t]*(;|"|'|\n|$)`),
	regexp.MustCompile(`\bkubectl\s+delete\b`),
	regexp.MustCompile(`\bterraform\s+destroy\b`),
}

var (
	gitClean       = regexp.MustCompile(`\bgit\s+clean\b([^;&|\n]*)`)
	gitCleanDryRun = regexp.MustCompile(`[ \t](?:-[a-zA-Z]*n|--dry-run)`)
	gitCleanF      = regexp.MustCompile(`-[a-zA-Z]*f`)
)

// gitCleanForce is `\bgit\s+clean\b(?![^;&|\n]*[ \t](?:-[a-zA-Z]*n|--dry-run))[^;&|\n]*-[a-zA-Z]*f`
// without the lookahead RE2 lacks.
func gitCleanForce(cmd string) bool {
	for _, m := range gitClean.FindAllStringSubmatch(cmd, -1) {
		rest := m[1]
		if gitCleanDryRun.MatchString(rest) {
			continue
		}
		if gitCleanF.MatchString(rest) {
			return true
		}
	}
	return false
}

// Destructive reports whether a shell command looks destructive.
func Destructive(cmd string) bool {
	if len(cmd) > 10000 {
		cmd = cmd[:10000]
	}
	for _, re := range destructive {
		if re == nil {
			if gitCleanForce(cmd) {
				return true
			}
			continue
		}
		if re.MatchString(cmd) {
			return true
		}
	}
	return false
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// lineDiff counts the lines added and removed from old to new (a line
// diff, as Claude Code's diffLines counts them).
func lineDiff(old, new string) (added, removed int) {
	a, b := strings.Split(old, "\n"), strings.Split(new, "\n")
	if len(a)*len(b) > 4_000_000 {
		// Too big for the table: Claude Code's multiset estimate (yt).
		count := map[string]int{}
		for _, l := range a {
			count[l]++
		}
		for _, l := range b {
			if count[l] > 0 {
				count[l]--
			} else {
				added++
			}
		}
		for _, c := range count {
			removed += max(c, 0)
		}
		return added, removed
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else {
				cur[j] = max(prev[j], cur[j-1])
			}
		}
		prev, cur = cur, prev
	}
	lcs := prev[len(b)]
	return len(b) - lcs, len(a) - lcs
}

// isoTime is JavaScript's toISOString.
func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func hasText(m Message) bool {
	for _, t := range m.Texts {
		if t != "" {
			return true
		}
	}
	return false
}

// ExtractMeta computes a session's metadata (Claude Code's Ae and vt).
func ExtractMeta(l *Log) Meta {
	m := Meta{
		SessionID: l.SessionID, ProjectPath: l.ProjectPath, StartTime: isoTime(l.Created),
		DurationMinutes: int(roundHalfUp(l.Modified.Sub(l.Created).Minutes())),
		ToolCounts:      map[string]int{}, Languages: map[string]int{}, ToolErrorCategories: map[string]int{},
		InputTokens: l.InputTokens, OutputTokens: l.OutputTokens,
		FirstPrompt: l.FirstPrompt, Summary: l.Summary, PermissionMode: l.PermissionMode,
		UserResponseTimes: []float64{}, MessageHours: []int{}, UserMessageTimestamps: []string{},
	}
	if m.SessionID == "" {
		m.SessionID = "unknown"
	}
	files := map[string]bool{}
	var lastAssistant time.Time
	wouldPrompt := 0
	for _, msg := range l.Messages {
		switch msg.Role {
		case "assistant":
			m.AssistantMessageCount++
			if !msg.Time.IsZero() {
				lastAssistant = msg.Time
			}
			for _, u := range msg.ToolUses {
				m.ToolCounts[u.Name]++
				switch {
				case u.Name == "Agent" || u.Name == "Task":
					m.UsesTaskAgent = true
				}
				if strings.HasPrefix(u.Name, "mcp__") {
					m.UsesMCP = true
				}
				if u.Name == "WebSearch" {
					m.UsesWebSearch = true
				}
				if u.Name == "WebFetch" {
					m.UsesWebFetch = true
				}
				in := u.Input
				if in == nil {
					continue
				}
				if p := str(in["file_path"]); p != "" {
					if lang := languages[strings.ToLower(filepath.Ext(p))]; lang != "" {
						m.Languages[lang]++
					}
					if u.Name == "Edit" || u.Name == "Write" {
						files[p] = true
					}
				}
				if u.Name == "Edit" || u.Name == "Write" || u.Name == "NotebookEdit" {
					m.FileEditToolCount++
				}
				if u.Name == "Edit" {
					a, r := lineDiff(str(in["old_string"]), str(in["new_string"]))
					m.LinesAdded += a
					m.LinesRemoved += r
				}
				if u.Name == "Write" {
					if c := str(in["content"]); c != "" {
						m.LinesAdded += strings.Count(c, "\n") + 1
					}
				}
				cmd := str(in["command"])
				if strings.Contains(cmd, "git commit") {
					m.GitCommits++
				}
				if strings.Contains(cmd, "git push") {
					m.GitPushes++
				}
				if u.Name == "Bash" && cmd != "" && !ReadOnlyCommand(cmd) {
					wouldPrompt++
					if Destructive(cmd) {
						m.DestructiveCommandCount++
					}
				}
			}
		case "user":
			if hasText(msg) {
				m.UserMessageCount++
				if !msg.Time.IsZero() {
					m.MessageHours = append(m.MessageHours, msg.Time.Local().Hour())
					m.UserMessageTimestamps = append(m.UserMessageTimestamps, isoTime(msg.Time))
					if !lastAssistant.IsZero() {
						if d := msg.Time.Sub(lastAssistant).Seconds(); d > 2 && d < 3600 {
							m.UserResponseTimes = append(m.UserResponseTimes, d)
						}
					}
				}
			}
			for _, r := range msg.ToolResults {
				if r.IsError {
					m.ToolErrors++
					m.ToolErrorCategories[errorCategory(r.Content)]++
				}
			}
			for _, t := range msg.Texts {
				if strings.Contains(t, interruptedMarker) {
					m.UserInterruptions++
					break
				}
			}
		}
	}
	m.FilesModified = len(files)
	m.BashWouldPromptCount = &wouldPrompt
	return m
}

// better reports whether a is a better record of a session than b
// (Claude Code's Fe).
func better(a Meta, b *Meta) bool {
	if b == nil {
		return true
	}
	if a.UserMessageCount != b.UserMessageCount {
		return a.UserMessageCount > b.UserMessageCount
	}
	return a.DurationMinutes > b.DurationMinutes
}

// roundHalfUp is JavaScript's Math.round.
func roundHalfUp(f float64) float64 {
	r := float64(int64(f))
	if f-r >= 0.5 {
		return r + 1
	}
	if f < 0 && r-f > 0.5 {
		return r - 1
	}
	return r
}

// sortedCounts sorts a count map by count, descending (ties by name).
func sortedCounts(m map[string]int) [][2]any {
	type kv struct {
		k string
		v int
	}
	var list []kv
	for k, v := range m {
		list = append(list, kv{k, v})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	out := make([][2]any, len(list))
	for i, e := range list {
		out[i] = [2]any{e.k, e.v}
	}
	return out
}
