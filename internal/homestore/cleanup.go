package homestore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/teams"
)

// Retention is the cleanupPeriodDays setting (user or managed settings):
// sessions that had no activity for that many days are deleted with
// everything kept for them, and the aged files nothing refers to any
// more go too, as Claude Code deletes old transcripts at start.
//
// As in Claude Code (owner decision, 2026-12-07) the setting defaults
// to 30 days, its value must be at least 1, and the sweep is paused
// while the settings files have problems: the value cannot be read
// reliably then, and a file that fails to parse may hold a longer
// period than the default.

// DefaultCleanupPeriodDays is the retention used when cleanupPeriodDays
// is not set: 30 days, Claude Code's default.
const DefaultCleanupPeriodDays = 30

// PausedSettingsErrors is why the sweep does not run while a settings
// file cannot be read in full.
const PausedSettingsErrors = "a settings file has errors, so cleanupPeriodDays cannot be read reliably; fix the file to resume the cleanup"

// cleanupEvery is how often the sweep runs (Claude Code: once a day).
const cleanupEvery = 24 * time.Hour

// CleanupResult counts what a sweep removed.
type CleanupResult struct {
	// PeriodDays is the retention that applied (0: nothing was swept).
	PeriodDays int `json:"period_days"`
	// Configured reports whether cleanupPeriodDays is set; false with a
	// period means the default applied.
	Configured bool `json:"configured"`
	// Paused says why the sweep did not run ("" when it ran).
	Paused string `json:"paused,omitempty"`
	// Sessions is the number of sessions deleted (subagents included).
	Sessions int `json:"sessions"`
	// Files is the number of files and folders removed beside them.
	Files int `json:"files"`
	// At is when the sweep ran.
	At time.Time `json:"at"`
}

// RetentionDays returns the cleanupPeriodDays that applies and whether
// it is set (unset, the default applies). paused is not empty when the
// sweep must not run; days is 0 then.
func (m *Module) RetentionDays(ctx context.Context) (days int, set bool, paused string) {
	_ = ctx
	// Read from the files each time, with a store of its own: the sweep
	// is rare, must see the value as it is now, and must not fill the
	// cache of the sessions' settings.
	snap := settings.NewStore(settings.ResolvePaths(), nil, "").Snapshot("", false)
	if snap == nil || snap.HasErrors() {
		return 0, false, PausedSettingsErrors
	}
	e := snap.Entry(settings.KeyCleanupDays)
	if e == nil || !e.Set {
		return DefaultCleanupPeriodDays, false, ""
	}
	switch v := e.Value.(type) {
	case int64:
		days = int(v)
	case int:
		days = v
	case float64:
		days = int(v)
	}
	if days < 1 {
		// The settings refuse such a value; one that got through is not
		// a period to delete by.
		return 0, true, PausedSettingsErrors
	}
	return days, true, ""
}

// LastCleanup is when the last sweep ran (zero when never).
func (m *Module) LastCleanup() time.Time {
	b, err := os.ReadFile(m.layout.LastCleanup())
	if err != nil {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b)))
	if err != nil {
		return time.Time{}
	}
	return t
}

// cleanupLoop runs the sweep when the last one is a day old, at start
// and then hourly. A paused sweep is not recorded, so it runs within
// the hour after the settings are repaired.
func (m *Module) cleanupLoop(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	saidPaused := false
	statsDay := ""
	for {
		// The statistics cache holds whole days: once a day is enough.
		if day := m.now().Local().Format("2006-01-02"); day != statsDay {
			m.writeStatsCache(ctx)
			statsDay = day
		}
		if last := m.LastCleanup(); last.IsZero() || m.now().Sub(last) >= cleanupEvery {
			res, err := m.Cleanup(ctx)
			switch {
			case err != nil:
				m.log.Warn("homestore: cleanup", "err", err)
			case res.Paused != "":
				if !saidPaused {
					m.log.Warn("homestore: cleanup is paused: " + res.Paused)
					saidPaused = true
				}
			case res.Sessions > 0 || res.Files > 0:
				saidPaused = false
				if res.Configured {
					m.log.Info("homestore: cleanup", "period_days", res.PeriodDays, "sessions", res.Sessions, "files", res.Files)
				} else {
					m.log.Warn("homestore: cleanup: cleanupPeriodDays is not set, so the default applied; set it in settings.json to keep sessions longer",
						"period_days", res.PeriodDays, "sessions", res.Sessions, "files", res.Files)
				}
			default:
				saidPaused = false
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Cleanup runs the retention sweep now and records it in .last-cleanup.
// A paused sweep removes nothing and is not recorded.
func (m *Module) Cleanup(ctx context.Context) (CleanupResult, error) {
	days, set, paused := m.RetentionDays(ctx)
	res := CleanupResult{PeriodDays: days, Configured: set, Paused: paused, At: m.now().UTC()}
	if paused != "" || days < 1 {
		res.PeriodDays = 0
		return res, nil
	}
	cutoff := m.now().Add(-time.Duration(days) * 24 * time.Hour)
	n, err := m.sweepSessions(ctx, cutoff)
	res.Sessions = n
	if err != nil {
		return res, err
	}
	res.Files = m.sweepFiles(ctx, cutoff)
	// What the sweep removed is no longer in the files computed from
	// the database.
	m.writeScheduledTasks(ctx)
	m.writeStatsCache(ctx)
	if err := sxhhome.WriteFileAtomic(m.layout.LastCleanup(), []byte(res.At.Format(time.RFC3339Nano)+"\n"), 0o600); err != nil {
		return res, err
	}
	return res, nil
}

// sweepSessions deletes the sessions whose last activity is before
// cutoff. A session is kept when it is working, when a client is
// attached to it, when it has a live schedule, a goal or a running
// background process, or when it holds an agent hub. Subagent sessions
// go with the session they belong to.
func (m *Module) sweepSessions(ctx context.Context, cutoff time.Time) (int, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT s.id FROM sessions s
		WHERE s.kind <> ? AND s.status NOT IN (?, ?) AND s.updated_at < ?
		AND COALESCE((SELECT MAX(c.created_at) FROM conversation_items c WHERE c.session_id = s.id), 0) < ?
		AND COALESCE((SELECT MAX(t.created_at) FROM turns t WHERE t.session_id = s.id), 0) < ?
		AND NOT EXISTS (SELECT 1 FROM schedules x WHERE x.session_id = s.id AND x.ended_at IS NULL)
		AND NOT EXISTS (SELECT 1 FROM goals g WHERE g.session_id = s.id)
		AND NOT EXISTS (SELECT 1 FROM processes p WHERE p.session_id = s.id AND p.status = 'running')
		ORDER BY s.updated_at`,
		string(session.KindSubagent), string(session.Active), string(session.Created),
		cutoff.UnixNano(), cutoff.UnixNano(), cutoff.UnixNano())
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	deleted := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		sess, err := m.app.SessionGet(ctx, id)
		if err != nil || sess.Metadata[session.MetaHubHolder] == "1" {
			continue
		}
		if atts, err := m.app.SessionAttachments(ctx, id); err != nil || len(atts) > 0 {
			continue
		}
		if sess.Status != session.Archived {
			if _, err := m.app.SessionArchiveFor(ctx, id, "other"); err != nil {
				m.log.Warn("homestore: cleanup: archive", "session", id, "err", err)
				continue
			}
		}
		gone, err := m.app.SessionDeleteTree(ctx, id, "")
		if err != nil {
			m.log.Warn("homestore: cleanup: delete", "session", id, "err", err)
			continue
		}
		deleted += len(gone)
	}
	return deleted, nil
}

// sweepFiles removes aged files that belong to no session of the
// database (left by a crash, a restored backup or an older version) and
// the aged caches. It returns how many entries it removed.
func (m *Module) sweepFiles(ctx context.Context, cutoff time.Time) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	live := map[string]bool{}
	if rows, err := m.db.QueryContext(ctx, `SELECT id FROM sessions`); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				live[id] = true
			}
		}
		_ = rows.Close()
	} else {
		return 0 // never guess which sessions exist
	}
	removed := 0
	old := func(path string) bool {
		fi, err := os.Lstat(path)
		return err == nil && fi.ModTime().Before(cutoff)
	}
	drop := func(path string) {
		if os.RemoveAll(path) == nil {
			removed++
		}
	}
	// Session-keyed entries: <dir>/<session id><suffix>.
	sessionKeyed := func(dir string, id func(name string) string) {
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			sid := id(e.Name())
			if sid == "" || live[sid] {
				continue
			}
			if p := filepath.Join(dir, e.Name()); old(p) {
				drop(p)
			}
		}
	}
	projects, _ := os.ReadDir(m.layout.Projects())
	for _, p := range projects {
		if !p.IsDir() {
			continue
		}
		dir := filepath.Join(m.layout.Projects(), p.Name())
		sessionKeyed(dir, func(name string) string {
			if name == sxhhome.MemoryDir || name == "agent-memory" {
				return "" // memory is not a session's
			}
			return strings.TrimSuffix(name, ".jsonl")
		})
		if ents, err := os.ReadDir(dir); err == nil && len(ents) == 0 {
			_ = os.Remove(dir)
		}
	}
	sessionKeyed(m.layout.Join(sxhhome.TodosDir), func(name string) string {
		id, _, ok := strings.Cut(name, "-agent-")
		if !ok {
			return ""
		}
		return id
	})
	plain := func(name string) string { return name }
	sessionKeyed(m.layout.Join(sxhhome.FileHistoryDir), plain)
	sessionKeyed(m.layout.Join(sxhhome.SessionEnvDir), plain)
	sessionKeyed(m.layout.Join(sxhhome.PlansDir), func(name string) string { return strings.TrimSuffix(name, ".md") })
	sessionKeyed(m.layout.Join(sxhhome.ImageCacheDir), plain)
	sessionKeyed(m.layout.Join(usageDataDir, sessionMetaDir), func(name string) string { return strings.TrimSuffix(name, ".json") })
	sessionKeyed(m.layout.Join(usageDataDir, facetsDir), func(name string) string { return strings.TrimSuffix(name, ".json") })
	// A team's folder and its task list are named teams.Name of the
	// lead session (the agents module's name, the only one): those of a
	// session of the database stay however old they are. Any other
	// folder is a leftover, the removed mirror's folders included.
	teamOf := map[string]bool{}
	for id := range live {
		teamOf[teams.Name(id)] = true
	}
	if ents, err := os.ReadDir(m.layout.Join(teamsDir)); err == nil {
		for _, e := range ents {
			if p := filepath.Join(m.layout.Join(teamsDir), e.Name()); e.IsDir() && !teamOf[e.Name()] && old(p) {
				drop(p)
			}
		}
	}
	// Task lists: a session's own, or its team's.
	sessionKeyed(m.layout.Join(sxhhome.TasksDir), func(name string) string {
		if teamOf[name] {
			return "" // a live team's list
		}
		return name
	})
	// Jobs are keyed by the short name of a session.
	shorts := map[string]bool{}
	for id := range live {
		shorts[shortOf(id)] = true
	}
	if ents, err := os.ReadDir(m.layout.Join(sxhhome.JobsDir)); err == nil {
		for _, e := range ents {
			if p := filepath.Join(m.layout.Join(sxhhome.JobsDir), e.Name()); e.IsDir() && !shorts[e.Name()] && old(p) {
				drop(p)
			}
		}
	}
	// Caches and logs: by age alone.
	for _, dir := range []string{sxhhome.PasteCacheDir, sxhhome.DebugDir, sxhhome.FeedbackDir} {
		ents, _ := os.ReadDir(m.layout.Join(dir))
		for _, e := range ents {
			if p := filepath.Join(m.layout.Join(dir), e.Name()); old(p) {
				drop(p)
			}
		}
	}
	return removed
}
