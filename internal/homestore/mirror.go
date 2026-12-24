package homestore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	sxh "github.com/sxh-io/sxh"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/toolnames"
)

// The files of this file are the ones Claude Code keeps beside its
// transcripts for data that sxh has in its database: the timeline of a
// job, the scheduled tasks, the statistics cache, the per-session
// figures, the members of a team, pasted images, the MCP servers that
// wait for a sign-in, and the cache directory. They are written from the
// database, in Claude Code's places and shapes (owner decision,
// 2026-12-07); the database stays the source of truth and nothing in
// sxh reads them back.

// Names under the home directory (Claude Code's).
const (
	scheduledTasksFile = "scheduled_tasks.json"
	statsCacheFile     = "stats-cache.json"
	mcpNeedsAuthFile   = "mcp-needs-auth-cache.json"
	usageDataDir       = "usage-data"
	sessionMetaDir     = "session-meta"
	facetsDir          = "facets"
	teamsDir           = "teams"
	ideDir             = "ide"
	changelogFile      = "changelog.md"
	modelCatalogDir    = "model-catalog"
	timelineFile       = "timeline.jsonl"
)

// writeIfChanged writes a private file atomically unless it already has
// that content.
func writeIfChanged(path string, b []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return nil
	}
	return sxhhome.WriteFileAtomic(path, b, 0o600)
}

func ms(unixNano int64) int64 { return unixNano / int64(time.Millisecond) }

// ---- ide/, cache/ ----

// ensureStatic creates what Claude Code has from its first start:
//
//   - ide/: the lock files of connected editors. Editor extensions write
//     them and /ide reads them (internal/ide, which also reads Claude
//     Code's folder); sxh writes none itself.
//   - cache/changelog.md: Claude Code downloads its changelog there for
//     the release notes. sxh's changelog is built into the binary, so
//     the file is that text.
//   - cache/model-catalog/: Claude Code's copy of the model catalog its
//     service publishes. sxh asks each provider for its models and keeps
//     the answers in its data directory (<data_dir>/cache/models,
//     usage.ModelCachePath); the directory exists and stays empty.
//   - usage-data/facets/: the analysis `/insights` asks a model for
//     (internal/insights writes it); made here so it exists before the
//     first run.
func (m *Module) ensureStatic() {
	for _, dir := range []string{
		m.layout.Join(ideDir),
		m.layout.Join(sxhhome.CacheDir, modelCatalogDir),
		m.layout.Join(usageDataDir, facetsDir),
		m.layout.Join(usageDataDir, sessionMetaDir),
		m.layout.Join(sxhhome.ImageCacheDir),
		m.layout.Join(teamsDir),
	} {
		_ = os.MkdirAll(dir, 0o700)
	}
	if sxh.Changelog != "" {
		if err := writeIfChanged(m.layout.Join(sxhhome.CacheDir, changelogFile), []byte(sxh.Changelog)); err != nil {
			m.log.Warn("homestore: changelog cache", "err", err)
		}
	}
}

// ---- jobs/<short>/timeline.jsonl ----

// timelineRow is one line of a job's timeline, as Claude Code writes it.
type timelineRow struct {
	At     string `json:"at"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Text   string `json:"text"`
}

// appendTimeline adds a line to jobs/<short>/timeline.jsonl when the
// state of the job changed. text is what the session last said when a
// turn ended ("" otherwise). Called with m.mu held.
func (m *Module) appendTimeline(short string, prev, cur jobState, text string) {
	if prev.State == cur.State && prev.Detail == cur.Detail {
		return
	}
	b, err := json.Marshal(timelineRow{At: m.now().UTC().Format(timeLayout), State: cur.State, Detail: cur.Detail, Text: text})
	if err != nil {
		return
	}
	if err := appendFile(filepath.Join(m.layout.Job(short), timelineFile), append(b, '\n')); err != nil {
		m.log.Warn("homestore: job timeline", "job", short, "err", err)
	}
}

// lastAnswer is the session's newest assistant text.
func (m *Module) lastAnswer(ctx context.Context, sessionID string) string {
	var raw string
	if m.db.QueryRowContext(ctx, `SELECT content FROM conversation_items WHERE session_id=? AND type=? AND rewound_at IS NULL ORDER BY seq DESC LIMIT 1`,
		sessionID, string(conversation.AssistantMessage)).Scan(&raw) != nil {
		return ""
	}
	var c struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal([]byte(raw), &c)
	return clip(c.Text, 2000)
}

// ---- scheduled_tasks.json ----

// scheduledTask is a task of scheduled_tasks.json, with Claude Code's
// keys. IntervalMs is sxh's: a schedule may repeat by interval instead
// of a cron expression (cron is "" then).
type scheduledTask struct {
	ID                 string `json:"id"`
	Cron               string `json:"cron"`
	Prompt             string `json:"prompt"`
	CreatedAt          int64  `json:"createdAt"`
	LastFiredAt        int64  `json:"lastFiredAt,omitempty"`
	Recurring          bool   `json:"recurring,omitempty"`
	CreatedBySessionID string `json:"createdBySessionId,omitempty"`
	CreatedByPid       int    `json:"createdByPid,omitempty"`
	CreatedInProject   string `json:"createdInProject,omitempty"`
	IntervalMs         int64  `json:"intervalMs,omitempty"`
	NextRunAt          int64  `json:"nextRunAt,omitempty"`
}

// writeScheduledTasks rewrites scheduled_tasks.json with the live
// schedules of every session. Claude Code keeps there the scheduled
// prompts that outlive a session; every sxh schedule is durable (it is a
// row of the database), so all live ones are listed.
func (m *Module) writeScheduledTasks(ctx context.Context) {
	rows, err := m.db.QueryContext(ctx, `SELECT x.id, x.cron, x.prompt, x.created_at, COALESCE(x.last_run_at,0), x.kind,
		x.session_id, x.interval_ms, COALESCE(x.next_run_at,0), COALESCE(s.workspace_path,'')
		FROM schedules x LEFT JOIN sessions s ON s.id = x.session_id
		WHERE x.ended_at IS NULL ORDER BY x.created_at, x.id`)
	if err != nil {
		return
	}
	tasks := []scheduledTask{}
	for rows.Next() {
		var t scheduledTask
		var created, last, next int64
		var kind string
		if rows.Scan(&t.ID, &t.Cron, &t.Prompt, &created, &last, &kind, &t.CreatedBySessionID, &t.IntervalMs, &next, &t.CreatedInProject) != nil {
			continue
		}
		t.CreatedAt, t.LastFiredAt, t.NextRunAt = ms(created), ms(last), ms(next)
		t.Recurring = kind == "recurring"
		t.CreatedByPid = os.Getpid()
		tasks = append(tasks, t)
	}
	_ = rows.Close()
	b, _ := json.MarshalIndent(map[string]any{"tasks": tasks}, "", "  ")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := writeIfChanged(m.layout.Join(scheduledTasksFile), append(b, '\n')); err != nil {
		m.log.Warn("homestore: scheduled tasks", "err", err)
	}
}

// ---- mcp-needs-auth-cache.json ----

// mcpAuthStates is what the extensions module tells about the MCP
// servers of a workspace.
type mcpAuthStates interface {
	MCPAuthStates(workspace string) (needsAuth, others []string)
}

// writeMCPNeedsAuth keeps mcp-needs-auth-cache.json: the MCP servers
// that answered 401 and wait for a sign-in, by name, with the time it
// was first seen ({"<server>": {"timestamp": <ms>}}, Claude Code's
// shape). The servers of the session's workspace are brought up to
// date; entries of other workspaces stay.
func (m *Module) writeMCPNeedsAuth(workspace string) {
	src, ok := m.app.Module("extensions").(mcpAuthStates)
	if !ok || workspace == "" {
		return
	}
	needs, others := src.MCPAuthStates(workspace)
	m.mu.Lock()
	defer m.mu.Unlock()
	path := m.layout.Join(mcpNeedsAuthFile)
	old, err := os.ReadFile(path)
	if err != nil && len(needs) == 0 {
		return // nothing to record and no file to correct
	}
	if err := writeIfChanged(path, mergeNeedsAuth(old, needs, others, m.now().UnixMilli())); err != nil {
		m.log.Warn("homestore: mcp needs-auth cache", "err", err)
	}
}

// mergeNeedsAuth returns the cache file with the servers of needs added
// (a server already listed keeps the time it was first seen) and the
// servers of others removed. Entries of servers named in neither stay:
// they belong to another workspace.
func mergeNeedsAuth(old []byte, needs, others []string, nowMs int64) []byte {
	cache := map[string]map[string]any{}
	_ = json.Unmarshal(old, &cache)
	for _, name := range others {
		delete(cache, name)
	}
	for _, name := range needs {
		if _, ok := cache[name]; !ok {
			cache[name] = map[string]any{"timestamp": nowMs}
		}
	}
	b, _ := json.Marshal(cache)
	return b
}

// ---- teams/<team>/config.json ----

type teamMember struct {
	AgentID   string `json:"agentId"`
	Name      string `json:"name"`
	AgentType string `json:"agentType,omitempty"`
	Model     string `json:"model,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	JoinedAt  int64  `json:"joinedAt"`
	CWD       string `json:"cwd"`
	SessionID string `json:"sessionId,omitempty"`
	IsActive  bool   `json:"isActive"`
	// BackendType is how the member runs: always in the daemon's process.
	BackendType string `json:"backendType,omitempty"`
}

type teamConfig struct {
	Name          string       `json:"name"`
	Description   string       `json:"description,omitempty"`
	CreatedAt     int64        `json:"createdAt"`
	LeadAgentID   string       `json:"leadAgentId"`
	LeadSessionID string       `json:"leadSessionId"`
	Members       []teamMember `json:"members"`
}

// teamName is Claude Code's name for the team of a session: "session-"
// and the first eight characters of the session's id.
func teamName(sessionID string) string {
	id := strings.ReplaceAll(sessionID, "-", "")
	if len(id) > 8 {
		id = id[:8]
	}
	return "session-" + id
}

// teamLead is the member name of the session that leads its team.
const teamLead = "team-lead"

// writeTeam keeps teams/session-<id8>/config.json for a session that
// started subagents: the lead and one member per subagent, as Claude
// Code lists the members of an agent team. The file goes with the
// session.
func (m *Module) writeTeam(ctx context.Context, leadID string) {
	lead, err := m.app.SessionGet(ctx, leadID)
	if err != nil {
		return
	}
	name := teamName(leadID)
	cfg := teamConfig{
		Name: name, Description: lead.Name, CreatedAt: lead.CreatedAt.UnixMilli(),
		LeadAgentID: teamLead + "@" + name, LeadSessionID: leadID,
		Members: []teamMember{{
			AgentID: teamLead + "@" + name, Name: teamLead, AgentType: teamLead, JoinedAt: lead.CreatedAt.UnixMilli(),
			CWD: lead.WorkspacePath, SessionID: leadID, IsActive: lead.Status == session.Active, BackendType: "in-process",
		}},
	}
	rows, err := m.db.QueryContext(ctx, `SELECT r.child_session_id, r.description, r.subagent_type, r.model, r.status, r.started_at,
		COALESCE(s.workspace_path,'') FROM subagent_runs r LEFT JOIN sessions s ON s.id = r.child_session_id
		WHERE r.parent_session_id=? ORDER BY r.started_at, r.child_session_id`, leadID)
	if err != nil {
		return
	}
	for rows.Next() {
		var child, desc, typ, model, status, cwd string
		var started int64
		if rows.Scan(&child, &desc, &typ, &model, &status, &started, &cwd) != nil {
			continue
		}
		if typ == "" {
			typ = "general-purpose"
		}
		cfg.Members = append(cfg.Members, teamMember{
			AgentID: "agent-" + child + "@" + name, Name: "agent-" + shortOf(child), AgentType: typ, Model: model,
			Prompt: clip(desc, 200), JoinedAt: ms(started), CWD: cwd, SessionID: child, IsActive: status == "running",
			BackendType: "in-process",
		})
	}
	_ = rows.Close()
	if len(cfg.Members) == 1 {
		return // no subagent: no team
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := writeIfChanged(m.layout.Join(teamsDir, name, "config.json"), append(b, '\n')); err != nil {
		m.log.Warn("homestore: team", "session", leadID, "err", err)
	}
}

// ---- image-cache/<session>/ ----

var imageExt = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp",
}

// linkImages gives every image stored for the session a file
// image-cache/<session>/<n>.<ext> (n counts the session's images from
// 1, as Claude Code numbers pasted images): a hard link to the
// artifact's blob, or a copy where linking is not possible. The images
// are those stored as artifacts of the session (an image pasted into
// the prompt is one once its turn is submitted); a session without one
// has no directory.
func (m *Module) linkImages(ctx context.Context, sessionID string) {
	if m.artifactsDir == "" {
		return
	}
	rows, err := m.db.QueryContext(ctx, `SELECT sha256, content_type FROM artifacts
		WHERE session_id=? AND content_type LIKE 'image/%' ORDER BY created_at, id`, sessionID)
	if err != nil {
		return
	}
	type img struct{ sha, typ string }
	var imgs []img
	for rows.Next() {
		var i img
		if rows.Scan(&i.sha, &i.typ) == nil && len(i.sha) > 2 {
			imgs = append(imgs, i)
		}
	}
	_ = rows.Close()
	if len(imgs) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dir := m.layout.Join(sxhhome.ImageCacheDir, sessionID)
	for n, i := range imgs {
		ext := imageExt[strings.ToLower(strings.TrimSpace(strings.SplitN(i.typ, ";", 2)[0]))]
		if ext == "" {
			ext = ".img"
		}
		dst := filepath.Join(dir, fmt.Sprintf("%d%s", n+1, ext))
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return
		}
		if err := linkOrCopy(filepath.Join(m.artifactsDir, i.sha[:2], i.sha), dst); err != nil {
			m.log.Warn("homestore: image cache", "session", sessionID, "err", err)
		}
	}
}

// ---- usage-data/session-meta/<session>.json ----

// sessionMeta is Claude Code's per-session record of usage-data/: the
// figures `/insights` reads. sxh fills the ones its database has.
type sessionMeta struct {
	SessionID             string         `json:"session_id"`
	ProjectPath           string         `json:"project_path"`
	StartTime             string         `json:"start_time"`
	DurationMinutes       int            `json:"duration_minutes"`
	UserMessageCount      int            `json:"user_message_count"`
	AssistantMessageCount int            `json:"assistant_message_count"`
	ToolCounts            map[string]int `json:"tool_counts"`
	Languages             map[string]int `json:"languages"`
	GitCommits            int            `json:"git_commits"`
	GitPushes             int            `json:"git_pushes"`
	InputTokens           int64          `json:"input_tokens"`
	OutputTokens          int64          `json:"output_tokens"`
	FirstPrompt           string         `json:"first_prompt"`
	UserInterruptions     int            `json:"user_interruptions"`
	ToolErrors            int            `json:"tool_errors"`
	UsesTaskAgent         bool           `json:"uses_task_agent"`
	UsesMCP               bool           `json:"uses_mcp"`
	UsesWebSearch         bool           `json:"uses_web_search"`
	UsesWebFetch          bool           `json:"uses_web_fetch"`
	LinesAdded            int            `json:"lines_added"`
	LinesRemoved          int            `json:"lines_removed"`
	FilesModified         int            `json:"files_modified"`
	MessageHours          []int          `json:"message_hours"`
	UserMessageTimestamps []string       `json:"user_message_timestamps"`
	PermissionMode        string         `json:"permission_mode,omitempty"`
}

// languageOf names the language of a file by its extension, as Claude
// Code's figures do.
var languageOf = map[string]string{
	".go": "Go", ".py": "Python", ".js": "JavaScript", ".jsx": "JavaScript", ".ts": "TypeScript", ".tsx": "TypeScript",
	".rs": "Rust", ".java": "Java", ".rb": "Ruby", ".c": "C", ".h": "C", ".cc": "C++", ".cpp": "C++", ".hpp": "C++",
	".cs": "C#", ".swift": "Swift", ".kt": "Kotlin", ".php": "PHP", ".sh": "Shell", ".bash": "Shell", ".zsh": "Shell",
	".md": "Markdown", ".json": "JSON", ".yaml": "YAML", ".yml": "YAML", ".toml": "TOML", ".html": "HTML", ".css": "CSS",
	".sql": "SQL",
}

// writeSessionMeta rewrites usage-data/session-meta/<session>.json.
func (m *Module) writeSessionMeta(ctx context.Context, sess *session.Session) {
	meta := sessionMeta{
		SessionID: sess.ID, ProjectPath: sess.WorkspacePath, StartTime: sess.CreatedAt.UTC().Format(timeLayout),
		ToolCounts: map[string]int{}, Languages: map[string]int{}, MessageHours: []int{}, UserMessageTimestamps: []string{},
	}
	rows, err := m.db.QueryContext(ctx, `SELECT type, content, created_at FROM conversation_items
		WHERE session_id=? AND rewound_at IS NULL ORDER BY seq`, sess.ID)
	if err != nil {
		return
	}
	var first, last int64
	for rows.Next() {
		var typ, raw string
		var at int64
		if rows.Scan(&typ, &raw, &at) != nil {
			continue
		}
		if first == 0 {
			first = at
		}
		last = at
		var c struct {
			Text      string          `json:"text"`
			Name      string          `json:"name"`
			IsError   bool            `json:"is_error"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		c.Name = toolnames.Current(c.Name)
		switch conversation.ItemType(typ) {
		case conversation.UserMessage:
			meta.UserMessageCount++
			if meta.FirstPrompt == "" {
				meta.FirstPrompt = clip(c.Text, 200)
			}
			t := time.Unix(0, at)
			meta.MessageHours = append(meta.MessageHours, t.Local().Hour())
			meta.UserMessageTimestamps = append(meta.UserMessageTimestamps, t.UTC().Format(timeLayout))
		case conversation.AssistantMessage:
			meta.AssistantMessageCount++
		case conversation.ToolCall:
			meta.ToolCounts[c.Name]++
			switch {
			case c.Name == "Agent":
				meta.UsesTaskAgent = true
			case strings.HasPrefix(c.Name, "mcp__"):
				meta.UsesMCP = true
			case c.Name == "WebSearch":
				meta.UsesWebSearch = true
			case c.Name == "WebFetch":
				meta.UsesWebFetch = true
			case c.Name == "Bash":
				// Claude Code counts the git commits and pushes its
				// Bash calls ran.
				var a struct {
					Command string `json:"command"`
				}
				_ = json.Unmarshal(c.Arguments, &a)
				if gitCommitRE.MatchString(a.Command) {
					meta.GitCommits++
				}
				if gitPushRE.MatchString(a.Command) {
					meta.GitPushes++
				}
			}
		case conversation.ToolResult:
			if c.IsError {
				meta.ToolErrors++
			}
		}
	}
	_ = rows.Close()
	if last > first {
		meta.DurationMinutes = int(time.Duration(last-first) / time.Minute)
	}
	_ = m.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0) FROM usage_records WHERE session_id=?`,
		sess.ID).Scan(&meta.InputTokens, &meta.OutputTokens)
	_ = m.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(added),0), COALESCE(SUM(removed),0) FROM usage_line_changes WHERE session_id=?`,
		sess.ID).Scan(&meta.LinesAdded, &meta.LinesRemoved)
	_ = m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM turns WHERE session_id=? AND status IN ('cancelled','interrupted')`,
		sess.ID).Scan(&meta.UserInterruptions)
	if files, err := m.db.QueryContext(ctx, `SELECT DISTINCT path FROM file_snapshots WHERE session_id=?`, sess.ID); err == nil {
		for files.Next() {
			var p string
			if files.Scan(&p) != nil {
				continue
			}
			meta.FilesModified++
			if lang := languageOf[strings.ToLower(filepath.Ext(p))]; lang != "" {
				meta.Languages[lang]++
			}
		}
		_ = files.Close()
	}
	if mode, _, err := m.app.PermissionMode(ctx, sess.ID); err == nil {
		meta.PermissionMode = string(mode)
	}
	b, _ := json.MarshalIndent(meta, "", "  ")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := writeIfChanged(m.layout.Join(usageDataDir, sessionMetaDir, sess.ID+".json"), append(b, '\n')); err != nil {
		m.log.Warn("homestore: session meta", "session", sess.ID, "err", err)
	}
}

// ---- stats-cache.json ----

// statsCacheVersion is the version of the file's shape in Claude Code
// 2.1.337.
const statsCacheVersion = 5

type statsDay struct {
	Date          string `json:"date"`
	MessageCount  int    `json:"messageCount"`
	SessionCount  int    `json:"sessionCount"`
	ToolCallCount int    `json:"toolCallCount"`
}

type statsDayTokens struct {
	Date          string           `json:"date"`
	TokensByModel map[string]int64 `json:"tokensByModel"`
}

type statsModel struct {
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	WebSearchRequests        int64   `json:"webSearchRequests"`
	CostUSD                  float64 `json:"costUSD"`
	ContextWindow            int64   `json:"contextWindow"`
	MaxOutputTokens          int64   `json:"maxOutputTokens"`
}

type statsSession struct {
	SessionID    string `json:"sessionId"`
	Duration     int64  `json:"duration"` // milliseconds
	MessageCount int    `json:"messageCount"`
	Timestamp    string `json:"timestamp"`
}

type statsCache struct {
	Version                 int                   `json:"version"`
	LastComputedDate        *string               `json:"lastComputedDate"`
	DailyActivity           []statsDay            `json:"dailyActivity"`
	DailyModelTokens        []statsDayTokens      `json:"dailyModelTokens"`
	DailyModelTokensVersion int                   `json:"dailyModelTokensVersion"`
	ModelUsage              map[string]statsModel `json:"modelUsage"`
	TotalSessions           int                   `json:"totalSessions"`
	TotalMessages           int                   `json:"totalMessages"`
	LongestSession          *statsSession         `json:"longestSession"`
	FirstSessionDate        *string               `json:"firstSessionDate"`
	HourCounts              map[string]int        `json:"hourCounts"`
}

// writeStatsCache rewrites stats-cache.json from the database. As in
// Claude Code the cache holds whole days only: everything before today
// (local time), with lastComputedDate the day before today. Subagent
// sessions are counted with the session they worked for, as Claude Code
// counts sidechains with their transcript.
func (m *Module) writeStatsCache(ctx context.Context) {
	now := m.now().Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	cut := today.UnixNano()
	day := func(unixNano int64) string { return time.Unix(0, unixNano).Local().Format("2006-01-02") }
	st := statsCache{
		Version: statsCacheVersion, DailyActivity: []statsDay{}, DailyModelTokens: []statsDayTokens{},
		DailyModelTokensVersion: statsCacheVersion, ModelUsage: map[string]statsModel{}, HourCounts: map[string]int{},
	}

	days := map[string]*statsDay{}
	daySessions := map[string]map[string]bool{}
	type span struct {
		first, last int64
		messages    int
	}
	spans := map[string]*span{}
	rows, err := m.db.QueryContext(ctx, `SELECT c.session_id, c.type, c.created_at FROM conversation_items c
		JOIN sessions s ON s.id = c.session_id
		WHERE c.created_at < ? AND c.rewound_at IS NULL AND s.kind <> ? AND c.type IN (?,?,?)`,
		cut, string(session.KindSubagent), string(conversation.UserMessage), string(conversation.AssistantMessage), string(conversation.ToolCall))
	if err != nil {
		return
	}
	for rows.Next() {
		var sid, typ string
		var at int64
		if rows.Scan(&sid, &typ, &at) != nil {
			continue
		}
		d := day(at)
		if days[d] == nil {
			days[d] = &statsDay{Date: d}
			daySessions[d] = map[string]bool{}
		}
		daySessions[d][sid] = true
		sp := spans[sid]
		if sp == nil {
			sp = &span{first: at}
			spans[sid] = sp
		}
		if at < sp.first {
			sp.first = at
		}
		if at > sp.last {
			sp.last = at
		}
		if typ == string(conversation.ToolCall) {
			days[d].ToolCallCount++
			continue
		}
		days[d].MessageCount++
		sp.messages++
		st.TotalMessages++
	}
	_ = rows.Close()
	for d, v := range days {
		v.SessionCount = len(daySessions[d])
		st.DailyActivity = append(st.DailyActivity, *v)
	}
	sort.Slice(st.DailyActivity, func(i, j int) bool { return st.DailyActivity[i].Date < st.DailyActivity[j].Date })

	st.TotalSessions = len(spans)
	ids := make([]string, 0, len(spans))
	for id := range spans {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		sp := spans[id]
		start := time.Unix(0, sp.first)
		st.HourCounts[fmt.Sprint(start.Local().Hour())]++
		ts := start.UTC().Format(timeLayout)
		if st.FirstSessionDate == nil || ts < *st.FirstSessionDate {
			v := ts
			st.FirstSessionDate = &v
		}
		if dur := ms(sp.last - sp.first); st.LongestSession == nil || dur > st.LongestSession.Duration {
			st.LongestSession = &statsSession{SessionID: id, Duration: dur, MessageCount: sp.messages, Timestamp: ts}
		}
	}

	tokens := map[string]map[string]int64{}
	usage, err := m.db.QueryContext(ctx, `SELECT model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_micro_usd, created_at
		FROM usage_records WHERE created_at < ?`, cut)
	if err != nil {
		return
	}
	for usage.Next() {
		var model string
		var in, out, read, write, cost, at int64
		if usage.Scan(&model, &in, &out, &read, &write, &cost, &at) != nil {
			continue
		}
		mu := st.ModelUsage[model]
		mu.InputTokens += in
		mu.OutputTokens += out
		mu.CacheReadInputTokens += read
		mu.CacheCreationInputTokens += write
		mu.CostUSD += float64(cost) / 1e6
		st.ModelUsage[model] = mu
		d := day(at)
		if tokens[d] == nil {
			tokens[d] = map[string]int64{}
		}
		tokens[d][model] += in + out
	}
	_ = usage.Close()
	for d, by := range tokens {
		st.DailyModelTokens = append(st.DailyModelTokens, statsDayTokens{Date: d, TokensByModel: by})
	}
	sort.Slice(st.DailyModelTokens, func(i, j int) bool { return st.DailyModelTokens[i].Date < st.DailyModelTokens[j].Date })

	if len(st.DailyActivity) > 0 || len(st.DailyModelTokens) > 0 {
		y := today.AddDate(0, 0, -1).Format("2006-01-02")
		st.LastComputedDate = &y
	}
	b, _ := json.Marshal(st)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := writeIfChanged(m.layout.Join(statsCacheFile), b); err != nil {
		m.log.Warn("homestore: stats cache", "err", err)
	}
}

// ---- when ----

// mirrorSession brings the session-bound files of this file up to date
// after a turn or the session ended.
func (m *Module) mirrorSession(ctx context.Context, sessionID string) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return
	}
	m.linkImages(ctx, sessionID)
	m.writeMCPNeedsAuth(sess.WorkspacePath)
	if sess.Kind == session.KindSubagent {
		if sess.ParentSessionID != "" {
			m.writeTeam(ctx, sess.ParentSessionID)
		}
		return
	}
	if sess.Metadata[session.MetaHubHolder] == "1" {
		return
	}
	m.writeSessionMeta(ctx, sess)
}

// removeMirrors removes the files of this file kept for a session.
func (m *Module) removeMirrors(sessionID string) {
	_ = os.RemoveAll(m.layout.Join(sxhhome.ImageCacheDir, sessionID))
	_ = os.RemoveAll(m.layout.Join(teamsDir, teamName(sessionID)))
	_ = os.Remove(m.layout.Join(usageDataDir, sessionMetaDir, sessionID+".json"))
	_ = os.Remove(m.layout.Join(usageDataDir, facetsDir, sessionID+".json"))
}

// gitCommitRE and gitPushRE find a git commit or push in a shell
// command (session meta git_commits, git_pushes).
var (
	gitCommitRE = regexp.MustCompile(`(^|[;&|(\s])git\s+(-[^\s]+\s+)*commit\b`)
	gitPushRE   = regexp.MustCompile(`(^|[;&|(\s])git\s+(-[^\s]+\s+)*push\b`)
)
