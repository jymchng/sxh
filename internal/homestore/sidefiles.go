package homestore

import (
	"github.com/sxh-io/sxh/internal/trust"

	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/jobstate"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/version"
)

// ---- todos and tasks ----

// todoFile is one entry of todos/<session>-agent-<session>.json, in
// Claude Code's shape.
type todoFile struct {
	Content    string `json:"content"`
	Status     string `json:"status"`
	ActiveForm string `json:"activeForm"`
}

// writeTodos writes the session's TodoWrite list as it is after a
// todo.updated event to todos/ (an empty list removes it). The tasks/
// directory is the task list tools' own store (internal/tasks).
func (m *Module) writeTodos(env events.Envelope) {
	var p struct {
		Todos []struct {
			ID         string `json:"id"`
			Content    string `json:"content"`
			ActiveForm string `json:"active_form"`
			Status     string `json:"status"`
		} `json:"todos"`
	}
	if json.Unmarshal(env.Payload, &p) != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.layout.Todos(env.SessionID)
	if len(p.Todos) == 0 {
		_ = os.Remove(list)
		return
	}
	todos := make([]todoFile, 0, len(p.Todos))
	for _, t := range p.Todos {
		todos = append(todos, todoFile{Content: t.Content, Status: t.Status, ActiveForm: t.ActiveForm})
	}
	b, _ := json.MarshalIndent(todos, "", "  ")
	if err := sxhhome.WriteFileAtomic(list, b, 0o600); err != nil {
		m.log.Warn("homestore: todos", "session", env.SessionID, "err", err)
		return
	}
}

// ---- per-project state in ~/.sxh.json ----

// recordProject writes the figures of a session into the state of its
// project in the global file, with Claude Code's keys (lastSessionId,
// lastCost, lastModelUsage, ...), and mirrors the project's trust
// decision.
func (m *Module) recordProject(ctx context.Context, sessionID, eventType string) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil || sess.Kind == session.KindSubagent || sess.Metadata[session.MetaHubHolder] == "1" {
		return
	}
	usage := map[string]sxhhome.ModelUsage{}
	var totalIn, totalOut, totalRead, totalWrite, apiMs int64
	var cost float64
	rows, err := m.db.QueryContext(ctx, `SELECT model, COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
		COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0), COALESCE(SUM(duration_ms),0), COALESCE(SUM(cost_micro_usd),0)
		FROM usage_records WHERE session_id=? GROUP BY model`, sessionID)
	if err == nil {
		for rows.Next() {
			var model string
			var in, out, read, write, ms, micro int64
			if rows.Scan(&model, &in, &out, &read, &write, &ms, &micro) != nil {
				continue
			}
			usd := float64(micro) / 1e6
			usage[model] = sxhhome.ModelUsage{InputTokens: in, OutputTokens: out, CacheReadInputTokens: read,
				CacheCreationInputTokens: write, CostUSD: usd}
			totalIn, totalOut, totalRead, totalWrite, apiMs = totalIn+in, totalOut+out, totalRead+read, totalWrite+write, apiMs+ms
			cost += usd
		}
		_ = rows.Close()
	}
	var added, removed int64
	_ = m.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(added),0), COALESCE(SUM(removed),0) FROM usage_line_changes WHERE session_id=?`, sessionID).
		Scan(&added, &removed)
	var first string
	var raw string
	if m.db.QueryRowContext(ctx, `SELECT content FROM conversation_items WHERE session_id=? AND type=? ORDER BY seq LIMIT 1`,
		sessionID, string(conversation.UserMessage)).Scan(&raw) == nil {
		var c struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		first = clip(c.Text, 200)
	}
	trusted, known := m.trusted(ctx, sess.WorkspacePath)
	repo := trust.Repository(sess.WorkspacePath)
	var repoTrusted, repoKnown bool
	if repo != "" && repo != sess.WorkspacePath {
		repoTrusted, repoKnown = m.trusted(ctx, repo)
	}
	graceful := eventType != event.TurnInterrupted && eventType != event.SessionFailed
	now := m.now()
	err = m.layout.UpdateGlobal(func(g *sxhhome.Global) error {
		p := g.ProjectState(sess.WorkspacePath)
		p.LastSessionID = sess.ID
		p.LastGracefulShutdown = &graceful
		p.LastVersionBase = version.String()
		p.LastCost = cost
		p.LastAPIDuration = apiMs
		// A usage record times the attempt that succeeded, so the same
		// figure is Claude Code 2.1.339's lastAPIDurationWithoutRetries.
		p.SetRaw("lastAPIDurationWithoutRetries", json.RawMessage(strconv.FormatInt(apiMs, 10)))
		p.LastDuration = now.Sub(sess.CreatedAt).Milliseconds()
		p.LastStartTime = sess.CreatedAt.UnixMilli()
		p.LastLinesAdded, p.LastLinesRemoved = added, removed
		p.LastTotalInputTokens, p.LastTotalOutputTokens = totalIn, totalOut
		p.LastTotalCacheReadInputTokens, p.LastTotalCacheCreationInputTokens = totalRead, totalWrite
		p.LastModelUsage = usage
		p.LastSessionFirstPrompt = first
		p.LastSessionModified = now.UnixMilli()
		if known {
			p.HasTrustDialogAccepted = trusted
		}
		if repoKnown {
			// A repository's trust is kept under its root, as Claude
			// Code 2.1.341 keys projects[<repository root>].
			g.ProjectState(repo).HasTrustDialogAccepted = repoTrusted
		}
		return nil
	})
	if err != nil {
		m.log.Warn("homestore: global state", "file", m.layout.GlobalFile(), "err", err)
	}
}

// trusted reads the trust decision recorded for exactly this path.
func (m *Module) trusted(ctx context.Context, path string) (trusted, known bool) {
	var t int
	if m.db.QueryRowContext(ctx, `SELECT trusted FROM workspace_trust WHERE path=?`, path).Scan(&t) != nil {
		return false, false
	}
	return t != 0, true
}

// ---- jobs/<short>/state.json ----

// jobState is the state file of a session, with the keys of Claude
// Code's background-job state files that apply.
type jobState struct {
	// State is working, blocked, done, failed or stopped, as Claude
	// Code's (jobstate.go).
	State string `json:"state"`
	// Detail is the one-line status: what the session is doing or what
	// came of its last turn (written by the model for a background
	// session, owner decision OWN-036).
	Detail string `json:"detail"`
	// Tempo is active (computing), idle (waiting on something external)
	// or blocked (waiting on the user).
	Tempo string `json:"tempo"`
	// Needs is what the user is asked for while the tempo is blocked.
	Needs string `json:"needs,omitempty"`
	Name  string `json:"name,omitempty"`
	// NameSource is user (a rename), auto (the model named it) or
	// derived (from the first prompt).
	NameSource      string `json:"nameSource,omitempty"`
	Intent          string `json:"intent,omitempty"`
	SessionID       string `json:"sessionId"`
	ResumeSessionID string `json:"resumeSessionId"`
	DaemonShort     string `json:"daemonShort"`
	CWD             string `json:"cwd"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
	Backend         string `json:"backend"`
	Kind            string `json:"kind"`
	// Tokens are the session's model tokens so far (input and output).
	Tokens int64 `json:"tokens"`
	// InFlight counts the background work that keeps the session busy
	// (Claude Code's {tasks, kinds}: local_agent for a running background
	// subagent, session_cron for a live schedule); absent when none.
	InFlight *jobInFlight `json:"inFlight,omitempty"`
	// Children is always null: subagents are not hub rows.
	Children *struct{} `json:"children"`
	// Output carries the last answer once the session stops working.
	Output *jobOutput `json:"output,omitempty"`
	// Template is "exec" for a shell job (`!` in the hub), whose
	// sessions run no hooks.
	Template string `json:"template,omitempty"`
}

type jobInFlight struct {
	Tasks int      `json:"tasks"`
	Kinds []string `json:"kinds"`
}

type jobOutput struct {
	Result string `json:"result"`
}

// writeJobState keeps jobs/<short>/state.json for a session a user
// owns. Every sxh session lives in the daemon, as a background session
// of Claude Code does, so each has one.
//
// turnStarted says the event at hand is a turn's start. Events are
// handled after the fact, in order: a short turn may have ended already,
// and the session row then reads idle again. The session was working
// when the turn started, so that is what is written; the turn's end
// event, handled next, writes the idle state. Without this the timeline
// of a short turn had no "working" line.
func (m *Module) writeJobState(ctx context.Context, sessionID string, turnStarted bool) {
	// One writer at a time: a write that read the session while its turn
	// still ran must not land after the write of the turn's end.
	m.jobWrite.Lock()
	defer m.jobWrite.Unlock()
	var agentsN, cronsN int
	_ = m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subagent_runs WHERE parent_session_id=? AND background=1 AND status='running'`, sessionID).Scan(&agentsN)
	_ = m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schedules WHERE session_id=? AND end_reason=''`, sessionID).Scan(&cronsN)
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil || sess.Kind == session.KindSubagent || sess.Metadata[session.MetaHubHolder] == "1" {
		return
	}
	if turnStarted {
		m.jobTurnStarted(sess)
		if sess.Status == session.Idle || sess.Status == session.Active {
			sess.Status = session.Active
		}
	}
	st := jobState{
		Name: sess.Name, NameSource: "derived",
		SessionID: sess.ID, ResumeSessionID: sess.ID, DaemonShort: runtimedir.SessionShort(sess.ID),
		CWD: sess.WorkspacePath, CreatedAt: sess.CreatedAt.UTC().Format(timeLayout),
		UpdatedAt: sess.UpdatedAt.UTC().Format(timeLayout), Backend: "daemon", Kind: string(sess.Kind),
	}
	switch {
	case customTitle(sess) != "":
		st.NameSource = "user"
	case sess.Metadata[session.MetaNameSource] == session.NameSourceAuto:
		st.NameSource = "auto"
	case application.IsBackgroundSession(sess):
		// A job the model has not named yet has no name (Claude Code
		// 2.1.354, D354-135).
		st.Name, st.NameSource = "", ""
	}
	path := filepath.Join(m.layout.Job(st.DaemonShort), "state.json")
	var onDisk *jobState
	if old, err := os.ReadFile(path); err == nil {
		var p jobState
		if json.Unmarshal(old, &p) == nil {
			onDisk = &p
		}
	}
	lt, err := m.lastTurnOf(ctx, sessionID)
	if err != nil {
		// The daemon is closing, say. This is not a session without a
		// turn: read as one it was kept as waiting for its user, and the
		// next daemon's agents view had a finished session under Needs
		// input. The file stays as it is.
		return
	}
	result := ""
	// noOutput: the turn concluded nothing (interrupted, stopped): as
	// Claude Code's markTurnActive cleared it, there is no output.result.
	noOutput := false
	// unclassified: a finished turn no classifier read (a foreground
	// session, agents.job_state_detail false).
	unclassified := false
	switch sess.Status {
	case session.Active:
		st.State, st.Tempo = jobstate.Working, jobstate.TempoActive
		m.jobs.with(sessionID, func(t *jobTrack) { st.Detail = t.midDetail })
		if st.Detail == "" && lt != nil {
			st.Detail = m.activity(ctx, lt.id)
		}
		if needs, pending := m.pendingNeeds(ctx, sessionID); pending {
			st.Tempo, st.Needs = jobstate.TempoBlocked, needs
		}
	case session.Failed:
		st.State, st.Tempo = jobstate.Failed, jobstate.TempoIdle
	case session.Completed, session.Archived:
		st.State, st.Tempo = jobstate.Stopped, jobstate.TempoIdle
	default:
		switch {
		case lt == nil && sess.Metadata[session.MetaStartError] != "":
			// `sxh --bg` refused the command line before the session
			// started (OWN-050): Claude Code's job that failed before
			// init, with the detail as it was given.
			st.State, st.Tempo = jobstate.Failed, jobstate.TempoIdle
			st.Detail = jobstate.Clip(sess.Metadata[session.MetaStartError], jobstate.TextMax)
		case lt == nil:
			// No prompt yet: the session waits for its user.
			st.State, st.Tempo = jobstate.Blocked, jobstate.TempoBlocked
		case lt.status == string(turn.Failed):
			// Claude Code's reading of an API error (markApiFailure): what
			// the user can do about it, with the error's text, or failed.
			st.State, st.Needs, st.Detail = jobstate.APIErrorState(lt.errClass, lt.errMessage)
			st.Tempo = jobstate.TempoIdle
			if st.State == jobstate.Blocked {
				st.Tempo = jobstate.TempoBlocked
			}
			m.jobs.with(sessionID, func(t *jobTrack) {
				if t.endedTurn != lt.id {
					t.endedTurn, t.verdict, t.asking, t.midDetail = lt.id, nil, "", ""
					t.epoch++
				}
			})
		case lt.status == string(turn.Completed):
			v, ok := m.jobVerdict(ctx, sess, lt, onDisk)
			if !ok {
				return // the model's answer writes the file (jobClassify)
			}
			st.State, st.Tempo, st.Detail, result = v.State, v.Tempo, v.Detail, v.Result
			// Without the classifier the row reads the whole answer, not
			// the heuristic's last line.
			unclassified = v.Source == "foreground"
			if st.Tempo == jobstate.TempoBlocked {
				st.Needs = v.Needs
			}
			switch {
			case agentsN > 0 && jobstate.Terminal(st.State):
				// Background agents are still at work for the session.
				st.State, st.Tempo = jobstate.Working, jobstate.TempoActive
			case agentsN > 0 && st.State == jobstate.Working:
				st.Tempo = jobstate.TempoActive
			case st.State == jobstate.Working && st.Tempo == jobstate.TempoActive:
				// The turn is over: whatever goes on is waited for.
				st.Tempo = jobstate.TempoIdle
			}
		case sess.Metadata[session.MetaStoppedTurn] == lt.id:
			// Stopped from an agents view (Claude Code's Ctrl+X on a
			// working row): stopped.
			st.State, st.Tempo, st.Detail = jobstate.Stopped, jobstate.TempoIdle, "stopped"
			noOutput = true
			m.jobEnded(sessionID, lt.id)
		default:
			// Cancelled (Esc) or interrupted: nothing was concluded. As
			// Claude Code's markTurnAborted, the state stays what it was
			// before the turn, the tempo goes idle, and the detail is
			// what the turn was last doing (its prompt at first).
			st.State, st.Tempo = jobstate.Working, jobstate.TempoIdle
			m.jobs.with(sessionID, func(t *jobTrack) {
				if t.endedTurn != lt.id {
					t.endedTurn, t.verdict, t.asking = lt.id, nil, ""
					t.epoch++
				}
				if jobstate.Terminal(t.startState) {
					// A finished job stays finished (its group too); any
					// other state reads working, idle.
					st.State = t.startState
				}
				st.Detail = t.midDetail
			})
			if st.Detail == "" {
				st.Detail = jobstate.OneLine(m.turnInput(ctx, lt.id))
			}
			if st.Detail == "" && onDisk != nil {
				st.Detail = onDisk.Detail
			}
			noOutput = true
		}
	}
	if ctx.Err() != nil {
		return // the reads above may have been cut short
	}
	if lt != nil && sess.Status != session.Active {
		// What session.overview groups the session by: the classifier's
		// output.result only (Claude Code's row reads the detail when
		// there is none; the file falls back to the last answer).
		w := agents.JobFacts{State: st.State, Tempo: st.Tempo, Needs: st.Needs, Detail: st.Detail, Result: result}
		if unclassified {
			w.Detail = ""
		}
		changed := false
		m.jobs.with(sessionID, func(t *jobTrack) {
			changed = t.written == nil || t.writtenTurn != lt.id || *t.written != w
			t.written, t.writtenTurn = &w, lt.id
		})
		if changed && application.IsBackgroundSession(sess) {
			// Hubs re-read session.overview on it (the global feed): a
			// background job's state arrives after its turn ended (the
			// classifier). A foreground turn's is known as it ends, and
			// turn.completed already brings the hubs.
			m.emitJobState(sessionID, lt.id, w)
		}
	}
	m.jobs.with(sessionID, func(t *jobTrack) {
		if t.prevState != st.State {
			t.prevState, t.prevSince = st.State, m.now()
		}
	})
	var raw string
	if m.db.QueryRowContext(ctx, `SELECT content FROM conversation_items WHERE session_id=? AND type=? AND rewound_at IS NULL ORDER BY seq DESC LIMIT 1`,
		sessionID, string(conversation.UserMessage)).Scan(&raw) == nil {
		var c struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		st.Intent = clip(c.Text, 200)
	} else if p := sess.Metadata[session.MetaStartPrompt]; p != "" {
		st.Intent = clip(p, 200)
	}
	if sess.Metadata[session.MetaShellJob] == "1" {
		st.Template = "exec"
	}
	_ = m.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens+output_tokens),0) FROM usage_records WHERE session_id=?`, sessionID).Scan(&st.Tokens)
	if agentsN+cronsN > 0 {
		st.InFlight = &jobInFlight{Tasks: agentsN + cronsN, Kinds: []string{}}
		if agentsN > 0 {
			st.InFlight.Kinds = append(st.InFlight.Kinds, "local_agent")
		}
		if cronsN > 0 {
			st.InFlight.Kinds = append(st.InFlight.Kinds, "session_cron")
		}
	}
	var answer string
	if st.State != jobstate.Working && !noOutput {
		answer = m.lastAnswer(ctx, sessionID)
		if result == "" {
			// No one-sentence result from the classifier: the answer.
			result = answer
		}
		if result != "" {
			st.Output = &jobOutput{Result: result}
		}
	}
	if ctx.Err() != nil {
		return
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	m.mu.Lock()
	defer m.mu.Unlock()
	var prev jobState
	if old, err := os.ReadFile(path); err == nil {
		if bytes.Equal(old, b) {
			return
		}
		_ = json.Unmarshal(old, &prev)
	}
	if err := sxhhome.WriteFileAtomic(path, b, 0o600); err != nil {
		m.log.Warn("homestore: job state", "session", sessionID, "err", err)
		return
	}
	if prev.State == "" {
		answer = "" // the first line of a job says nothing yet
	}
	m.appendTimeline(st.DaemonShort, prev, st, answer)
}

// ---- file-history/<session>/ ----

// backupName is the file name of version n of a tracked path, as Claude
// Code names its backups: 16 hex digits of the path's hash, "@v", n.
func backupName(path string, version int) string {
	sum := sha256.Sum256([]byte(path))
	return fmt.Sprintf("%s@v%d", hex.EncodeToString(sum[:8]), version)
}

// linkFileHistory gives every file snapshot of the session that has a
// pre-image a file under file-history/<session>/. The bytes are the
// snapshot's artifact blob: a hard link to it, or a copy where linking
// is not possible, so rewind keeps one copy of each version. Called
// with m.mu held.
func (m *Module) linkFileHistory(ctx context.Context, sess *session.Session) (done bool) {
	if m.artifactsDir == "" {
		return true
	}
	rows, err := m.db.QueryContext(ctx, `SELECT f.id, f.path, f.sha256, f.created_at FROM file_snapshots f
		WHERE f.session_id=? AND f.sha256<>'' AND f.skipped='' AND f.existed=1
		AND NOT EXISTS (SELECT 1 FROM home_file_versions h WHERE h.snapshot_id=f.id)
		ORDER BY f.item_seq, f.created_at`, sess.ID)
	if err != nil {
		return false
	}
	type snap struct {
		id, path, sha string
		at            int64
	}
	var todo []snap
	for rows.Next() {
		var s snap
		if rows.Scan(&s.id, &s.path, &s.sha, &s.at) == nil {
			todo = append(todo, s)
		}
	}
	_ = rows.Close()
	if len(todo) == 0 {
		return true
	}
	done = true
	dir := m.layout.FileHistory(sess.ID)
	for _, s := range todo {
		if len(s.sha) < 3 {
			continue
		}
		// The newest version of the path; a snapshot with the same
		// content is that version again (Claude Code makes a new backup
		// only when the file changed).
		var n int
		var lastSHA string
		_ = m.db.QueryRowContext(ctx, `SELECT h.version, f.sha256 FROM home_file_versions h JOIN file_snapshots f ON f.id=h.snapshot_id
			WHERE h.session_id=? AND h.path=? ORDER BY h.version DESC LIMIT 1`, sess.ID, s.path).Scan(&n, &lastSHA)
		if n == 0 || lastSHA != s.sha {
			n++
		}
		name := backupName(s.path, n)
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			blob := filepath.Join(m.artifactsDir, s.sha[:2], s.sha)
			if err := linkOrCopy(blob, filepath.Join(dir, name)); err != nil {
				m.log.Warn("homestore: file history", "session", sess.ID, "path", s.path, "err", err)
				done = false // tried again at the next pass
				continue
			}
		}
		if _, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO home_file_versions (snapshot_id, session_id, path, version, backup, created_at)
			VALUES (?,?,?,?,?,?)`, s.id, sess.ID, s.path, n, name, s.at); err != nil {
			done = false
		}
	}
	return done
}

func linkOrCopy(from, to string) error {
	if _, err := os.Stat(from); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	_ = os.Remove(to)
	if err := os.Link(from, to); err == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// ---- deleted sessions ----

// sessionDeleted removes the files kept for a deleted session: its
// transcript and side folder, todo list, tasks, plan, file versions,
// hook environment and job state. A deleted session leaves nothing
// behind, in the database or beside it.
func (m *Module) sessionDeleted(ctx context.Context, sess *session.Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.views() {
		v.forget(sess.ID)
	}
	if len(m.deleted) > 10000 {
		m.deleted = map[string]bool{}
	}
	m.deleted[sess.ID] = true
	m.removeSessionFiles(sess.ID, sess.WorkspacePath, "")
	// A listener that read the session just before the delete may still
	// write one of its files (job state, a mirror): sweep once more.
	id, ws := sess.ID, sess.WorkspacePath
	time.AfterFunc(deleteSweepDelay, func() {
		if m.ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.removeSessionFiles(id, ws, "")
	})
}

// deleteSweepDelay is when the files of a deleted session are removed a
// second time.
const deleteSweepDelay = 2 * time.Second

// removeSessionFiles removes every file of a session. transcript is its
// transcript file when known ("" derives it from the project path).
func (m *Module) removeSessionFiles(sessionID, project, transcript string) {
	if transcript == "" && project != "" {
		transcript = m.layout.Transcript(project, sessionID)
	}
	if transcript != "" {
		_ = os.Remove(transcript)
		_ = os.Remove(strings.TrimSuffix(transcript, ".jsonl") + ".meta.json")
		// Its side folder, unless the file is a subagent's (whose folder
		// is the parent's).
		if filepath.Base(filepath.Dir(transcript)) != sxhhome.SubagentsDir {
			_ = os.RemoveAll(strings.TrimSuffix(transcript, ".jsonl"))
		}
	}
	// A transcript filed under another project (the session moved).
	if matches, _ := filepath.Glob(filepath.Join(m.layout.Projects(), "*", sessionID+".jsonl")); len(matches) > 0 {
		for _, p := range matches {
			_ = os.Remove(p)
			_ = os.RemoveAll(strings.TrimSuffix(p, ".jsonl"))
		}
	}
	// A subagent's file in the folder of the session it worked for.
	if matches, _ := filepath.Glob(filepath.Join(m.layout.Projects(), "*", "*", sxhhome.SubagentsDir, "agent-"+sessionID+".*")); len(matches) > 0 {
		for _, p := range matches {
			_ = os.Remove(p)
		}
	}
	_ = os.Remove(m.layout.Todos(sessionID))
	_ = os.RemoveAll(m.layout.Tasks(sessionID))
	_ = os.Remove(m.layout.Plan(sessionID))
	_ = os.RemoveAll(m.layout.FileHistory(sessionID))
	_ = os.RemoveAll(m.layout.SessionEnv(sessionID))
	_ = os.RemoveAll(m.layout.Job(runtimedir.SessionShort(sessionID)))
	m.removeMirrors(sessionID)
}
