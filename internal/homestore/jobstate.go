package homestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/jobstate"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/runtimedir"
)

// The state of a session in jobs/<short>/state.json is decided as
// Claude Code 2.1.337/2.1.346 decides the state of a background session
// (internal/jobstate; owner decision OWN-036):
//
//   - While a turn runs the state is "working" (tempo "active"); the
//     detail is what the session last said or the tool it last called.
//     A pending permission prompt or question makes the tempo "blocked"
//     and fills needs.
//   - When a turn ends, the tail of what it said is classified into
//     working, blocked, done or failed, with a one-line detail. Explicit
//     markers decide without a model. Otherwise a background session
//     asks the small, fast model (the same request as Claude Code's
//     "agent_classifier"); other sessions cost no request: they are
//     "done" with their last line as the detail (Claude Code keeps no
//     state file for a foreground session).
//   - During a long turn of a background session the model is asked for
//     the detail alone: first after a minute, then at twice the interval
//     each time, up to four minutes.
//   - A turn that failed at the API is "blocked" with what the user can
//     do about it, or "failed".
//   - A session that has not had a prompt yet waits for the user:
//     "blocked".

// Timings of Claude Code's classifier (tests shorten them).
var (
	jobTick            = 15 * time.Second  // how often a running turn's state is looked at
	jobMidFirst        = 60 * time.Second  // midTurnLlmDebounceMs
	jobMidMax          = 240 * time.Second // the longest interval between mid-turn requests
	jobMidTimeout      = 8 * time.Second   // a mid-turn request is dropped after this
	jobClassifyTimeout = 60 * time.Second
)

// jobTrack is what is remembered about one session between writes.
type jobTrack struct {
	// epoch grows at every turn start and end: a mid-turn result or a
	// classification from an older epoch is dropped.
	epoch int
	// endedTurn is the last turn seen ended; verdict its classification
	// (nil while it is being asked for); asking the turn a request is
	// out for.
	endedTurn string
	verdict   *jobstate.Verdict
	asking    string
	// midDetail is the model's detail of the running turn.
	midDetail string
	// prevState is the state last written, since prevSince.
	prevState string
	prevSince time.Time
	// startState is the state written before the running (or last) turn
	// started: an interrupted turn leaves it as it was (Claude Code's
	// markTurnAborted keeps the state, the tempo goes idle).
	startState string
	// written is the job state written for the ended turn writtenTurn:
	// what session.overview groups the session by (hubJobState).
	written     *agents.JobFacts
	writtenTurn string
}

type jobTracker struct {
	mu sync.Mutex
	m  map[string]*jobTrack
	// files: the state.json of the sessions without a track, as last
	// read (hubJobState).
	files map[string]jobFile
}

// with runs f on the session's track under the lock.
func (t *jobTracker) with(sessionID string, f func(*jobTrack)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]*jobTrack{}
	}
	tr := t.m[sessionID]
	if tr == nil {
		tr = &jobTrack{}
		t.m[sessionID] = tr
	}
	f(tr)
}

func (t *jobTracker) forget(sessionID string) {
	t.mu.Lock()
	delete(t.m, sessionID)
	t.mu.Unlock()
}

// lastTurn is the newest turn of a session.
type lastTurn struct {
	id, status  string
	errClass    string
	errMessage  string
	completedAt time.Time
}

// lastTurnOf reads the session's last turn: nil without an error when it
// has none.
func (m *Module) lastTurnOf(ctx context.Context, sessionID string) (*lastTurn, error) {
	var lt lastTurn
	var meta, errText string
	var done *int64
	err := m.db.QueryRowContext(ctx, `SELECT id, status, error, metadata, completed_at FROM turns WHERE session_id=? ORDER BY created_at DESC, id DESC LIMIT 1`,
		sessionID).Scan(&lt.id, &lt.status, &errText, &meta, &done)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var md map[string]string
	_ = json.Unmarshal([]byte(meta), &md)
	lt.errClass = md[application.MetaErrorClass]
	lt.errMessage = md[application.MetaErrorMessage]
	if lt.errMessage == "" {
		lt.errMessage = errText
	}
	if done != nil {
		lt.completedAt = time.Unix(0, *done)
	}
	return &lt, nil
}

// turnTexts returns what the assistant said in a turn, oldest first.
func (m *Module) turnTexts(ctx context.Context, turnID string) []string {
	rows, err := m.db.QueryContext(ctx, `SELECT content FROM conversation_items WHERE turn_id=? AND type=? AND rewound_at IS NULL ORDER BY seq`,
		turnID, string(conversation.AssistantMessage))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var c struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		if strings.TrimSpace(c.Text) != "" {
			out = append(out, c.Text)
		}
	}
	return out
}

// toolNames lists the tools the session called, one entry per call
// (the classifier's "Tool calls so far"; as in Claude Code, Monitor and
// CronCreate are not counted).
func (m *Module) toolNames(ctx context.Context, sessionID string) []string {
	rows, err := m.db.QueryContext(ctx, `SELECT content FROM conversation_items WHERE session_id=? AND type=? AND rewound_at IS NULL ORDER BY seq`,
		sessionID, string(conversation.ToolCall))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var c struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		if c.Name != "" && c.Name != "Monitor" && c.Name != "CronCreate" {
			out = append(out, c.Name)
		}
	}
	return out
}

// activity is the detail of a running turn without the model: the
// newest thing the session said (more than a few characters), or the
// tool call it made after that.
func (m *Module) activity(ctx context.Context, turnID string) string {
	rows, err := m.db.QueryContext(ctx, `SELECT type, content FROM conversation_items WHERE turn_id=? AND type IN (?, ?) AND rewound_at IS NULL ORDER BY seq DESC LIMIT 20`,
		turnID, string(conversation.AssistantMessage), string(conversation.ToolCall))
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var typ, raw string
		if rows.Scan(&typ, &raw) != nil {
			continue
		}
		var c struct {
			Text      string          `json:"text"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		if typ == string(conversation.ToolCall) {
			if c.Name == "" {
				continue
			}
			if s := strings.TrimSpace(agent.ToolUseSummary(c.Name, c.Arguments)); s != "" {
				return jobstate.Clip(c.Name+" "+s, jobstate.TextMax)
			}
			return c.Name
		}
		if t := strings.Join(strings.Fields(c.Text), " "); len(t) > 8 {
			return jobstate.Clip(t, jobstate.TextMax)
		}
	}
	return ""
}

// pendingNeeds says what a session waits for from its user: a pending
// question (its text) or a pending permission prompt.
func (m *Module) pendingNeeds(ctx context.Context, sessionID string) (needs string, pending bool) {
	var kind, payload string
	if m.db.QueryRowContext(ctx, `SELECT kind, payload FROM interactions WHERE session_id=? AND state='PENDING' ORDER BY created_at LIMIT 1`,
		sessionID).Scan(&kind, &payload) == nil {
		// Claude Code's needs: `answer: <question> (<options>)`,
		// `approve plan`, `awaiting input: <message>`.
		return application.InteractionNeeds(kind, json.RawMessage(payload)), true
	}
	var tool, input string
	if m.db.QueryRowContext(ctx, `SELECT tool, input FROM approvals WHERE session_id=? AND state='PENDING' ORDER BY created_at LIMIT 1`,
		sessionID).Scan(&tool, &input) == nil {
		// Claude Code's needs of a permission prompt: `approve Bash: ls`.
		return jobstate.ApprovalNeeds(tool, json.RawMessage(input)), true
	}
	return "", false
}

// jobTurnStarted resets what is remembered for a new turn and, for a
// background session, watches the turn for its mid-turn detail.
func (m *Module) jobTurnStarted(sess *session.Session) {
	var epoch int
	m.jobs.with(sess.ID, func(t *jobTrack) {
		t.epoch++
		t.midDetail, t.verdict, t.asking = "", nil, ""
		t.startState = t.prevState
		epoch = t.epoch
	})
	if !application.IsBackgroundSession(sess) || m.ctx.Err() != nil {
		return
	}
	m.wg.Add(1)
	go m.jobWatchTurn(sess.ID, epoch)
}

// jobWatchTurn keeps the state file of a running turn fresh.
func (m *Module) jobWatchTurn(sessionID string, epoch int) {
	defer m.wg.Done()
	tick := time.NewTicker(jobTick)
	defer tick.Stop()
	next, last := jobMidFirst, m.now()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		}
		current := false
		m.jobs.with(sessionID, func(t *jobTrack) { current = t.epoch == epoch })
		if !current {
			return
		}
		sess, err := m.app.SessionGet(m.ctx, sessionID)
		if err != nil || sess.Status != session.Active {
			return
		}
		if m.now().Sub(last) >= next {
			last = m.now()
			if next *= 2; next > jobMidMax {
				next = jobMidMax
			}
			m.jobMidTurnDetail(sessionID, epoch)
		}
		m.writeJobState(m.ctx, sessionID, false)
	}
}

// jobMidTurnDetail asks the model for the detail of a running turn
// (Claude Code's detailOnly request); only a model answer is kept.
func (m *Module) jobMidTurnDetail(sessionID string, epoch int) {
	lt, _ := m.lastTurnOf(m.ctx, sessionID)
	if lt == nil || !turn.Status(lt.status).Active() {
		return
	}
	if _, pending := m.pendingNeeds(m.ctx, sessionID); pending {
		return
	}
	text := strings.Join(m.turnTexts(m.ctx, lt.id), "\n")
	tools := jobstate.ToolSummary(m.toolNames(m.ctx, sessionID))
	if strings.TrimSpace(text) == "" && tools == "" {
		return
	}
	in := m.jobPromptInput(sessionID, text, tools)
	in.Prev = jobstate.Working
	ctx, cancel := context.WithTimeout(m.ctx, jobMidTimeout)
	defer cancel()
	v := jobstate.Classify(in, func(prompt string) (string, error) {
		return m.app.JobStateComplete(ctx, sessionID, jobstate.SystemPrompt(true), prompt, jobstate.MaxTokens)
	})
	if v.Source != "llm" || v.Detail == "" {
		return
	}
	m.jobs.with(sessionID, func(t *jobTrack) {
		if t.epoch == epoch {
			t.midDetail = jobstate.Clip(v.Detail, jobstate.TextMax)
		}
	})
}

// jobPromptInput gathers what the classifier is told about a session.
func (m *Module) jobPromptInput(sessionID, tail, tools string) jobstate.PromptInput {
	in := jobstate.PromptInput{Tail: tail, ToolSummary: tools}
	var raw string
	if m.db.QueryRowContext(m.ctx, `SELECT content FROM conversation_items WHERE session_id=? AND type=? AND rewound_at IS NULL ORDER BY seq DESC LIMIT 1`,
		sessionID, string(conversation.UserMessage)).Scan(&raw) == nil {
		var c struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		in.LatestAsk = jobstate.LatestAsk(c.Text)
	}
	m.jobs.with(sessionID, func(t *jobTrack) {
		in.Prev = t.prevState
		if !t.prevSince.IsZero() {
			in.MinsInState = int(m.now().Sub(t.prevSince).Round(time.Minute) / time.Minute)
		}
	})
	if jobstate.Terminal(in.Prev) || in.Prev == "" {
		// A new turn restarted the session (Claude Code clears a finished
		// state when the next turn starts).
		in.Prev = jobstate.Working
	}
	return in
}

// jobVerdict returns the classification of a session's finished turn.
// ok is false while a background session's request is out: the file is
// then left as it is until the answer comes (jobClassify writes it).
// prev is the state file as last written.
func (m *Module) jobVerdict(ctx context.Context, sess *session.Session, lt *lastTurn, prev *jobState) (v jobstate.Verdict, ok bool) {
	var known *jobstate.Verdict
	asking := false
	m.jobs.with(sess.ID, func(t *jobTrack) {
		if t.endedTurn != lt.id {
			// The turn's end is seen for the first time.
			t.endedTurn, t.verdict, t.asking, t.midDetail = lt.id, nil, "", ""
			t.epoch++
		}
		known, asking = t.verdict, t.asking == lt.id
	})
	if known != nil {
		return *known, true
	}
	if asking {
		return v, false
	}
	// What an earlier run of the daemon decided for this turn stands.
	if prev != nil && prev.State != "" && prev.State != jobstate.Working && !lt.completedAt.IsZero() {
		if at, err := time.Parse(timeLayout, prev.UpdatedAt); err == nil && !at.Before(lt.completedAt.Truncate(time.Second)) && prev.Tempo != "" {
			v = jobstate.Verdict{State: prev.State, Tempo: prev.Tempo, Detail: prev.Detail, Needs: prev.Needs, Source: "file"}
			if prev.Output != nil {
				v.Result = prev.Output.Result
			}
			m.jobs.with(sess.ID, func(t *jobTrack) { t.verdict = &v })
			return v, true
		}
	}
	tail := strings.Join(m.turnTexts(ctx, lt.id), "\n")
	if strings.TrimSpace(tail) == "" {
		// A turn without a word keeps the state it had (Claude Code's
		// "no-text-turn").
		v = jobstate.Verdict{State: jobstate.Working, Tempo: jobstate.TempoIdle, Source: "no-text-turn"}
		if prev != nil {
			v.Detail = prev.Detail
		}
		m.jobs.with(sess.ID, func(t *jobTrack) { t.verdict = &v })
		return v, true
	}
	// Without the classifier (a foreground session, or
	// agents.job_state_detail false) a turn that ends without a marker
	// is done, as an answered prompt.
	classify := application.IsBackgroundSession(sess) && m.app.Config().Agents.JobStateDetailOn()
	if pre := jobstate.Preclassify(tail); pre != nil || !classify {
		if pre != nil {
			v = jobstate.Merge(jobstate.Answer{}, jobstate.Working, pre)
			v.Source = "preclassify"
		} else {
			v = jobstate.Verdict{State: jobstate.Done, Tempo: jobstate.TempoIdle, Detail: jobstate.Heuristic(tail).Detail, Source: "foreground"}
		}
		m.jobs.with(sess.ID, func(t *jobTrack) { t.verdict = &v })
		return v, true
	}
	if m.ctx.Err() != nil {
		return v, false
	}
	var epoch int
	m.jobs.with(sess.ID, func(t *jobTrack) { t.asking, epoch = lt.id, t.epoch })
	m.wg.Add(1)
	go m.jobClassify(sess.ID, lt.id, epoch, tail)
	return v, false
}

// jobClassify asks the model for the state of a finished turn and
// writes the file with its answer.
func (m *Module) jobClassify(sessionID, turnID string, epoch int, tail string) {
	defer m.wg.Done()
	in := m.jobPromptInput(sessionID, tail, jobstate.ToolSummary(m.toolNames(m.ctx, sessionID)))
	ctx, cancel := context.WithTimeout(m.ctx, jobClassifyTimeout)
	defer cancel()
	v := jobstate.Classify(in, func(prompt string) (string, error) {
		return m.app.JobStateComplete(ctx, sessionID, jobstate.SystemPrompt(false), prompt, jobstate.MaxTokens)
	})
	v.Detail = jobstate.Clip(v.Detail, jobstate.TextMax)
	v.Needs = jobstate.Clip(v.Needs, jobstate.TextMax)
	stale := false
	m.jobs.with(sessionID, func(t *jobTrack) {
		if t.epoch != epoch || t.endedTurn != turnID {
			stale = true
			return
		}
		t.verdict, t.asking = &v, ""
	})
	if stale || m.ctx.Err() != nil {
		return
	}
	m.writeJobState(m.ctx, sessionID, false)
}

// hubJobState is session.overview's job state of a background session
// whose latest turn, turnID, ended (application.JobStateSource): the
// state last written for that turn, working while the classifier is
// asked, else what the file says when this daemon wrote nothing yet (a
// restart).
func (m *Module) hubJobState(ctx context.Context, sessionID, turnID string) (agents.JobFacts, bool) {
	var out agents.JobFacts
	known, ok := false, false
	m.jobs.mu.Lock()
	if t := m.jobs.m[sessionID]; t != nil {
		known = t.written != nil || t.asking != "" || t.endedTurn != ""
		switch {
		case t.asking == turnID && turnID != "":
			out, ok = agents.JobFacts{State: jobstate.Working, Tempo: jobstate.TempoActive}, true
		case t.written != nil && t.writtenTurn == turnID:
			out, ok = *t.written, true
		}
	}
	m.jobs.mu.Unlock()
	if ok || known || !m.layout.Valid() {
		return out, ok
	}
	// The file of a session this daemon wrote nothing for yet. An
	// overview asks for every such session, every time: the answer is
	// kept until the file changes (its size or its time), so a read
	// costs one stat (OWN-121).
	path := filepath.Join(m.layout.Job(runtimedir.SessionShort(sessionID)), "state.json")
	fi, err := os.Stat(path)
	if err != nil {
		return out, false
	}
	m.jobs.mu.Lock()
	if f, hit := m.jobs.files[sessionID]; hit && f.size == fi.Size() && f.mod.Equal(fi.ModTime()) {
		m.jobs.mu.Unlock()
		return f.facts, f.ok
	}
	m.jobs.mu.Unlock()
	out, ok = readJobFile(path)
	m.jobs.mu.Lock()
	if m.jobs.files == nil {
		m.jobs.files = map[string]jobFile{}
	}
	m.jobs.files[sessionID] = jobFile{size: fi.Size(), mod: fi.ModTime(), facts: out, ok: ok}
	m.jobs.mu.Unlock()
	return out, ok
}

// jobFile is what a state.json said when it had this size and time.
type jobFile struct {
	size  int64
	mod   time.Time
	facts agents.JobFacts
	ok    bool
}

// readJobFile reads the job state a state.json holds (ok false: none,
// or the working state of a turn that no longer runs).
func readJobFile(path string) (agents.JobFacts, bool) {
	var out agents.JobFacts
	b, err := os.ReadFile(path)
	if err != nil {
		return out, false
	}
	var st jobState
	if json.Unmarshal(b, &st) != nil || st.State == "" || (st.State == jobstate.Working && st.Tempo == jobstate.TempoActive) {
		return out, false
	}
	out = agents.JobFacts{State: st.State, Tempo: st.Tempo, Needs: st.Needs, Detail: st.Detail}
	if st.Output != nil {
		out.Result = st.Output.Result
	}
	return out, true
}

// jobEnded notes the end of turnID: a mid-turn result or a
// classification asked for an earlier epoch is dropped.
func (m *Module) jobEnded(sessionID, turnID string) {
	m.jobs.with(sessionID, func(t *jobTrack) {
		if t.endedTurn != turnID {
			t.endedTurn, t.verdict, t.asking, t.midDetail = turnID, nil, "", ""
			t.epoch++
		}
	})
}

// turnInput is the prompt of a turn ("" when it has none).
func (m *Module) turnInput(ctx context.Context, turnID string) string {
	var in string
	_ = m.db.QueryRowContext(ctx, `SELECT substr(input, 1, 2000) FROM turns WHERE id=?`, turnID).Scan(&in)
	return in
}

// emitJobState records session.job_state, the job state an ended turn
// was given (feature overview_working), off the writer's locks.
func (m *Module) emitJobState(sessionID, turnID string, j agents.JobFacts) {
	if m.ctx.Err() != nil {
		return
	}
	p := map[string]any{"turn_id": turnID, "state": j.State, "tempo": j.Tempo}
	for k, v := range map[string]string{"needs": j.Needs, "detail": j.Detail, "result": j.Result} {
		if v != "" {
			p[k] = v
		}
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		if err := m.app.Events().Durable(m.ctx, sessionID, event.SessionJobState, p); err != nil && m.ctx.Err() == nil {
			m.log.Warn("homestore: session.job_state", "session", sessionID, "err", err)
		}
	}()
}
