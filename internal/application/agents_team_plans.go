package application

// Teammate plan approval (Claude Code 2.1.337's ExitPlanMode in a
// teammate, its InboxPoller and in-process runner; facts in
// docs/cc-parity/knowledge/06-agents-and-background.md "Teammate plan
// approval"). A teammate in plan mode does not open the user's plan
// dialog: ExitPlanMode writes a plan_approval_request to the lead's
// mailbox and the teammate waits. The lead's side answers with a
// plan_approval_response: by itself when the teammate was spawned by a
// lead in plan mode and nobody held it in plan mode since, else the
// lead's model through SendMessage. Contract: docs/protocol/agents.md
// "Agent teams".

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/teammode"
	"github.com/sxh-io/sxh/internal/teams"
	"github.com/sxh-io/sxh/internal/tools"
)

// FeatureTeamPlanApproval is advertised in runtime.capabilities: a
// teammate's ExitPlanMode submits its plan to the team lead.
const FeatureTeamPlanApproval = "team_plan_approval"

// TriggerPlanMovedOut marks the turn that tells a waiting teammate that
// a person moved it out of plan mode.
const TriggerPlanMovedOut = "plan_moved_out"

// maxShownPlans bounds the plan requests a lead remembers.
const maxShownPlans = 256

// planWait is a teammate's pending plan approval request.
type planWait struct {
	requestID string
	digest    string
}

// initTeamPlans registers the listener that follows a person's mode
// changes of a teammate (called from initTeams).
func (m *AgentsModule) initTeamPlans(s *Services) {
	s.OnEvent(event.SessionConfigChanged, m.onTeammateModeChanged)
	m.initTeamMode(s)
}

// planModeRequired reports whether a teammate spawned now must have its
// plan approved: the lead is in plan mode (Claude Code:
// plan_mode_required is "the lead's mode is plan").
func (m *AgentsModule) planModeRequired(ctx context.Context, lead *session.Session) bool {
	mode, _, err := m.s.PermissionMode(ctx, lead.ID)
	return err == nil && mode == permissions.ModePlan
}

// planGrantMode is the mode an approved teammate works in: the lead's,
// with plan (and dontAsk, as at spawn) read as default.
func (m *AgentsModule) planGrantMode(ctx context.Context, leadSessionID string) string {
	mode, _, err := m.s.PermissionMode(ctx, leadSessionID)
	if err != nil || mode == permissions.ModePlan || string(mode) == "dontAsk" {
		return PermissionModeDefault
	}
	return string(mode)
}

// EventSubagentPlanApproval is committed in the lead's log when a
// teammate starts or stops waiting for its lead's answer to a plan:
// {child_session_id, awaiting, request_id} (feature team_plan_wait).
const EventSubagentPlanApproval = "subagent.plan_approval"

// FeatureTeamPlanWait is advertised in runtime.capabilities: clients
// are told when a teammate awaits plan approval.
const FeatureTeamPlanWait = "team_plan_wait"

// planWaitChanged tells the lead's clients that a teammate waits for
// its plan's approval (requestID) or no longer does ("").
func (m *AgentsModule) planWaitChanged(ctx context.Context, teammate *session.Session, requestID string) {
	if teammate == nil || teammate.ParentSessionID == "" {
		return
	}
	payload := map[string]any{"child_session_id": teammate.ID, "awaiting": requestID != ""}
	if requestID != "" {
		payload["request_id"] = requestID
	}
	if err := m.s.events.Durable(context.WithoutCancel(ctx), teammate.ParentSessionID, EventSubagentPlanApproval, payload); err != nil {
		m.s.log.Warn("teams: subagent.plan_approval", "session", teammate.ID, "err", err)
	}
}

// AwaitingPlanApproval reports whether a teammate session waits for its
// lead's answer to a plan, and the request's id.
func (m *AgentsModule) AwaitingPlanApproval(sessionID string) (string, bool) {
	m.teamStore()
	m.team.mu.Lock()
	defer m.team.mu.Unlock()
	w, ok := m.team.planWait[sessionID]
	return w.requestID, ok
}

// SubmitTeammatePlan is ExitPlanMode in a teammate: the plan goes to
// the lead's mailbox as a plan_approval_request and the teammate waits
// for the answer. It reports false when the session is not a teammate
// (the caller then asks the user).
func (m *AgentsModule) SubmitTeammatePlan(ctx context.Context, sessionID, planPath, plan string) (tools.Result, bool) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || sess.Config[ConfigTeammate] == "" {
		return tools.Result{}, false
	}
	ref, ok := m.memberOf(ctx, sess)
	if !ok || ref.lead {
		return tools.Result{Output: "This teammate's task could not be found, so plan mode was not exited. Ask the lead to approve your plan.", IsError: true}, true
	}
	if strings.TrimSpace(plan) == "" {
		return tools.Result{Output: fmt.Sprintf(teams.PlanNoFile, planPath), IsError: true}, true
	}
	now := time.Now()
	id := teams.PlanRequestID(ref.name, ref.team, now)
	digest := teams.PlanDigest(plan)
	m.team.mu.Lock()
	m.team.planWait[sessionID] = planWait{requestID: id, digest: digest}
	held := teammode.Held(sess.Config)
	shown := m.team.shownPlans[ref.cfg.LeadSessionID]
	if shown == nil {
		shown = map[string]string{}
		m.team.shownPlans[ref.cfg.LeadSessionID] = shown
	}
	if len(shown) < maxShownPlans {
		shown[id] = digest
	}
	m.team.mu.Unlock()
	if err := m.teamDeliver(ctx, ref.cfg, ref.name, "", teams.LeadName, "", teams.PlanRequest(ref.name, planPath, plan, id, now)); err != nil {
		m.team.mu.Lock()
		delete(m.team.planWait, sessionID)
		m.team.mu.Unlock()
		return tools.Result{Output: teams.PlanSubmitFailed, IsError: true}, true
	}
	m.planWaitChanged(ctx, sess, id)
	// The lead's side approves by itself a teammate that had to plan
	// from its spawn and that nobody put in plan mode since; the lead's
	// model still reads the request.
	auto := false
	if mem, _ := ref.cfg.Member(ref.name); mem.PlanModeRequired != nil && *mem.PlanModeRequired && !held {
		frame := teams.PlanResponse(id, true, "", m.planGrantMode(ctx, ref.cfg.LeadSessionID), digest, time.Now())
		if err := m.teamDeliver(ctx, ref.cfg, teams.LeadName, "", ref.name, "", frame); err != nil {
			m.s.log.Warn("teams: plan approval", "team", ref.team, "teammate", ref.name, "err", err)
		} else {
			auto = true
		}
	}
	return tools.Result{Output: fmt.Sprintf(teams.PlanSubmitted, planPath, id), Data: map[string]any{
		"awaiting_leader_approval": true, "request_id": id, "plan_path": planPath, "plan": plan,
		"team_name": ref.team, "auto_approved": auto,
	}}, true
}

// teamPlanResponse is the lead's plan_approval_response through
// SendMessage: the answer goes to the teammate's mailbox.
func (m *AgentsModule) teamPlanResponse(ctx context.Context, ref teamRef, lead *session.Session, to string, known bool, requestID string, approve bool, feedback string) tools.Result {
	if !ref.lead {
		if approve {
			return tools.Result{Output: teams.PlanApproveLead, IsError: true}
		}
		return tools.Result{Output: teams.PlanRejectLead, IsError: true}
	}
	if !known || to == teams.LeadName {
		return tools.Result{Output: fmt.Sprintf(teams.PlanUnknownTarget, to, ref.team), IsError: true}
	}
	if strings.TrimSpace(requestID) == "" || strings.ContainsAny(requestID, "\r\n") {
		return tools.Result{Output: "InputValidationError: SendMessage failed: request_id must be the request id being responded to", IsError: true}
	}
	now := time.Now()
	if approve {
		m.team.mu.Lock()
		digest := m.team.shownPlans[lead.ID][requestID]
		m.team.mu.Unlock()
		frame := teams.PlanResponse(requestID, true, feedback, m.planGrantMode(ctx, lead.ID), digest, now)
		if err := m.teamDeliver(ctx, ref.cfg, ref.name, "", to, "", frame); err != nil {
			return tools.Result{Output: teams.Result(false, fmt.Sprintf(teams.PlanApproveFailed, to), "request_id", requestID)}
		}
		return tools.Result{Output: teams.Result(true, fmt.Sprintf(teams.PlanApproved, to), "request_id", requestID),
			Data: map[string]any{"team_name": ref.team, "to": to, "request_id": requestID, "approved": true}}
	}
	if feedback == "" {
		feedback = teams.PlanRejectDefault
	}
	if err := m.teamDeliver(ctx, ref.cfg, ref.name, "", to, "", teams.PlanResponse(requestID, false, feedback, "", "", now)); err != nil {
		return tools.Result{Output: teams.Result(false, fmt.Sprintf(teams.PlanRejectFailed, to), "request_id", requestID)}
	}
	return tools.Result{Output: teams.Result(true, fmt.Sprintf(teams.PlanRejected, to, teams.RoutingContent(feedback)), "request_id", requestID),
		Data: map[string]any{"team_name": ref.team, "to": to, "request_id": requestID, "approved": false}}
}

// teammatePlanMail handles a protocol frame of plan approval in a
// teammate's mailbox. It returns the text its model reads, or false
// when the entry is dropped: an answer nobody waits for, an answer that
// is not the lead's, or a request (only a lead reads those).
func (m *AgentsModule) teammatePlanMail(ctx context.Context, sessionID string, e teams.Entry, p teams.Protocol) (string, bool) {
	if p.Type != "plan_approval_response" || e.From != teams.LeadName {
		m.s.log.Warn("teams: protocol frame dropped", "session", sessionID, "from", e.From, "type", p.Type)
		return "", false
	}
	m.team.mu.Lock()
	w, waiting := m.team.planWait[sessionID]
	delete(m.team.planWait, sessionID)
	m.team.mu.Unlock()
	sess, serr := m.s.SessionGet(ctx, sessionID)
	if serr == nil {
		// Also for an answer nobody waits for: a wait a daemon restart
		// forgot is still shown by clients until an answer comes.
		m.planWaitChanged(ctx, sess, "")
	}
	if !waiting {
		m.s.log.Info("teams: stale plan_approval_response ignored", "session", sessionID, "request_id", p.RequestID)
		return "", false
	}
	if p.RequestID != w.requestID {
		return teams.PlanVerdict(false, teams.PlanMismatch), true
	}
	if p.Approved == nil || !*p.Approved {
		return teams.PlanVerdict(false, p.Feedback), true
	}
	// The granted mode becomes the teammate's own; a mode a person
	// picked for it limits the grant (a teammate a person put in plan
	// mode goes back to asking, whatever the lead's mode).
	granted := p.PermissionMode
	if parsed, err := permissions.ParseMode(granted); err != nil || granted == "" || parsed == permissions.ModePlan || string(parsed) == "dontAsk" {
		granted = PermissionModeDefault
	}
	if serr != nil {
		m.s.log.Warn("teams: leave plan mode", "session", sessionID, "err", serr)
		return teams.PlanVerdict(true, p.Feedback), true
	}
	own := sess.Config[teammode.KeyOwn]
	if own == "" {
		own = sess.Config[ConfigPermissionMode]
	}
	m.applyTeammateMode(ctx, sess, teammode.Approved(own, granted, sess.Config[teammode.KeyPicked] == "true"))
	return teams.PlanVerdict(true, p.Feedback), true
}

// onTeammateModeChanged follows a person's changes of a teammate's
// mode: into plan mode, the teammate's next plan is the lead's model's
// to review; out of it while the teammate waits for its lead, the wait
// ends and the teammate is told to go on.
func (m *AgentsModule) onTeammateModeChanged(ctx context.Context, env events.Envelope) {
	var p struct {
		Changed map[string]any `json:"changed"`
		By      string         `json:"by"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.By == teams.LeadName {
		return
	}
	// The mode the person chose is the teammate's own; the mode in
	// force says the same unless the lead's holds instead.
	mode, ok := p.Changed[teammode.KeyOwn].(string)
	if !ok {
		if mode, ok = p.Changed[ConfigPermissionMode].(string); !ok {
			return
		}
	}
	sess, err := m.s.SessionGet(ctx, env.SessionID)
	if err != nil || sess.Config[ConfigTeammate] == "" {
		return
	}
	m.teamStore()
	m.team.mu.Lock()
	_, waiting := m.team.planWait[env.SessionID]
	if mode == string(permissions.ModePlan) {
		waiting = false
	} else {
		delete(m.team.planWait, env.SessionID)
	}
	m.team.mu.Unlock()
	if mode != string(permissions.ModePlan) {
		m.planWaitChanged(ctx, sess, "")
	}
	// The lead's mode the change was judged under may be old.
	m.applyTeammateMode(ctx, sess, "")
	if !waiting {
		return
	}
	if _, err := m.s.EnqueueInput(ctx, env.SessionID, teams.PlanMovedOut, SourceSystem, map[string]string{MetaTrigger: TriggerPlanMovedOut}); err != nil {
		m.s.log.Warn("teams: plan moved out", "session", env.SessionID, "err", err)
	}
}
