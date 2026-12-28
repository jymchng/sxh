package homestore

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Features are the capability strings advertised in
// runtime.capabilities.features.
var Features = []string{"home_store", "session_transcript_file", "retention", "transcript_request_records"}

func init() {
	server.RegisterRoutes("storage", routes)
	server.RegisterFeatures(Features...)
}

// Status is the result of storage.status.
type Status struct {
	// Dir is the directory (~/.sxh); GlobalFile the state file
	// (~/.sxh.json).
	Dir        string `json:"dir"`
	GlobalFile string `json:"global_file"`
	// Paths names the entries of the directory the daemon writes.
	Paths map[string]string `json:"paths"`
	// Retention is the cleanupPeriodDays setting.
	Retention Retention `json:"retention"`
	// Session is set when the request named a session.
	Session *SessionFiles `json:"session,omitempty"`
}

// Retention describes the retention sweep.
type Retention struct {
	// PeriodDays is the cleanupPeriodDays that applies (the default, 30,
	// when it is not set); 0 while the sweep is paused.
	PeriodDays int `json:"period_days"`
	// Configured reports whether cleanupPeriodDays is set.
	Configured bool `json:"configured"`
	// DefaultDays is the period used when the setting is not set.
	DefaultDays int `json:"default_days"`
	// Paused says why the sweep does not run ("" when it does).
	Paused string `json:"paused,omitempty"`
	// LastCleanup is when the sweep last ran (RFC 3339; "" when never).
	LastCleanup string `json:"last_cleanup"`
}

// SessionFiles names the files the daemon keeps for one session.
// Exists tells which of them are on disk.
type SessionFiles struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	Project        string          `json:"project"`
	ItemSeq        int64           `json:"item_seq"`
	SessionDir     string          `json:"session_dir"`
	Todos          string          `json:"todos"`
	Tasks          string          `json:"tasks"`
	Plan           string          `json:"plan"`
	FileHistory    string          `json:"file_history"`
	SessionEnv     string          `json:"session_env"`
	JobState       string          `json:"job_state"`
	Exists         map[string]bool `json:"exists"`
	// TranscriptHealth is set while the transcript cannot be written.
	TranscriptHealth *TranscriptHealth `json:"transcript_health,omitempty"`
}

// StatusFor builds the storage.status result.
func (m *Module) StatusFor(ctx context.Context, sessionID string) (Status, error) {
	l := m.layout
	st := Status{Dir: l.Root, GlobalFile: l.GlobalFile(), Paths: map[string]string{
		"projects":        l.Projects(),
		"history":         l.History(),
		"paste_cache":     l.PasteCache(),
		"todos":           l.Join(sxhhome.TodosDir),
		"tasks":           l.Join(sxhhome.TasksDir),
		"plans":           l.Join(sxhhome.PlansDir),
		"file_history":    l.Join(sxhhome.FileHistoryDir),
		"shell_snapshots": l.ShellSnapshots(),
		"session_env":     l.Join(sxhhome.SessionEnvDir),
		"sessions":        l.Join(sxhhome.SessionsDir),
		"jobs":            l.Join(sxhhome.JobsDir),
		"backups":         l.Backups(),
		"debug":           l.Debug(),
		"last_cleanup":    l.LastCleanup(),
		"scheduled_tasks": l.Join(scheduledTasksFile),
		"stats_cache":     l.Join(statsCacheFile),
		"usage_data":      l.Join(usageDataDir),
		"teams":           l.Join(teamsDir),
		"image_cache":     l.Join(sxhhome.ImageCacheDir),
		"mcp_needs_auth":  l.Join(mcpNeedsAuthFile),
		"ide":             l.Join(ideDir),
		"cache":           l.Join(sxhhome.CacheDir),
	}}
	days, set, paused := m.RetentionDays(ctx)
	st.Retention = Retention{PeriodDays: days, Configured: set, DefaultDays: DefaultCleanupPeriodDays, Paused: paused}
	if t := m.LastCleanup(); !t.IsZero() {
		st.Retention.LastCleanup = t.UTC().Format(time.RFC3339)
	}
	if sessionID == "" {
		return st, nil
	}
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return st, err
	}
	m.syncSession(ctx, sessionID, nil)
	ts, err := m.loadState(ctx, sessionID)
	if err != nil {
		return st, err
	}
	if !ts.known {
		ts.path, ts.project = m.place(ctx, sess)
	}
	f := &SessionFiles{
		SessionID: sessionID, TranscriptPath: ts.path, Project: ts.project, ItemSeq: ts.seq,
		SessionDir: filepath.Join(filepath.Dir(ts.path), sessionID),
		Todos:      l.Todos(sessionID), Tasks: l.Tasks(sessionID), Plan: l.Plan(sessionID),
		FileHistory: l.FileHistory(sessionID), SessionEnv: l.SessionEnv(sessionID),
		TranscriptHealth: m.transcriptHealth(sessionID),
		JobState:         filepath.Join(l.Job(runtimedir.SessionShort(sessionID)), "state.json"),
	}
	f.Exists = map[string]bool{}
	for k, p := range map[string]string{"transcript_path": f.TranscriptPath, "session_dir": f.SessionDir, "todos": f.Todos,
		"tasks": f.Tasks, "plan": f.Plan, "file_history": f.FileHistory, "session_env": f.SessionEnv, "job_state": f.JobState} {
		_, err := os.Stat(p)
		f.Exists[k] = err == nil
	}
	st.Session = f
	return st, nil
}

// TranscriptPath returns the transcript file of a session, bringing it
// up to date first ("" when the session is unknown). Hooks receive it as
// transcript_path.
func (m *Module) TranscriptPath(ctx context.Context, sessionID string) string {
	if m == nil || !m.layout.Valid() || sessionID == "" {
		return ""
	}
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	m.syncSession(ctx, sessionID, nil)
	if ts, err := m.loadState(ctx, sessionID); err == nil && ts.known {
		return ts.path
	}
	path, _ := m.place(ctx, sess)
	return path
}

// TranscriptSize returns the size of a session's transcript file as it
// is on disk (false when it has none yet). It does not bring the file up
// to date: session.list {facts} asks for many sessions at once.
func (m *Module) TranscriptSize(ctx context.Context, sessionID string) (int64, bool) {
	if m == nil || !m.layout.Valid() || sessionID == "" {
		return 0, false
	}
	ts, err := m.loadState(ctx, sessionID)
	if err != nil || !ts.known || ts.path == "" {
		return 0, false
	}
	fi, err := os.Stat(ts.path)
	if err != nil {
		return 0, false
	}
	return fi.Size(), true
}

// TranscriptBranch returns the git branch of the last row of a
// session's transcript file that names one (its `gitBranch`), as Claude
// Code's /resume picker reads it for its rows (2.1.358, live: `1 minute
// ago · main · 157.9KB`). "" when the session has no transcript or was
// outside a repository. Like TranscriptSize it reads the file as it is.
func (m *Module) TranscriptBranch(ctx context.Context, sessionID string) string {
	if m == nil || !m.layout.Valid() || sessionID == "" {
		return ""
	}
	ts, err := m.loadState(ctx, sessionID)
	if err != nil || !ts.known || ts.path == "" {
		return ""
	}
	f, err := os.Open(ts.path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	// The last rows: every row of a session in a repository names the
	// branch, so the end of the file is enough.
	const tail = 64 << 10
	off := max(fi.Size()-tail, 0)
	buf := make([]byte, fi.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return ""
	}
	const key = `"gitBranch":"`
	i := bytes.LastIndex(buf, []byte(key))
	if i < 0 {
		return ""
	}
	rest := buf[i+len(key)-1:]
	var branch string
	if json.NewDecoder(bytes.NewReader(rest)).Decode(&branch) != nil {
		return ""
	}
	return branch
}

func shortOf(sessionID string) string { return runtimedir.SessionShort(sessionID) }

func routes(s *server.Server) []server.RouteSpec {
	mod := func() (*Module, *jsonrpc.Error) {
		m := FromServices(s.App())
		if m == nil || !m.layout.Valid() {
			return nil, jsonrpc.Unavailable("the home store is not loaded")
		}
		return m, nil
	}
	return []server.RouteSpec{
		{Method: methods.StorageStatus, Role: attachment.Observer, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if e := server.DecodeParams(params, &p); e != nil {
				return nil, e
			}
			m, e := mod()
			if e != nil {
				return nil, e
			}
			st, err := m.StatusFor(ctx, p.SessionID)
			if err != nil {
				return nil, server.MapError(err)
			}
			return st, nil
		}},
		{Method: methods.StorageCleanup, Transport: attachment.Admin, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct{}
			if e := server.DecodeParams(params, &p); e != nil {
				return nil, e
			}
			m, e := mod()
			if e != nil {
				return nil, e
			}
			res, err := m.Cleanup(ctx)
			if err != nil {
				return nil, server.MapError(err)
			}
			return res, nil
		}},
	}
}
