package application

// Agent teams (AGENT-16, MSG-22): Claude Code 2.1.339's
// CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS. With teams on, an interactive
// main session is a team lead: its team is session-<id8>, and the Agent
// tool's `name` spawns a teammate, a subagent session of the lead that
// talks through mailboxes (internal/teams) instead of returning a
// result. Messages reach a member when its turn ends (or at once when
// it is idle), framed as <teammate-message>; a teammate that goes idle
// sends the lead an idle_notification. Shutdown and plan approval are
// structured SendMessage messages. Contract: docs/protocol/agents.md
// "Agent teams".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tasks"
	"github.com/sxh-io/sxh/internal/teams"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Session config keys of agent teams.
const (
	// ConfigAgentTeams ("true"/"false") turns agent teams on or off for
	// a main session (the client's --agent-teams or its
	// CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS); unset follows the daemon's
	// agents.agent_teams and the session's settings env.
	ConfigAgentTeams = "agent_teams"
	// ConfigTeammate is daemon-managed on a teammate's session:
	// "<team>/<name>".
	ConfigTeammate = "teammate"
)

// Events of agent teams (docs/protocol/agents.md "Agent teams").
const (
	// EventTeamUpdated is committed in the lead's log when the team's
	// config changes (created, a member joined or left).
	EventTeamUpdated = "team.updated"
	// EventTeamMessage is committed in the recipient's log when a
	// member's mailbox gets an entry.
	EventTeamMessage = "team.message"
)

// TriggerTeammateMessage marks the turn that delivers mailbox entries.
const TriggerTeammateMessage = "teammate_message"

// teamState is the agents module's agent-team state.
type teamState struct {
	once  sync.Once
	store *teams.Store

	mu sync.Mutex
	// peerNote: a teammate's last message of its turn to another
	// teammate ("[to <peer>] <summary>"), for its idle notification.
	peerNote map[string]string
	// shutdown: the pending shutdown request id of a teammate session.
	shutdown map[string]string
	// exiting: teammate sessions that approved their shutdown.
	exiting map[string]bool
	// planWait: the plan approval request a teammate session waits on
	// (agents_team_plans.go).
	planWait map[string]planWait
	// shownPlans: per lead session, the digest of each plan request it
	// received, by request id.
	shownPlans map[string]map[string]string
}

func (m *AgentsModule) teamStore() *teams.Store {
	m.team.once.Do(func() {
		m.team.store = teams.New(sxhhome.For(m.s.cfg.DataDir).Join(sxhhome.TeamsDir))
		m.team.peerNote = map[string]string{}
		m.team.shutdown = map[string]string{}
		m.team.exiting = map[string]bool{}
		m.team.planWait = map[string]planWait{}
		m.team.shownPlans = map[string]map[string]string{}
	})
	return m.team.store
}

// initTeams registers the agent-team hooks (called from Init).
func (m *AgentsModule) initTeams(s *Services) {
	s.RegisterConfigValidator(ConfigAgentTeams, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf("agent_teams: true or false")
	})
	s.OnEvent(event.SessionArchived, m.onTeamLeadGone)
	s.OnEvent(event.SessionTerminated, m.onTeamLeadGone)
	m.initTeamPlans(s)
}

// TeamsOn reports whether a session's tree has agent teams: never under
// -p (Claude Code: "not available in -p"); else the client's
// agent_teams, the daemon's agents.agent_teams, or
// CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS in the session's settings env.
func (m *AgentsModule) TeamsOn(ctx context.Context, sess *session.Session) bool {
	root := m.s.rootSession(ctx, sess)
	if root.Config[ConfigEntrypoint] == EntrypointHeadless {
		return false
	}
	return m.teamsAsked(ctx, root)
}

// teamsAsked reports whether agent teams are turned on for the session
// tree of root, print mode included (where TeamsOn is false).
func (m *AgentsModule) teamsAsked(ctx context.Context, root *session.Session) bool {
	switch root.Config[ConfigAgentTeams] {
	case "true":
		return true
	case "false":
		return false
	}
	if m.s.cfg.Agents.AgentTeams {
		return true
	}
	v, set := envBool(m.s.sessionLookup(ctx, root), "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS")
	return set && v
}

// teamRef is a session's place in a team.
type teamRef struct {
	team, name, color string
	lead              bool
	sessionID         string
	cfg               *teams.Config
}

// memberOf returns the team member a session is: a teammate (its
// ConfigTeammate) or the lead (a main session with teams on, whose team
// exists).
func (m *AgentsModule) memberOf(ctx context.Context, sess *session.Session) (teamRef, bool) {
	if v := sess.Config[ConfigTeammate]; v != "" {
		team, name, _ := strings.Cut(v, "/")
		cfg, err := m.teamStore().Load(team)
		if err != nil {
			return teamRef{}, false
		}
		mem, ok := cfg.Member(name)
		if !ok || mem.SessionID != sess.ID {
			return teamRef{team: team, name: name, sessionID: sess.ID, cfg: cfg}, false
		}
		return teamRef{team: team, name: name, color: mem.Color, sessionID: sess.ID, cfg: cfg}, true
	}
	if sess.Kind == session.KindSubagent || !m.TeamsOn(ctx, sess) {
		return teamRef{}, false
	}
	cfg, err := m.teamStore().Load(teams.Name(sess.ID))
	if err != nil {
		return teamRef{}, false
	}
	return teamRef{team: cfg.Name, name: teams.LeadName, lead: true, sessionID: sess.ID, cfg: cfg}, true
}

// TeammateOf reports the team and name of a teammate session (the
// TeammateIdle hook's input).
func (m *AgentsModule) TeammateOf(ctx context.Context, sessionID string) (team, name string, ok bool) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || sess.Config[ConfigTeammate] == "" {
		return "", "", false
	}
	team, name, _ = strings.Cut(sess.Config[ConfigTeammate], "/")
	return team, name, true
}

// IsTeammate reports whether a session is a teammate.
func (m *AgentsModule) IsTeammate(ctx context.Context, sessionID string) bool {
	_, _, ok := m.TeammateOf(ctx, sessionID)
	return ok
}

// ensureTeam creates the team of a lead session (Claude Code writes the
// team config, and the task list directory, when such a session
// starts).
func (m *AgentsModule) ensureTeam(ctx context.Context, lead *session.Session) (*teams.Config, error) {
	store := m.teamStore()
	if cfg, err := store.Load(teams.Name(lead.ID)); err == nil {
		return cfg, nil
	}
	cfg, err := store.Ensure(lead.ID, lead.WorkspacePath, time.Now())
	if err != nil {
		return nil, err
	}
	if tm := m.s.tasksMod(); tm != nil {
		_ = os.MkdirAll(tm.store.Dir(cfg.Name), 0o700)
	}
	m.teamUpdated(ctx, cfg)
	return cfg, nil
}

// teamUpdated publishes the team's config in the lead's log.
func (m *AgentsModule) teamUpdated(ctx context.Context, cfg *teams.Config) {
	members := make([]map[string]any, 0, len(cfg.Members))
	for _, mem := range cfg.Members {
		members = append(members, map[string]any{"name": mem.Name, "agent_id": mem.AgentID, "agent_type": mem.AgentType,
			"color": mem.Color, "session_id": mem.SessionID, "model": mem.Model})
	}
	if err := m.s.events.Durable(ctx, cfg.LeadSessionID, EventTeamUpdated, map[string]any{
		"team_name": cfg.Name, "lead_session_id": cfg.LeadSessionID, "members": members,
		"config_path": m.teamStore().Dir(cfg.Name) + "/config.json",
	}); err != nil {
		m.s.log.Warn("teams: team.updated", "team", cfg.Name, "err", err)
	}
}

// TeamOf returns the team of a session (lead or teammate) for
// team.get.
func (m *AgentsModule) TeamOf(ctx context.Context, sessionID string) (*teams.Config, string, error) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, "", err
	}
	ref, ok := m.memberOf(ctx, sess)
	if !ok {
		return nil, "", fmt.Errorf("%w: session %s is not in an agent team", errInvalid, sessionID)
	}
	return ref.cfg, ref.name, nil
}

// onTeamTurnStart creates the lead's team when its session starts
// working with teams on.
func (m *AgentsModule) onTeamTurnStart(ctx context.Context, sessionID string) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || sess.Kind == session.KindSubagent || !m.TeamsOn(ctx, sess) {
		if err == nil && sess.Kind == session.KindSubagent && sess.Config[ConfigTeammate] != "" {
			m.team.mu.Lock()
			delete(m.team.peerNote, sessionID)
			m.team.mu.Unlock()
		}
		return
	}
	if _, err := m.ensureTeam(ctx, sess); err != nil {
		m.s.log.Warn("teams: create team", "session", sessionID, "err", err)
	}
}

// onTeamLeadGone removes the team of a lead session that ended (Claude
// Code removes the team config when its session ends; the task list
// stays).
func (m *AgentsModule) onTeamLeadGone(ctx context.Context, env events.Envelope) {
	store := m.teamStore()
	team := teams.Name(env.SessionID)
	cfg, err := store.Load(team)
	if err != nil || cfg.LeadSessionID != env.SessionID {
		return
	}
	if err := store.Delete(team); err != nil {
		m.s.log.Warn("teams: remove team", "team", team, "err", err)
	}
	m.team.mu.Lock()
	delete(m.team.shownPlans, env.SessionID)
	for _, mem := range cfg.Members {
		delete(m.team.planWait, mem.SessionID)
	}
	m.team.mu.Unlock()
}

// teamTaskList is the task list of a session in a team: the team's
// (Claude Code: tasks/session-<id8>/).
func (m *AgentsModule) teamTaskList(ctx context.Context, sess *session.Session) (string, bool) {
	if v := sess.Config[ConfigTeammate]; v != "" {
		team, _, _ := strings.Cut(v, "/")
		return team, true
	}
	root := m.s.rootSession(ctx, sess)
	if !m.TeamsOn(ctx, root) {
		return "", false
	}
	return teams.Name(root.ID), true
}

// ---- spawning ----

// teammateCall applies the limits of a teammate's own Agent call
// (Claude Code: a flat roster, synchronous subagents only). It returns
// a refusal text, or "" with req adjusted.
func (m *AgentsModule) teammateCall(parent *session.Session, req *builtin.TaskRequest) string {
	if parent.Config[ConfigTeammate] == "" || !req.AgentTool {
		return ""
	}
	if req.Name != "" {
		return teams.NestedTeammate
	}
	if req.RunInBackground != nil && *req.RunInBackground {
		return teams.NoBackground
	}
	req.Background = false
	return ""
}

// teammateSpawn reports whether an Agent call spawns a teammate: the
// call names one, the caller is the lead, teams are on.
func (m *AgentsModule) teammateSpawn(ctx context.Context, parent *session.Session, req builtin.TaskRequest, fork bool) bool {
	return req.AgentTool && req.Name != "" && !fork && parent.Kind != session.KindSubagent && m.TeamsOn(ctx, parent)
}

// teammatePrompt is the appendix of a teammate's system prompt: Claude
// Code's "# Agent Teammate Communication", the agent definition's own
// prompt (custom agents), the rule on messages and the subagent notes.
func teammatePrompt(def agents.Definition) string {
	parts := []string{teams.Addendum}
	if def.Source != agents.SourceBuiltin {
		if p := strings.TrimSpace(def.SystemPrompt); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(append(parts, ccprompt.SubagentMessages, ccprompt.SubagentNotes+"\n- "+ccprompt.Privacy), "\n\n")
}

// prepareTeammate turns a subagent spawn into a teammate's: the team
// exists, the name is valid and its config keys are set. It returns
// the team config and the teammate's colour.
func (m *AgentsModule) prepareTeammate(ctx context.Context, lead *session.Session, def agents.Definition, name string, cfg map[string]string) (*teams.Config, string, error) {
	if !teams.NamePattern.MatchString(name) {
		return nil, "", fmt.Errorf("InputValidationError: Agent failed: the parameter `name` %q does not match ^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$", name)
	}
	if name == teams.LeadName {
		return nil, "", fmt.Errorf("%q is the team lead's name; give the teammate another name", name)
	}
	team, err := m.ensureTeam(ctx, lead)
	if err != nil {
		return nil, "", err
	}
	color := team.NextColor()
	if old, ok := team.Member(name); ok && old.Color != "" {
		color = old.Color // a newer teammate takes the name (latest wins)
	}
	delete(cfg, ConfigAgentPrompt)
	delete(cfg, ConfigSystemPrompt)
	cfg[ConfigAppendSystemPrompt] = teammatePrompt(def)
	cfg[ConfigTeammate] = team.Name + "/" + name
	// A new teammate starts in the lead's mode; dontAsk becomes manual
	// (Claude Code). A lead in plan mode spawns a teammate that must
	// plan first (planModeRequired: agents_team_plans.go).
	if cfg[ConfigPermissionMode] == "dontAsk" {
		cfg[ConfigPermissionMode] = PermissionModeDefault
	}
	if m.planModeRequired(ctx, lead) {
		cfg[ConfigPermissionMode] = string(permissions.ModePlan)
	}
	// From here it follows the lead's mode (agents_team_mode.go).
	m.spawnTeammateMode(ctx, lead, cfg)
	return team, color, nil
}

// joinTeam records a spawned teammate in the team config.
func (m *AgentsModule) joinTeam(ctx context.Context, team *teams.Config, child *session.Session, def agents.Definition, name, color, model string, planRequired bool) {
	m.team.mu.Lock()
	delete(m.team.planWait, child.ID)
	m.team.mu.Unlock()
	cfg, err := m.teamStore().AddMember(team.Name, teams.Member{
		AgentID: teams.AgentID(name, team.Name), Name: name, AgentType: def.Name, Color: color,
		JoinedAt: time.Now().UnixMilli(), TmuxPaneID: teams.PaneInProcess, Model: model, PlanModeRequired: &planRequired,
		CWD: child.WorkspacePath, Subscriptions: []string{}, BackendType: teams.BackendInProces, SessionID: child.ID,
	})
	if err != nil {
		m.s.log.Warn("teams: add member", "team", team.Name, "name", name, "err", err)
		return
	}
	m.teamUpdated(ctx, cfg)
}

// ---- idle notifications ----

// teammateIdle tells the lead that a teammate's turn ended (Claude
// Code's idle_notification, with the turn's final answer or its
// error). It reports whether the session is a teammate (whose end
// sends no task notification).
func (m *AgentsModule) teammateIdle(ctx context.Context, childID string, tr *turn.Turn, status, errText string) bool {
	sess, err := m.s.SessionGet(ctx, childID)
	if err != nil || sess.Config[ConfigTeammate] == "" {
		return false
	}
	m.team.mu.Lock()
	note := m.team.peerNote[childID]
	delete(m.team.peerNote, childID)
	exiting := m.team.exiting[childID]
	m.team.mu.Unlock()
	ref, ok := m.memberOf(ctx, sess)
	if !ok || exiting {
		return true // shut down: no longer on the team
	}
	failure := ""
	switch status {
	case agents.StatusCompleted:
	case agents.StatusFailed:
		failure = errText
		if apiErr, _ := agentAPIError(tr); apiErr != "" {
			failure = apiErr
		}
	default:
		// A person interrupted its work: it is back to idle, and says so
		// without a result (Claude Code: idleReason "interrupted").
		if err := m.teamDeliver(ctx, ref.cfg, ref.name, ref.color, teams.LeadName, "", teams.IdleInterrupted(ref.name, time.Now(), note)); err != nil {
			m.s.log.Warn("teams: idle notification", "team", ref.team, "teammate", ref.name, "err", err)
		}
		return true
	}
	result := agents.SanitizeReport(strings.TrimSpace(tr.Result))
	text := teams.IdleNotification(ref.name, time.Now(), note, result, failure)
	if err := m.teamDeliver(ctx, ref.cfg, ref.name, ref.color, teams.LeadName, "", text); err != nil {
		m.s.log.Warn("teams: idle notification", "team", ref.team, "teammate", ref.name, "err", err)
	}
	return true
}

// ---- mailboxes ----

// teamDeliver writes an entry to a member's mailbox and wakes the member
// when it is idle.
func (m *AgentsModule) teamDeliver(ctx context.Context, cfg *teams.Config, from, color, to, summary, text string) error {
	target, ok := cfg.Member(to)
	if !ok {
		return fmt.Errorf("teams: no member %q", to)
	}
	e := teams.NewEntry(from, color, summary, text, time.Now())
	if err := m.teamStore().Append(cfg.Name, to, e); err != nil {
		return err
	}
	if target.SessionID != "" {
		if err := m.s.events.Durable(ctx, target.SessionID, EventTeamMessage, map[string]any{
			"team_name": cfg.Name, "from": from, "to": to, "msg_id": e.MsgID, "summary": summary,
			"preview": messaging.Preview(text), "color": color,
		}); err != nil {
			m.s.log.Warn("teams: team.message", "team", cfg.Name, "err", err)
		}
		sid := target.SessionID
		m.goAsync(func(actx context.Context) { m.teamDrain(actx, sid) })
	}
	return nil
}

// teamDrain delivers a member's unread mailbox entries as one turn of
// its session when the session is idle; a busy member reads them when
// its turn ends (Claude Code: "If <name> is busy, it will not see this
// message until its current turn ends").
func (m *AgentsModule) teamDrain(ctx context.Context, sessionID string) {
	if m.s.ShuttingDown() {
		return
	}
	l := m.wakeLock(sessionID)
	l.Lock()
	defer l.Unlock()
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || sess.Status == session.Paused || sess.Status.Terminal() || sess.Closed() || m.activeTurnOf(ctx, sess) != nil {
		return
	}
	if q, err := m.s.repos.Turns.QueuedBySessionTx(ctx, m.s.db.SQL(), sessionID); err != nil || len(q) > 0 {
		return
	}
	ref, ok := m.memberOf(ctx, sess)
	if !ok {
		return
	}
	m.team.mu.Lock()
	exiting := m.team.exiting[sessionID]
	m.team.mu.Unlock()
	if exiting {
		return
	}
	entries, err := m.teamStore().TakeUnread(ref.team, ref.name)
	if err != nil || len(entries) == 0 {
		return
	}
	// A teammate_terminated notice is its own delivery when other mail
	// came before it (Claude Code queues it behind the batch that holds
	// the approval): the rest waits for the end of this turn.
	if ref.lead {
		for i, e := range entries {
			if i > 0 && e.From == teams.SystemName && teams.IsTeammateTerminated(e.Text) {
				for _, later := range entries[i:] {
					_ = m.teamStore().Append(ref.team, ref.name, later)
				}
				entries = entries[:i]
				break
			}
		}
	}
	blocks := make([]string, 0, len(entries))
	for _, e := range entries {
		if p, ok := teams.ParseProtocol(e.Text); ok && !ref.lead {
			switch p.Type {
			case "shutdown_request":
				m.team.mu.Lock()
				m.team.shutdown[sessionID] = p.RequestID
				m.team.mu.Unlock()
			case "plan_approval_request", "plan_approval_response":
				// The lead's answer to this teammate's plan becomes
				// "[Plan Approved] …" or "[Plan Rejected] …"; any other
				// such frame is dropped (agents_team_plans.go).
				verdict, ok := m.teammatePlanMail(ctx, sessionID, e, p)
				if !ok {
					continue
				}
				e.Text = verdict
			}
		}
		blocks = append(blocks, teams.EntryEnvelope(e))
	}
	if len(blocks) == 0 {
		return
	}
	text := strings.Join(blocks, "\n\n")
	if ref.lead {
		text = messaging.PeerFrame(text)
	}
	meta := map[string]string{MetaTrigger: TriggerTeammateMessage, "team_name": ref.team, "from": entries[0].From}
	if _, err := m.s.EnqueueInput(ctx, sessionID, text, SourceMessage, meta); err != nil {
		m.s.log.Warn("teams: deliver", "session", sessionID, "err", err)
		// Put them back for the next try.
		for _, e := range entries {
			_ = m.teamStore().Append(ref.team, ref.name, e)
		}
	}
}

// onTeamTurnEnded delivers what arrived while a member worked.
func (m *AgentsModule) onTeamTurnEnded(ctx context.Context, env events.Envelope) {
	sess, err := m.s.SessionGet(ctx, env.SessionID)
	if err != nil {
		return
	}
	if sess.Config[ConfigTeammate] == "" && (sess.Kind == session.KindSubagent || !m.TeamsOn(ctx, sess)) {
		return
	}
	sid := env.SessionID
	m.goAsync(func(actx context.Context) { m.teamDrain(actx, sid) })
}

// ---- SendMessage ----

// teamSendFromTool handles a SendMessage call between members of a team
// (Claude Code's mailbox path) and the structured protocol messages. It
// reports false when the call is not a team message (the inter-session
// messaging path takes it).
func (m *AgentsModule) teamSendFromTool(ctx context.Context, from *session.Session, req builtin.SendRequest) (tools.Result, bool) {
	// Only the harness writes protocol frames: a plain-text message that
	// is one is refused, with or without a team (Claude Code's
	// validateInput).
	if len(req.Structured) == 0 {
		if refusal := teams.FrameRefusal(req.Text); refusal != "" {
			return tools.Result{Output: toolUseError(refusal), IsError: true}, true
		}
	}
	ref, member := m.memberOf(ctx, from)
	if !member {
		if len(req.Structured) > 0 {
			if root := m.s.rootSession(ctx, from); root.Config[ConfigEntrypoint] == EntrypointHeadless && m.teamsAsked(ctx, root) {
				return m.teamProtocolPrint(req), true
			}
			return tools.Result{Output: teams.ProtocolOff, IsError: true}, true
		}
		return tools.Result{}, false
	}
	to := strings.TrimPrefix(strings.TrimSpace(req.To), "@")
	if to == "main" && !ref.lead {
		to = teams.LeadName
	}
	target, ok := ref.cfg.Member(to)
	if len(req.Structured) > 0 {
		return m.teamProtocol(ctx, ref, from, to, target, ok, req), true
	}
	if !ok || to == ref.name {
		return tools.Result{}, false
	}
	text := req.Text
	if err := m.teamDeliver(ctx, ref.cfg, ref.name, ref.color, to, strings.TrimSpace(req.Summary), text); err != nil {
		return tools.Result{Output: "message refused: " + err.Error(), IsError: true}, true
	}
	if !ref.lead && to != teams.LeadName {
		note := "[to " + to + "]"
		if s := strings.TrimSpace(req.Summary); s != "" {
			note += " " + s
		}
		m.team.mu.Lock()
		m.team.peerNote[from.ID] = note
		m.team.mu.Unlock()
	}
	targetColor := target.Color
	if to == teams.LeadName {
		targetColor = teams.LeadColor
	}
	msgID := teams.UUID()
	routing := teams.Routing{Sender: ref.name, SenderColor: ref.color, Target: "@" + to, TargetColor: targetColor,
		Summary: strings.TrimSpace(req.Summary), Content: teams.RoutingContent(text)}
	return tools.Result{Output: teams.SendResult(to, msgID, routing), Data: map[string]any{
		"team_name": ref.team, "to": to, "to_session_id": target.SessionID, "routing": routing, "outcome": "mailbox",
	}}, true
}

// toolUseError wraps the text of an input Claude Code's validateInput
// refuses.
func toolUseError(text string) string { return "<tool_use_error>" + text + "</tool_use_error>" }

// PrintTeam is the team a print run's protocol messages go to: no team
// exists there, and Claude Code 2.1.358 writes them to
// teams/default/inboxes/<to>.json, which nothing reads.
const PrintTeam = "default"

// teamProtocolPrint answers a structured message in a print run with
// agent teams turned on, where no teammate can exist (Claude Code
// 2.1.358, auto-teams): a shutdown request is written to the inbox of
// whatever name it has, and the answers are refused as they are for a
// session that is no teammate.
func (m *AgentsModule) teamProtocolPrint(req builtin.SendRequest) tools.Result {
	var p struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Approve   *bool  `json:"approve"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(req.Structured, &p); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}
	}
	to := strings.TrimPrefix(strings.TrimSpace(req.To), "@")
	approve := p.Approve != nil && *p.Approve
	now := time.Now()
	switch p.Type {
	case "shutdown_request":
		if to == "main" {
			return tools.Result{Output: teams.Result(false, fmt.Sprintf(teams.NotReachable, to))}
		}
		id := teams.ShutdownRequestID(to, now)
		e := teams.NewEntry(teams.LeadName, "", "", teams.ShutdownRequest(id, p.Reason, now), now)
		if err := m.teamStore().Append(PrintTeam, to, e); err != nil {
			return tools.Result{Output: "message refused: " + err.Error(), IsError: true}
		}
		return tools.Result{Output: teams.Result(true, fmt.Sprintf(teams.ShutdownRequestSent, to, id), "request_id", id, "target", to),
			Data: map[string]any{"team_name": PrintTeam, "to": to, "request_id": id}}
	case "shutdown_response":
		switch {
		case to != teams.LeadName:
			return tools.Result{Output: toolUseError(teams.ShutdownToLead), IsError: true}
		case !approve && strings.TrimSpace(p.Reason) == "":
			return tools.Result{Output: toolUseError(teams.ShutdownReasonRequired), IsError: true}
		}
		return tools.Result{Output: teams.Result(false, teams.ShutdownNotTeammate)}
	case "plan_approval_response":
		if approve {
			return tools.Result{Output: teams.PlanApproveLead, IsError: true}
		}
		return tools.Result{Output: teams.PlanRejectLead, IsError: true}
	}
	return tools.Result{Output: teams.ProtocolOff, IsError: true}
}

// teamProtocol handles shutdown_request, shutdown_response and
// plan_approval_response.
func (m *AgentsModule) teamProtocol(ctx context.Context, ref teamRef, from *session.Session, to string, target teams.Member, known bool, req builtin.SendRequest) tools.Result {
	var p struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Approve   *bool  `json:"approve"`
		Reason    string `json:"reason"`
		Feedback  string `json:"feedback"`
	}
	if err := json.Unmarshal(req.Structured, &p); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}
	}
	now := time.Now()
	errResult := func(text string) tools.Result { return tools.Result{Output: text, IsError: true} }
	switch p.Type {
	case "shutdown_request":
		if !known || to == ref.name {
			return errResult(fmt.Sprintf(teams.UnknownMember, to, ref.team))
		}
		id := teams.ShutdownRequestID(to, now)
		frame := teams.ShutdownRequest(id, p.Reason, now)
		if err := m.teamDeliver(ctx, ref.cfg, ref.name, "", to, "", frame); err != nil {
			return errResult("message refused: " + err.Error())
		}
		return tools.Result{Output: teams.Result(true, fmt.Sprintf(teams.ShutdownRequestSent, to, id), "request_id", id, "target", to),
			Data: map[string]any{"team_name": ref.team, "to": to, "request_id": id, "to_session_id": target.SessionID}}
	case "shutdown_response":
		if ref.lead {
			return tools.Result{Output: teams.Result(false, teams.ShutdownNotTeammate)}
		}
		if to != teams.LeadName {
			return errResult(teams.ShutdownToLead)
		}
		m.team.mu.Lock()
		pending := m.team.shutdown[from.ID]
		m.team.mu.Unlock()
		if p.RequestID == "" || p.RequestID != pending {
			return tools.Result{Output: teams.Result(false, teams.ShutdownUnknownRequest, "request_id", p.RequestID)}
		}
		approve := p.Approve != nil && *p.Approve
		if !approve && strings.TrimSpace(p.Reason) == "" {
			return errResult(teams.ShutdownReasonRequired)
		}
		if err := m.teamDeliver(ctx, ref.cfg, ref.name, ref.color, teams.LeadName, "", teams.ShutdownAnswer(approve, p.RequestID, ref.name, p.Reason, now)); err != nil {
			return errResult("The confirmation could not be written to team-lead's inbox.")
		}
		m.team.mu.Lock()
		delete(m.team.shutdown, from.ID)
		if approve {
			m.team.exiting[from.ID] = true
		}
		m.team.mu.Unlock()
		if !approve {
			return tools.Result{Output: teams.Result(true, fmt.Sprintf(teams.ShutdownRejected, p.Reason), "request_id", p.RequestID)}
		}
		if cfg, err := m.teamStore().RemoveMember(ref.team, ref.name); err == nil {
			m.teamUpdated(ctx, cfg)
			m.teammateLeft(ctx, cfg, ref)
		}
		m.exitTeammate(ctx, from.ID)
		return tools.Result{Output: teams.Result(true, fmt.Sprintf(teams.ShutdownApproved, ref.name), "request_id", p.RequestID),
			Data: map[string]any{"team_name": ref.team, "shutdown": true}}
	case "plan_approval_response":
		return m.teamPlanResponse(ctx, ref, from, to, known, p.RequestID, p.Approve != nil && *p.Approve, p.Feedback)
	}
	return errResult("message text must not be a teammate protocol frame (permission/mode/plan/shutdown JSON): send plain text")
}

// teammateLeft is the lead's side of an approved shutdown (Claude
// Code's InboxPoller, mBn): the teammate's open tasks go back to the
// list (no owner, pending), and the lead is sent, from "system", a
// teammate_terminated notice that names them. cfg is the team without
// the teammate.
func (m *AgentsModule) teammateLeft(ctx context.Context, cfg *teams.Config, ref teamRef) {
	var back []teams.TaskRef
	if lead, err := m.s.SessionGet(ctx, cfg.LeadSessionID); err == nil {
		if tm := m.s.tasksMod(); tm != nil {
			for _, t := range tm.store.Unassign(tm.taskListID(ctx, lead), teams.AgentID(ref.name, ref.team), ref.name) {
				back = append(back, teams.TaskRef{ID: t.ID, Subject: t.Subject})
			}
		}
	}
	frame := teams.TeammateTerminated(teams.TerminatedMessage(ref.name, false, back))
	if err := m.teamDeliver(ctx, cfg, teams.SystemName, "", teams.LeadName, "", frame); err != nil {
		m.s.log.Warn("teams: teammate_terminated", "team", cfg.Name, "err", err)
	}
}

// FeatureTeammateLeft is advertised in runtime.capabilities: agent.cancel
// takes a teammate, idle or working, off its team, and the
// subagent.completed of a teammate that left carries left_team and
// stopped_by.
const FeatureTeammateLeft = "teammate_left"

// StoppedByShutdown is subagent.completed's stopped_by of a teammate
// that approved its shutdown.
const StoppedByShutdown = "shutdown"

// teammateLeaving reports a teammate session that left its team (a
// stop or an approved shutdown) and whose turn is ending.
func (m *AgentsModule) teammateLeaving(sessionID string) bool {
	m.teamStore()
	m.team.mu.Lock()
	defer m.team.mu.Unlock()
	return m.team.exiting[sessionID]
}

// teammateStopped takes a teammate that is being stopped off its team
// (Claude Code 2.1.337, bundle ONr, the kill of an in-process teammate:
// its task ends "killed", it leaves the lead's roster and the team
// file's members). Unlike an approved shutdown, nothing is written to
// the lead's mailbox and its tasks keep their owner: Claude Code gives
// tasks back (Fxt) only on a shutdown approval and when a session team
// moves. It reports whether the session was on a team.
func (m *AgentsModule) teammateStopped(ctx context.Context, sess *session.Session) bool {
	if sess.Config[ConfigTeammate] == "" {
		return false
	}
	ref, ok := m.memberOf(ctx, sess)
	if !ok || ref.lead {
		return false
	}
	m.team.mu.Lock()
	m.team.exiting[sess.ID] = true
	delete(m.team.planWait, sess.ID)
	delete(m.team.shutdown, sess.ID)
	delete(m.team.peerNote, sess.ID)
	m.team.mu.Unlock()
	cfg, err := m.teamStore().RemoveMember(ref.team, ref.name)
	if err != nil {
		m.s.log.Warn("teams: remove a stopped teammate", "team", ref.team, "teammate", ref.name, "err", err)
		return false
	}
	m.planWaitChanged(ctx, sess, "")
	m.teamUpdated(ctx, cfg)
	return true
}

// endIdleTeammate records the stop of a teammate that was between
// turns: its run, which had completed, ends cancelled for its clients
// (subagent.completed with left_team and stopped_by in the lead's log).
func (m *AgentsModule) endIdleTeammate(ctx context.Context, run *sqlite.SubagentRun, by string) error {
	now := time.Now().UTC()
	_, err := m.s.events.Commit(ctx, run.ParentSessionID, func(tx *sqlTx) error {
		return m.runs.SetRunStoppedByTx(ctx, tx, run.ChildSessionID, by)
	}, NewEvent(event.SubagentCompleted, map[string]any{
		"child_session_id": run.ChildSessionID, "call_id": run.ParentCallID, "child_turn_id": run.ChildTurnID,
		"status": agents.StatusCancelled, "result_preview": "", "background": run.Background,
		"duration_ms": now.Sub(run.StartedAt).Milliseconds(), "run": run.Runs, "stopped_by": by, "left_team": true,
	}))
	if err == nil {
		m.signalWaiters(run.ChildSessionID)
	}
	return err
}

// teamCaller is the team member a task tool call runs for: its name,
// whether it is a teammate, and whether it is in a team at all.
func (m *AgentsModule) teamCaller(ctx context.Context, sess *session.Session) (name string, teammate, ok bool) {
	if id := callSessionID(ctx); id != "" && id != sess.ID {
		if other, err := m.s.SessionGet(ctx, id); err == nil {
			sess = other
		}
	}
	ref, member := m.taskMember(ctx, sess)
	if !member {
		return "", false, false
	}
	return ref.name, !ref.lead, true
}

// taskMember is the member a task tool call counts for: the session's
// own, or, for a plain subagent of a member, the lead (Claude Code
// names "team-lead" when the caller has no team name).
func (m *AgentsModule) taskMember(ctx context.Context, sess *session.Session) (teamRef, bool) {
	if ref, ok := m.memberOf(ctx, sess); ok {
		return ref, true
	}
	root := m.s.rootSession(ctx, sess)
	if root == nil || root.ID == sess.ID {
		return teamRef{}, false
	}
	return m.memberOf(ctx, root)
}

// teamTaskAssigned sends a task's new owner its task_assignment
// (Claude Code's TaskUpdate: written to the owner's mailbox, from the
// caller, in the caller's colour).
func (m *AgentsModule) teamTaskAssigned(ctx context.Context, sess *session.Session, owner string, t tasks.Task) {
	if id := callSessionID(ctx); id != "" && id != sess.ID {
		if other, err := m.s.SessionGet(ctx, id); err == nil {
			sess = other
		}
	}
	ref, member := m.taskMember(ctx, sess)
	if !member {
		return
	}
	frame := teams.TaskAssignment(t.ID, t.Subject, t.Description, ref.name, time.Now())
	if _, ok := ref.cfg.Member(owner); !ok {
		// Claude Code writes the mailbox of any owner name; nobody reads
		// it unless a teammate of that name joins.
		if teams.NamePattern.MatchString(owner) {
			_ = m.teamStore().Append(ref.team, owner, teams.NewEntry(ref.name, ref.color, "", frame, time.Now()))
		}
		return
	}
	if err := m.teamDeliver(ctx, ref.cfg, ref.name, ref.color, owner, "", frame); err != nil {
		m.s.log.Warn("teams: task_assignment", "team", ref.team, "owner", owner, "err", err)
	}
}

// exitTeammate ends a teammate that approved its shutdown: its turn
// stops once the approving call is answered.
func (m *AgentsModule) exitTeammate(ctx context.Context, childID string) {
	m.goAsync(func(actx context.Context) {
		for i := 0; i < 100; i++ {
			sess, err := m.s.SessionGet(actx, childID)
			if err != nil {
				return
			}
			tr := m.activeTurnOf(actx, sess)
			if tr == nil {
				return
			}
			if !m.callPending(actx, tr) {
				if _, err := m.s.TurnInterrupt(actx, childID, tr.ID); err != nil && !errors.Is(err, context.Canceled) {
					m.s.log.Warn("teams: stop teammate", "session", childID, "err", err)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}

// callPending reports whether a turn is still running a tool call (the
// approving SendMessage call is recorded before the turn is stopped).
func (m *AgentsModule) callPending(ctx context.Context, tr *turn.Turn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.activity[tr.SessionID]
	return ok && a.phase == "start"
}

// ---- the Agent and SendMessage tools of a team ----

// teamToolDefs adapts the Agent and SendMessage definitions to a team
// session (Claude Code 2.1.339 with agent teams on): the Agent tool
// gains name, team_name and mode; in a teammate its text says that
// background agents and names are unavailable; SendMessage takes the
// protocol objects and names teammates.
func (m *AgentsModule) teamToolDefs(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil {
		return defs
	}
	if !m.TeamsOn(ctx, sess) {
		// Print mode with agent teams turned on: Claude Code 2.1.351's
		// Agent tool still takes name, team_name and mode (the name
		// names a background agent; parity harness teams.stream-json).
		if root := m.s.rootSession(ctx, sess); root.Config[ConfigEntrypoint] == EntrypointHeadless && m.teamsAsked(ctx, root) {
			out := make([]tools.Definition, len(defs))
			for i, d := range defs {
				switch d.Name {
				case builtin.TaskToolName:
					d.InputSchema = insertBefore(d.InputSchema, `"isolation":`,
						`"name":`+teams.SchemaName+`,"team_name":`+teams.SchemaTeamName+`,"mode":`+teams.SchemaMode+`,`)
				case builtin.SendMessageToolName:
					// 2.1.358 (auto-teams): SendMessage is worded for a
					// team here too, with the protocol objects in its
					// schema, though no teammate can exist in a print run.
					d = teamSendMessage(d)
				}
				out[i] = d
			}
			return out
		}
		return defs
	}
	teammate := sess.Config[ConfigTeammate] != ""
	out := make([]tools.Definition, len(defs))
	for i, d := range defs {
		switch d.Name {
		case builtin.TaskToolName:
			d.InputSchema = insertBefore(d.InputSchema, `"isolation":`,
				`"name":`+teams.SchemaName+`,"team_name":`+teams.SchemaTeamName+`,"mode":`+teams.SchemaMode+`,`)
			if teammate {
				d.Description = strings.Replace(d.Description, teams.AgentToolReportLine, teams.AgentToolTeammateLine, 1)
				if i := strings.Index(d.Description, "- `isolation: \"worktree\"`"); i >= 0 {
					if j := strings.Index(d.Description[i:], "\n"); j >= 0 {
						d.Description = d.Description[:i+j+1] + teams.AgentToolTeammateLimit + "\n" + d.Description[i+j+1:]
					} else {
						d.Description += "\n" + teams.AgentToolTeammateLimit
					}
				}
			}
		case builtin.SendMessageToolName:
			d = teamSendMessage(d)
		}
		out[i] = d
	}
	return out
}

// teamSendMessage is SendMessage as a session with agent teams turned on
// sees it: the protocol objects in the schema, teammates named, and the
// section on protocol responses.
func teamSendMessage(d tools.Definition) tools.Definition {
	d.InputSchema = teamMessageSchema(d.InputSchema)
	if !strings.Contains(d.Description, "Teammate by name") {
		d.Description = strings.Replace(d.Description, "|---|---|\n", "|---|---|\n| `\"researcher\"` | Teammate by name |\n", 1)
	}
	if !strings.Contains(d.Description, teams.SendInboxException) {
		d.Description = strings.Replace(d.Description, teams.SendInboxExceptionAfter, teams.SendInboxExceptionAfter+teams.SendInboxException, 1)
	}
	if !strings.Contains(d.Description, "## Protocol responses (legacy)") {
		d.Description = strings.TrimRight(d.Description, "\n ") + teams.SendProtocolSection
	}
	return d
}

// insertBefore inserts text before the first key in a JSON schema text
// (once: a schema that already has "name" is kept).
func insertBefore(schema json.RawMessage, key, text string) json.RawMessage {
	s := string(schema)
	if strings.Contains(s, `"team_name":`) {
		return schema
	}
	if k := strings.Index(s, key); k >= 0 {
		return json.RawMessage(s[:k] + text + s[k:])
	}
	return schema
}

// teamMessageSchema gives SendMessage's message parameter the protocol
// objects and its `to` the teammate name.
func teamMessageSchema(schema json.RawMessage) json.RawMessage {
	var doc map[string]any
	if json.Unmarshal(schema, &doc) != nil {
		return schema
	}
	props, _ := doc["properties"].(map[string]any)
	if props == nil {
		return schema
	}
	var msg any
	if json.Unmarshal([]byte(teams.SchemaMessage), &msg) == nil {
		props["message"] = msg
	}
	if to, _ := props["to"].(map[string]any); to != nil {
		if d, _ := to["description"].(string); d != "" && !strings.Contains(d, "a teammate name") {
			to["description"] = strings.Replace(d, `shows one), "main"`, `shows one), a teammate name, "main"`, 1)
		}
	}
	out, err := marshalOrdered(schema, doc)
	if err != nil {
		return schema
	}
	return out
}

// marshalOrdered re-encodes a schema keeping its top-level and
// properties key order (the model sees the order).
func marshalOrdered(orig json.RawMessage, doc map[string]any) (json.RawMessage, error) {
	topKeys := objectKeys(orig)
	props, _ := doc["properties"].(map[string]any)
	var origProps json.RawMessage
	var raw map[string]json.RawMessage
	if json.Unmarshal(orig, &raw) == nil {
		origProps = raw["properties"]
	}
	propKeys := objectKeys(origProps)
	var b strings.Builder
	b.WriteString("{")
	for i, k := range topKeys {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(teamsJSON(k) + ":")
		if k == "properties" {
			b.WriteString("{")
			for j, pk := range propKeys {
				if j > 0 {
					b.WriteString(",")
				}
				b.WriteString(teamsJSON(pk) + ":" + teamsJSON(props[pk]))
			}
			b.WriteString("}")
			continue
		}
		b.WriteString(teamsJSON(doc[k]))
	}
	b.WriteString("}")
	return json.RawMessage(b.String()), nil
}

func teamsJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

// objectKeys returns the keys of a JSON object in their order.
func objectKeys(raw json.RawMessage) []string {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return keys
		}
		k, _ := t.(string)
		keys = append(keys, k)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return keys
		}
	}
	return keys
}
