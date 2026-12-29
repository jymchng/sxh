package application

// Hub reads of the agents module: session.tree, session.overview and
// session.peers. Everything is derived from durable state (sessions,
// turns, approvals, interactions, messages, usage events) plus the live
// activity tap; usage is reported only when usage.recorded events exist.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/jobstate"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/teams"
)

// hubData is the cross-session state one hub read is built from.
type hubData struct {
	latest        map[string]sqlite.TurnBrief
	queuedTurns   map[string]int
	queuedMsgs    map[string]int
	interactions  map[string]int
	usage         map[string]sqlite.RunUsage
	lastEvent     map[string]time.Time
	runs          map[string]*sqlite.SubagentRun
	approvals     map[string]int
	approvalTool  map[string]string
	approvalSince map[string]time.Time
	approvalNeeds map[string]string
	attached      map[string][]string
	connected     func(clientID string) bool
	// shells: the latest user shell command of each session (shell_jobs.go).
	shells map[string]agents.ShellFacts
	// results: read the final text of completed turns (session.overview
	// only; the tree and the peers keep an empty activity when idle).
	results bool
	// intents: the first prompt of each session, on one line
	// (session.overview only).
	intents map[string]string
	// The agents view's reading of a session (session.overview only,
	// agents_hubstate.go): what its oldest pending prompt needs, its
	// live schedules, its busy background agents and teammates, the
	// prompt of its newest queued turn, and the job state source.
	needs     map[string]string
	crons     map[string]int
	busy      map[string]int
	queuedIn  map[string]string
	jobStates JobStateSource
	// What hubHistory read (agents_hubcache.go): the first prompt of
	// each session (session.overview's intents) and the final text of
	// the latest turns that completed, by turn id.
	firstPrompts map[string]string
	turnResults  map[string]string
	// shellSessions: the sessions with a running process or an active
	// monitor on record (session.overview only; nil: not read).
	shellSessions map[string]bool
}

// connectedClients counts the session's attached clients that are
// connected (all of them when no filter is set).
func (d *hubData) connectedClients(sessionID string) int {
	n := 0
	for _, c := range d.attached[sessionID] {
		if d.connected == nil || d.connected(c) {
			n++
		}
	}
	return n
}

// loadHubData reads the cross-session state of a hub read. all is every
// session of the daemon when the caller has listed them already (nil:
// listed here).
func (m *AgentsModule) loadHubData(ctx context.Context, all ...[]*session.Session) (*hubData, error) {
	r := m.s.db.SQL()
	d := &hubData{runs: map[string]*sqlite.SubagentRun{}, approvals: map[string]int{}, approvalTool: map[string]string{},
		approvalSince: map[string]time.Time{}, approvalNeeds: map[string]string{}}
	var err error
	var list []*session.Session
	if len(all) > 0 {
		list = all[0]
	} else if list, err = m.s.repos.Sessions.ListFilteredTx(ctx, r, sqlite.SessionFilter{}); err != nil {
		return nil, err
	}
	// The latest turn, the last event, the usage and the first prompt
	// of every session (agents_hubcache.go).
	if err = m.hubHistory(ctx, list, d); err != nil {
		return nil, err
	}
	if d.queuedTurns, err = m.runs.QueuedTurnCountsTx(ctx, r); err != nil {
		return nil, err
	}
	if d.queuedMsgs, err = m.msgs.PendingCountsTx(ctx, r); err != nil {
		return nil, err
	}
	if d.interactions, err = m.runs.PendingInteractionCountsTx(ctx, r); err != nil {
		return nil, err
	}
	if d.attached, err = m.runs.AttachedClientsTx(ctx, r); err != nil {
		return nil, err
	}
	runs, err := m.runs.AllRunsTx(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		d.runs[run.ChildSessionID] = run
	}
	if ws, werr := m.s.wsModule(); werr == nil && ws != nil {
		if d.shells, err = ws.shellJobs(ctx); err != nil {
			return nil, err
		}
	}
	pending, err := m.s.perms.List(ctx, "", string(permission.Pending))
	if err != nil {
		return nil, err
	}
	oldest := map[string]time.Time{}
	for _, p := range pending {
		d.approvals[p.SessionID]++
		if t, ok := oldest[p.SessionID]; !ok || p.CreatedAt.Before(t) {
			oldest[p.SessionID] = p.CreatedAt
			d.approvalTool[p.SessionID] = p.Tool
			d.approvalSince[p.SessionID] = p.CreatedAt
			d.approvalNeeds[p.SessionID] = jobstate.ApprovalNeeds(p.Tool, p.InputOrEmpty())
		}
	}
	return d, nil
}

// factsOf gathers the facts of one session.
func (m *AgentsModule) factsOf(ctx context.Context, s *session.Session, d *hubData) agents.Facts {
	kind := string(s.Kind)
	if kind == "" {
		kind = string(session.KindPrimary)
	}
	f := agents.Facts{
		SessionID: s.ID, Name: s.Name, NameSource: s.Metadata[session.MetaNameSource], WorkspacePath: s.WorkspacePath, Kind: kind,
		ParentSessionID: s.ParentSessionID, ParentTurnID: s.ParentTurnID, ParentCallID: s.ParentCallID,
		SessionStatus: s.Status.String(), CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
		PendingApprovals: d.approvals[s.ID], ApprovalTool: d.approvalTool[s.ID],
		PendingInteractions: d.interactions[s.ID], QueuedTurns: d.queuedTurns[s.ID],
		QueuedMessages: d.queuedMsgs[s.ID], LastEventAt: d.lastEvent[s.ID],
		AttachedClients: d.connectedClients(s.ID),
		Model:           s.Config[ConfigModel],
	}
	if name := movedAgentName(s); name != "" {
		f.Name, f.NameSource = name, "auto"
	}
	if cmds := session.HubCommands(s.Metadata); len(cmds) > 0 {
		f.PendingCommand = oneLine(cmds[0], intentMax)
	}
	if b, ok := d.latest[s.ID]; ok {
		f.TurnID, f.TurnStatus, f.TurnError = b.TurnID, b.Status, b.Error
		f.TurnErrorCode, f.TurnRetryable = b.ErrorCode, b.Retryable
		st := turn.Status(b.Status)
		f.ActiveTurn = st.Active() && s.CurrentTurnID == b.TurnID
		f.Respawning = f.ActiveTurn && m.s.Respawning(s.ID)
	}
	if b, ok := d.latest[s.ID]; ok && d.results && b.Status == string(turn.Completed) && !f.ActiveTurn {
		if text, ok := d.turnResults[b.TurnID]; ok {
			f.Result = text
		} else {
			f.Result = m.turnResult(ctx, b.TurnID)
		}
	}
	f.HubHolder = s.Metadata[session.MetaHubHolder] != ""
	f.BackgroundJob = backgroundJob(s)
	f.ShellJob = s.Metadata[session.MetaShellJob] != ""
	f.ClearedFrom = s.Metadata[session.MetaClearedFrom]
	if s.Metadata[session.MetaClearedTo] != "" {
		// Replaced by a /clear: listed again once it runs a turn after it
		// (a /resume of the old conversation).
		at, err := time.Parse(time.RFC3339Nano, s.Metadata[session.MetaClearedAt])
		b, ok := d.latest[s.ID]
		f.Cleared = err != nil || !ok || !b.CreatedAt.After(at)
	}
	if v := s.Metadata[session.MetaHubRemovedAt]; v != "" {
		// Removed from an agents view while attached: listed again once
		// it runs a turn after it (sxh --resume, then a prompt).
		at, err := time.Parse(time.RFC3339Nano, v)
		b, ok := d.latest[s.ID]
		f.Removed = err != nil || !ok || !b.CreatedAt.After(at)
	}
	f.Intent = d.intents[s.ID]
	if e := s.Metadata[session.MetaStartError]; e != "" && d.latest[s.ID].TurnID == "" && f.QueuedTurns == 0 && !f.ActiveTurn {
		if _, ran := d.shells[s.ID]; !ran {
			// `sxh --bg` refused the command line (OWN-050): failed
			// until the session runs something.
			f.StartError, f.StartPrompt = e, s.Metadata[session.MetaStartPrompt]
			if f.Intent == "" {
				f.Intent = oneLine(f.StartPrompt, intentMax)
			}
		}
	}
	if f.ActiveTurn && d.results {
		f.Prompt = m.turnPrompt(ctx, f.TurnID)
		f.Starting = m.jobStarting(ctx, s, f.TurnID)
	}
	if job, ok := d.shells[s.ID]; ok && !f.ActiveTurn && job.StartedAt.After(d.latest[s.ID].CreatedAt) {
		// The session's latest run is a user shell command: the row
		// follows it, and its output and end count as activity.
		job := job
		f.Shell = &job
		f.LastEventAt = maxTime(f.LastEventAt, maxTime(job.OutputAt, job.EndedAt))
	}
	if u, ok := d.usage[s.ID]; ok {
		uu := usageOf(u)
		f.Usage = &uu
	}
	if t, ok := d.approvalSince[s.ID]; ok {
		t := t
		f.ApprovalSince = &t
	}
	if run := d.runs[s.ID]; run != nil {
		f.Description, f.SubagentType, f.Background, f.RunStatus = run.Description, run.SubagentType, run.Background, run.Status
		if run.Model != "" {
			f.Model = run.Model
		}
		f.Foreground = run.Status == sqlite.RunRunning && m.isForeground(s.ID)
		if run.Status == sqlite.RunRunning && run.Background {
			f.Summary = m.summary(s.ID)
		}
		if run.Status != sqlite.RunRunning {
			f.RunEndedAt = run.CompletedAt
		} else if !f.ActiveTurn && f.QueuedTurns == 0 {
			f.Waiting = m.waitingOf(ctx, s.ID)
		}
	}
	if f.ActiveTurn {
		f.LiveActivity = m.liveActivity(s.ID)
		if b := d.latest[s.ID]; turn.Status(b.Status) == turn.Running && f.PendingApprovals+f.PendingInteractions == 0 {
			f.StalledSince = m.stalledSince(s.ID, f.LastEventAt, time.Now())
		}
	}
	if d.results {
		m.hubStateOf(ctx, s, d, &f)
	}
	return f
}

// backgroundJob reports a session started as a background job: session
// config background (the guard of `sxh --bg` and of an agents view's
// tasks), the metadata `sxh --bg` sets ("background"), or the mark of
// an agents view's task ("started_from").
func backgroundJob(s *session.Session) bool {
	return s.Config[ConfigBackground] == "true" || s.Metadata["background"] != "" || s.Metadata["started_from"] != ""
}

// movedAgentName is the name of a row for a session that was started in
// a terminal as an agent (`sxh --agent rev`) and has no name of its
// own yet: the agent's. Claude Code 2.1.358 names the job of such a
// session after its agent when it is moved to the agents view (live,
// captures cc-2.1.358/session-marks/agent-view.txt and the job's
// state.json: `name: rev`, `nameSource: auto`); sxh listed it by its
// prompt. A job started in the background (`--bg`, a task of the view)
// is named after its task instead, there and here. The agent is the one
// of the session's flag settings, as for the header's mark; `claude`,
// the agent of Claude Code's own view tasks, reads `sxh`.
func movedAgentName(s *session.Session) string {
	if src := s.Metadata[session.MetaNameSource]; strings.TrimSpace(s.Name) != "" && (src == "user" || src == "auto") {
		return ""
	}
	if s.Kind == session.KindSubagent || backgroundJob(s) {
		return ""
	}
	var flag struct {
		Agent string `json:"agent"`
	}
	if text := s.Config[ConfigSettings]; text == "" || json.Unmarshal([]byte(text), &flag) != nil {
		return ""
	}
	switch name := strings.TrimSpace(flag.Agent); name {
	case "claude":
		return "sxh"
	default:
		return name
	}
}

// intentMax bounds the intent and prompt texts of an overview row
// (bytes; Claude Code's namer reads 300 characters of the intent).
const intentMax = 400

// oneLine puts text on one line, cut to max bytes.
func oneLine(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > max {
		cut := max
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	return text
}

// turnPrompt is the prompt of a turn on one line ("" when it has none).
// A turn's input does not change, so it is read once per turn.
func (m *AgentsModule) turnPrompt(ctx context.Context, turnID string) string {
	if turnID == "" {
		return ""
	}
	m.mu.Lock()
	text, ok := m.prompts[turnID]
	m.mu.Unlock()
	if ok {
		return text
	}
	var input, sessionID, meta string
	if err := m.s.db.SQL().QueryRowContext(ctx, `SELECT substr(input, 1, 2000), session_id, metadata FROM turns WHERE id = ?`, turnID).Scan(&input, &sessionID, &meta); err != nil {
		return ""
	}
	text = oneLine(input, intentMax)
	if noticeTurn(input, meta) {
		// A turn nobody typed (a background task's notice, a message of
		// another session, a wake-up): Claude Code 2.1.358's row keeps
		// the text it had, the last answer, while such a turn runs
		// (live, 2026-12-28); sxh showed the raw <task-notification>.
		text = m.answerBefore(ctx, sessionID, turnID)
	}
	m.mu.Lock()
	if len(m.prompts) > 1024 {
		m.prompts = map[string]string{}
	}
	m.prompts[turnID] = text
	m.mu.Unlock()
	return text
}

// metaBackgroundFlag is the metadata key `sxh --bg` sets on the session
// it starts (internal/cli MetaBackground).
const metaBackgroundFlag = "background"

// jobStarting reports a background session in its first turn that has
// said and done nothing yet: Claude Code's job, whose state file reads
// `detail: "starting…"` from its creation until its first report
// (2.1.358, live: `claude --bg` on a request that does not answer; the
// row and the peek read `starting…`, where a reply to a job that
// already ran reads the reply's text). A turn that is past its start
// stays so, and is remembered. Only a session `--bg` started reads so:
// one started from the agents view is the job of another template there
// (`template: "claude"`, started with `--agent claude`), whose detail is
// its prompt from the first frame (2.1.358, live: `zwait one  zwait
// one` beside `zwait three  starting…` in one view).
func (m *AgentsModule) jobStarting(ctx context.Context, s *session.Session, turnID string) bool {
	if turnID == "" || !IsBackgroundSession(s) || s.Metadata[metaBackgroundFlag] == "" {
		return false
	}
	m.mu.Lock()
	begun := m.begun[turnID]
	m.mu.Unlock()
	if begun {
		return false
	}
	var earlier, said int
	err := m.s.db.SQL().QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM turns WHERE session_id = ?1 AND id <> ?2),
		(SELECT COUNT(*) FROM conversation_items WHERE session_id = ?1 AND type IN (?3, ?4))`,
		s.ID, turnID, string(conversation.AssistantMessage), string(conversation.ToolCall)).Scan(&earlier, &said)
	if err != nil {
		return false
	}
	if earlier == 0 && said == 0 {
		return true
	}
	m.mu.Lock()
	if m.begun == nil || len(m.begun) > 1024 {
		m.begun = map[string]bool{}
	}
	m.begun[turnID] = true
	m.mu.Unlock()
	return false
}

// noticeTurn reports a turn whose input is not a prompt of the user:
// its source says so, or its input is a notification frame.
func noticeTurn(input, meta string) bool {
	var md map[string]string
	_ = json.Unmarshal([]byte(meta), &md)
	switch md[turn.MetaSource] {
	case SourceMonitor, SourceSystem, SourceSubagent, SourceMessage:
		return true
	}
	in := strings.TrimSpace(input)
	return strings.HasPrefix(in, "<task-notification>") || strings.HasPrefix(in, "[SYSTEM NOTIFICATION")
}

// answerBefore is the session's last answer written before turn turnID
// began, on one line ("" when there is none).
func (m *AgentsModule) answerBefore(ctx context.Context, sessionID, turnID string) string {
	var raw string
	err := m.s.db.SQL().QueryRowContext(ctx,
		`SELECT content FROM conversation_items WHERE session_id = ? AND type = ? AND turn_id != ? ORDER BY seq DESC LIMIT 1`,
		sessionID, string(conversation.AssistantMessage), turnID).Scan(&raw)
	if err != nil {
		return ""
	}
	return resultLine(raw)
}

// resultMax bounds the result text of an overview row (bytes).
const resultMax = 400

// turnResult is the final assistant text of a completed turn on one line
// ("" when the turn wrote none): the activity of a finished session, as
// Claude Code's agents view shows a finished session's result. Completed
// turns do not change, so the text is read once per turn.
func (m *AgentsModule) turnResult(ctx context.Context, turnID string) string {
	m.mu.Lock()
	text, ok := m.results[turnID]
	m.mu.Unlock()
	if ok {
		return text
	}
	var raw string
	err := m.s.db.SQL().QueryRowContext(ctx,
		`SELECT content FROM conversation_items WHERE turn_id = ? AND type = ? ORDER BY seq DESC LIMIT 1`,
		turnID, string(conversation.AssistantMessage)).Scan(&raw)
	if err == nil {
		text = resultLine(raw)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "" // not cached: the next overview reads it again
	}
	m.mu.Lock()
	if len(m.results) > 4096 {
		m.results = map[string]string{}
	}
	m.results[turnID] = text
	m.mu.Unlock()
	return text
}

// resultLine is the text of an assistant message item on one line, cut
// to resultMax.
func resultLine(raw string) string {
	var c struct {
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(raw), &c) != nil {
		return ""
	}
	text := strings.Join(strings.Fields(c.Text), " ")
	if len(text) > resultMax {
		cut := resultMax
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	return text
}

// Tree returns the subagent tree rooted at sessionID.
func (m *AgentsModule) Tree(ctx context.Context, sessionID string) (*agents.Node, error) {
	root, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	desc, err := m.descendants(ctx, root.ID)
	if err != nil {
		return nil, err
	}
	d, err := m.loadHubData(ctx)
	if err != nil {
		return nil, err
	}
	nodes := []*agents.Node{agents.NodeOf(m.factsOf(ctx, root, d))}
	for _, s := range desc {
		nodes = append(nodes, agents.NodeOf(m.factsOf(ctx, s, d)))
	}
	return agents.BuildTree(root.ID, nodes), nil
}

// OverviewOptions filters session.overview.
type OverviewOptions struct {
	WorkspacePath   string
	IncludeArchived bool
	// Connected reports a client with a live connection: attached_clients
	// counts only those (attachments outlive a dropped connection so a
	// client can resume). nil counts every active attachment.
	Connected func(clientID string) bool
	// SessionIDs, when set, keeps only these sessions in the answer
	// (feature overview_session_ids). Their entries are the ones of the
	// full overview: the children counts cover every session.
	SessionIDs []string
}

// Overview returns every session with hub data, newest activity first.
func (m *AgentsModule) Overview(ctx context.Context, o OverviewOptions) ([]agents.OverviewEntry, error) {
	f := sqlite.SessionFilter{}
	if o.WorkspacePath != "" {
		p := o.WorkspacePath
		if abs, err := filepath.Abs(p); err == nil {
			p = filepath.Clean(abs)
		}
		f.WorkspacePath = p
	}
	list, err := m.s.repos.Sessions.ListFilteredTx(ctx, m.s.db.SQL(), f)
	if err != nil {
		return nil, err
	}
	var d *hubData
	if f.WorkspacePath == "" {
		d, err = m.loadHubData(ctx, list)
	} else {
		d, err = m.loadHubData(ctx)
	}
	if err != nil {
		return nil, err
	}
	d.connected, d.results = o.Connected, true
	d.intents = d.firstPrompts
	if err = m.loadHubState(ctx, list, d); err != nil {
		return nil, err
	}
	facts := make([]agents.Facts, 0, len(list))
	for _, s := range list {
		if s.Status == session.Archived && !o.IncludeArchived {
			continue
		}
		facts = append(facts, m.factsOf(ctx, s, d))
	}
	out := agents.BuildOverview(facts)
	if len(o.SessionIDs) > 0 {
		kept := out[:0]
		for _, e := range out {
			if slices.Contains(o.SessionIDs, e.SessionID) {
				kept = append(kept, e)
			}
		}
		out = kept
	}
	return out, nil
}

// Peer is one session the SendMessage tool of a session can address.
type Peer struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	// Handle is the session's messaging handle (configured, else a slug
	// of the title; "" when the title has no letters or digits).
	Handle string `json:"handle,omitempty"`
	// Ref is the session's short ref, set when another listed session
	// shares its handle or title: the model addresses it as
	// "<handle> [<ref>]" (Claude Code's `name [ref]`).
	Ref            string    `json:"ref,omitempty"`
	Workspace      string    `json:"workspace"`
	Relation       string    `json:"relation"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	Description    string    `json:"description,omitempty"`
	QueuedMessages int       `json:"queued_messages"`
	LastActivityAt time.Time `json:"last_activity_at"`
	// CreatedAt is when the session started; SubagentType a subagent's
	// type (feature peers_started: /list-agents' `started 5m ago` and
	// agent type).
	CreatedAt    time.Time `json:"created_at"`
	SubagentType string    `json:"subagent_type,omitempty"`
	// Teammate marks an agent-teams member and TeammateName is its name
	// on the team, the one SendMessage takes (feature peers_teammate:
	// /list-agents and ListAgents list it under "Teammates", as Claude
	// Code does). Its Status is "idle" between turns.
	Teammate     bool   `json:"teammate,omitempty"`
	TeammateName string `json:"teammate_name,omitempty"`
	// TeamLead marks the lead in a teammate's own listing (feature
	// peers_team_lead): TeammateName is then "team-lead" and JoinedAt
	// the lead's joinedAt of the team file. Claude Code lists it as the
	// team file's roster row (`[roster] · team-lead · team-lead ·
	// joined 5m ago`), not as another session.
	TeamLead bool       `json:"team_lead,omitempty"`
	JoinedAt *time.Time `json:"joined_at,omitempty"`
}

// Peers is the result of session.peers.
type Peers struct {
	Self     Peer   `json:"self"`
	Parent   *Peer  `json:"parent,omitempty"`
	Children []Peer `json:"children"`
	// Tree lists the other sessions of the tree (siblings, ancestors,
	// deeper descendants).
	Tree []Peer `json:"tree"`
	// Siblings lists the tree members that share this session's parent
	// (a subset of Tree, for clients that group by relation).
	Siblings []Peer `json:"siblings"`
	// Peers lists the other live sessions of the daemon, outside the
	// tree (relation "other"), most recently active first. Every live
	// session is addressable (owner decision D13).
	Peers []Peer `json:"peers"`
	// Sessions (scope "all" only) is kept for older clients and is now
	// always empty: no live session is outside what SendMessage reaches.
	Sessions []Peer `json:"sessions,omitempty"`
}

// Peers scopes.
const (
	PeersScopeAddressable = "addressable"
	PeersScopeAll         = "all"
)

// Peers returns the sessions a session's SendMessage tool can address
// (backs /peers and @ completion).
func (m *AgentsModule) Peers(ctx context.Context, sessionID string) (*Peers, error) {
	return m.PeersScoped(ctx, sessionID, PeersScopeAddressable)
}

// PeersScoped is Peers with a scope: addressable (default) or all (adds
// Sessions).
func (m *AgentsModule) PeersScoped(ctx context.Context, sessionID, scope string) (*Peers, error) {
	switch scope {
	case "", PeersScopeAddressable, PeersScopeAll:
	default:
		return nil, fmt.Errorf("%w: scope must be addressable or all", errInvalid)
	}
	self, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	cands, err := m.addressable(ctx, self)
	if err != nil {
		return nil, err
	}
	d, err := m.loadHubData(ctx)
	if err != nil {
		return nil, err
	}
	peerOf := func(s *session.Session, rel string) Peer {
		f := m.factsOf(ctx, s, d)
		p := Peer{
			SessionID: s.ID, Name: s.Name, Handle: handleOf(s), Workspace: s.WorkspacePath, Relation: rel, Kind: f.Kind, Status: f.AgentStatus(),
			Description: f.Description, QueuedMessages: f.QueuedMessages, LastActivityAt: maxTime(f.LastEventAt, f.UpdatedAt),
			CreatedAt: s.CreatedAt, SubagentType: s.Metadata["subagent_type"],
		}
		if v := s.Config[ConfigTeammate]; v != "" && s.Kind == session.KindSubagent {
			// A teammate's run lasts as long as it is on the team:
			// between turns it is idle (Claude Code: isIdle, else the
			// task's status).
			_, p.TeammateName, _ = strings.Cut(v, "/")
			p.Teammate = true
			if p.Status != agents.StatusFailed && p.Status != agents.StatusCancelled && !f.ActiveTurn && f.QueuedTurns == 0 && s.CurrentTurnID == "" {
				p.Status = agents.StatusIdle
			}
		}
		return p
	}
	out := &Peers{Self: peerOf(self, "self"), Children: []Peer{}, Tree: []Peer{}, Siblings: []Peer{}, Peers: []Peer{}}
	// A teammate's lead, as its team file has it.
	var lead *teams.Member
	if v := self.Config[ConfigTeammate]; v != "" && self.Kind == session.KindSubagent {
		team, _, _ := strings.Cut(v, "/")
		if cfg, err := m.teamStore().Load(team); err == nil {
			if mem, ok := cfg.Member(teams.LeadName); ok && cfg.LeadSessionID != "" {
				mem.SessionID = cfg.LeadSessionID
				lead = &mem
			}
		}
	}
	seen := map[string]bool{self.ID: true}
	for _, c := range cands {
		s, err := m.s.SessionGet(ctx, c.SessionID)
		if err != nil {
			continue
		}
		seen[s.ID] = true
		if c.Relation == messaging.RelationOther && m.factsOf(ctx, s, d).Cleared {
			// Left with /clear and not run since: Claude Code lists no
			// such session (2.1.358 live: /list-agents after a /clear
			// says `No subagents, teammates or other Claude sessions`),
			// its process has one conversation at a time.
			continue
		}
		p := peerOf(s, c.Relation)
		if lead != nil && s.ID == lead.SessionID {
			p.TeamLead, p.TeammateName = true, lead.Name
			if lead.JoinedAt > 0 {
				at := time.UnixMilli(lead.JoinedAt).UTC()
				p.JoinedAt = &at
			}
		}
		if c.Relation == messaging.RelationTree && self.ParentSessionID != "" && s.ParentSessionID == self.ParentSessionID {
			out.Siblings = append(out.Siblings, p)
		}
		switch c.Relation {
		case messaging.RelationParent:
			pp := p
			out.Parent = &pp
		case messaging.RelationChild:
			out.Children = append(out.Children, p)
		case messaging.RelationOther:
			out.Peers = append(out.Peers, p)
		default:
			out.Tree = append(out.Tree, p)
		}
	}
	if scope == PeersScopeAll {
		out.Sessions = []Peer{}
	}
	markRefs(out)
	return out, nil
}

// markRefs sets Ref on every listed session whose handle (or, without
// one, title) is shared by another listed session or by self.
func markRefs(p *Peers) {
	key := func(e *Peer) string {
		if e.Handle != "" {
			return "@" + e.Handle
		}
		return "t:" + strings.ToLower(e.Name)
	}
	rows := []*Peer{&p.Self}
	if p.Parent != nil {
		rows = append(rows, p.Parent)
	}
	for _, list := range [][]Peer{p.Children, p.Tree, p.Siblings, p.Peers} {
		for i := range list {
			rows = append(rows, &list[i])
		}
	}
	ids := map[string]map[string]bool{}
	for _, e := range rows {
		k := key(e)
		if ids[k] == nil {
			ids[k] = map[string]bool{}
		}
		ids[k][e.SessionID] = true
	}
	for _, e := range rows {
		// Self always: Claude Code 2.1.358 writes `This session:
		// ws-71 [1b2b3a]` with no other session listed.
		if len(ids[key(e)]) > 1 || e == &p.Self {
			e.Ref = messaging.Ref(e.SessionID)
		}
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// DefinitionView is one entry of agent.definitions.list (no system
// prompt).
type DefinitionView struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Tools          []string `json:"tools,omitempty"`
	Model          string   `json:"model,omitempty"`
	PermissionMode string   `json:"permission_mode,omitempty"`
	Color          string   `json:"color,omitempty"`
	Memory         string   `json:"memory,omitempty"`
	Source         string   `json:"source"`
	Path           string   `json:"path,omitempty"`
	// DisallowedTools and Warnings: see agents.Definition.
	DisallowedTools []string `json:"disallowed_tools,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

// DefinitionsList is the result of agent.definitions.list.
type DefinitionsList struct {
	Definitions      []DefinitionView    `json:"definitions"`
	Shadowed         []DefinitionView    `json:"shadowed"`
	Diagnostics      []agents.Diagnostic `json:"diagnostics"`
	WorkspaceTrusted bool                `json:"workspace_trusted"`
	ProjectSkipped   bool                `json:"project_skipped"`
	// DescriptionTokens estimates the tokens the custom (not built-in)
	// agents' "<type>: <description>" lines take in the Agent tool's
	// listing (Claude Code 2.1.337's Gg); past AgentDescriptionTokenLimit
	// clients warn at start.
	DescriptionTokens int `json:"description_tokens"`
}

// AgentDescriptionTokenLimit is Claude Code's limit on the custom agents'
// descriptions (Vg = 15000; its "large-agent-descriptions" notice).
const AgentDescriptionTokenLimit = 15000

// ListDefinitions returns the definitions of a session's workspace.
func (m *AgentsModule) ListDefinitions(ctx context.Context, sessionID string) (*DefinitionsList, error) {
	set, err := m.DefinitionsFor(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	view := func(d agents.Definition) DefinitionView {
		return DefinitionView{Name: d.Name, Description: strings.TrimSpace(d.Description), Tools: d.Tools, Model: d.Model,
			PermissionMode: d.PermissionMode, Color: d.Color, Memory: d.Memory, Source: d.Source, Path: d.Path,
			DisallowedTools: d.DisallowedTools, Warnings: d.Warnings}
	}
	out := &DefinitionsList{Definitions: []DefinitionView{}, Shadowed: []DefinitionView{}, Diagnostics: []agents.Diagnostic{},
		WorkspaceTrusted: set.WorkspaceTrusted, ProjectSkipped: set.ProjectSkipped}
	for _, d := range set.Definitions {
		out.Definitions = append(out.Definitions, view(d))
		if d.Source != agents.SourceBuiltin {
			out.DescriptionTokens += (len(d.Name+": "+strings.TrimSpace(d.Description)) + 3) / 4
		}
	}
	for _, d := range set.Shadowed {
		out.Shadowed = append(out.Shadowed, view(d))
	}
	out.Diagnostics = append(out.Diagnostics, set.Diagnostics...)
	return out, nil
}

// SessionSnapshot contributes to session.snapshot (it satisfies
// application.SessionSnapshotter structurally): `children`, the
// session's subagent subtree as session.tree nodes (absent when it has
// none), `queued_messages`, its undelivered message count, and for a
// subagent session `subagent_run`, the state of its run.
func (m *AgentsModule) SessionSnapshot(ctx context.Context, sessionID string) (map[string]any, error) {
	r := m.s.db.SQL()
	out := map[string]any{}
	n, err := m.msgs.PendingCountTx(ctx, r, sessionID)
	if err != nil {
		return nil, err
	}
	out["queued_messages"] = n
	if runs, err := m.runs.RunsByParentTx(ctx, r, sessionID); err == nil && len(runs) > 0 {
		root, err := m.Tree(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		out["children"] = root.Children
	}
	if run, err := m.runs.GetRunTx(ctx, r, sessionID); err == nil {
		out["subagent_run"] = map[string]any{
			"parent_session_id": run.ParentSessionID, "parent_call_id": run.ParentCallID,
			"description": run.Description, "subagent_type": run.SubagentType, "background": run.Background,
			"status": run.Status, "run": run.Runs, "stopped_by": run.StoppedBy,
		}
	}
	return out, nil
}
