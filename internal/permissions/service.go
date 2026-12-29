package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// ErrAlreadyResolved is returned when a decision races a prior decision.
var ErrAlreadyResolved = errors.New("permissions: approval already resolved")

// ErrUnknownApproval is returned for unknown approval IDs.
var ErrUnknownApproval = errors.New("permissions: unknown approval")

// Cancellation reasons recorded on permission.cancelled events.
const (
	ReasonExecutionCancelled = "requesting execution cancelled"
	ReasonDaemonRestart      = "daemon restart"
	// ReasonModeChanged: the session's permission mode changed while
	// the prompt was open, and the new mode answers the call.
	ReasonModeChanged = "permission mode changed"
)

// TurnHook transitions the owning turn around the approval window.
type TurnHook func(sessionID, turnID string, to turn.Status) error

// Service combines the policy engine with the durable approval workflow
// and implements tools.Gate.
type Service struct {
	engine   *Engine
	db       *sqlite.DB
	repos    *sqlite.Repos
	broker   EventSink
	ttl      time.Duration
	turnHook TurnHook
	waiters  map[string]chan decision
	// autoBlocking: the pending approvals blocked at their deadline
	// (Verdict.AutoBlock).
	autoBlocking map[string]bool
	mu           sync.Mutex
	shutdown     atomic.Bool
	// defaultMode is the mode of sessions without one (config
	// permissions.default_mode); home is the user's home directory
	// (critical-path checks).
	defaultMode Mode
	home        string
	// daemon lists the daemon's own paths, which tools never write
	// (daemonstate.go).
	daemon *DaemonState
	// planFile names a session's plan file (planfile.go; nil: none).
	planFile PlanFileFunc
	// memoryDirs names a session's memory directories (nil: none).
	memoryDirs MemoryDirsFunc
	// memoryAgentDir names the memory-agent sessions (memoryagent.go).
	memoryAgentDir MemoryAgentDirFunc
	planMu         sync.RWMutex
	// settings is the settings-file layer (nil without the settings
	// module).
	settings SettingsSource
	// sandbox is the command-sandbox hook (sandbox.go; nil without one).
	sandbox SandboxFunc
	// classify is the auto mode classifier and autoSettings its settings
	// source (automode.go; nil without the auto mode module); denials
	// counts the classifier's blocks per session.
	classify     ClassifyFunc
	autoSettings AutoSettingsFunc
	denials      denials
	// outsideAnswered: the sessions whose user answered "Yes" to the
	// choice about reads outside the working directories; outsideBlocked:
	// the sessions fenced without the setting (outside_reads.go).
	outsideAnswered map[string]bool
	outsideBlocked  map[string]bool
	// warningNote: the sessions whose model is told the warning of a
	// refused prompt (warningnote.go).
	warningNote WarningNoteFunc
	// pendingCalls: the calls waiting at a prompt, by approval id
	// (modechange.go).
	pendingCalls map[string]pendingCall
	// cardAnswered: per session, the commands the user answered on the
	// after-turn card (aftercard.go).
	cardAnswered map[string]map[string]bool
	// sessionPaths and writeBlocked: the write block (outside_writes.go).
	sessionPaths SessionPathsFunc
	writeBlocked map[string]bool
	// promptHooks, stopTurn and refused: permissions.denyInsteadOfPrompting
	// (noprompt.go).
	promptHooks PromptHooksFunc
	stopTurn    StopTurnFunc
	// turnRules: the rules a turn's skills add (skill_rules.go).
	turnRules       TurnRulesFunc
	userInteraction UserInteractionFunc
	refused         map[string]int
	// autoWindow replaces AutoBlockWindow in tests (0: the constant).
	autoWindow time.Duration
	// trustedDir reports trust decisions (gittrust.go; nil: none).
	trustedDir TrustedDirFunc
	// worktreeLoss: the work an ExitWorktree call discards (worktree.go).
	worktreeLoss WorktreeLossFunc
}

// EventSink publishes durable and ephemeral events (satisfied by the
// application event service). A sink that also implements
// interface{ Wake() } is woken after every transaction in which the
// service appended durable events itself (B16), so the outbox dispatcher
// delivers them promptly instead of on its next poll.
type EventSink interface {
	Durable(ctx context.Context, sessionID, typ string, payload json.RawMessage) error
	Ephemeral(ctx context.Context, sessionID, typ string, payload map[string]any)
}

// NewService wires the approval service.
func NewService(engine *Engine, db *sqlite.DB, repos *sqlite.Repos, sink EventSink, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &Service{
		engine:      engine,
		db:          db,
		repos:       repos,
		broker:      sink,
		ttl:         ttl,
		waiters:     map[string]chan decision{},
		defaultMode: ModeDefault,
		home:        homeDir(),
	}
}

// SetTurnHook installs the turn-state transition hook.
func (s *Service) SetTurnHook(h TurnHook) { s.turnHook = h }

// SetShutdown flags daemon shutdown: waiting executions stop without
// touching their durable approvals (the next start's Recover cancels
// them).
func (s *Service) SetShutdown(v bool) { s.shutdown.Store(v) }

type decision struct {
	approved bool
	reason   string
	// cancelled marks a system cancellation (CancelPendingForTurn): the
	// owning turn is going away, so the turn hook is not invoked.
	cancelled bool
	// updatedInput replaces the call's input (an approval only).
	updatedInput json.RawMessage
	// recheck: the session's mode changed and the call may no longer
	// need this prompt (modechange.go).
	recheck bool
}

// wake nudges the dispatcher after the service committed events itself.
func (s *Service) wake() {
	if w, ok := s.broker.(interface{ Wake() }); ok {
		w.Wake()
	}
}

// handoff passes the envelopes the service committed itself to the
// dispatcher with the record they announce (PERF-WIRE-11: the approval
// as permission.get answers it, from memory), when the sink takes
// envelopes; else it wakes the dispatcher, which reads them back.
func (s *Service) handoff(sessionID string, envs []events.Envelope, rec any) {
	h, ok := s.broker.(interface {
		Handoff(sessionID string, envs []events.Envelope)
	})
	if !ok || len(envs) == 0 {
		s.wake()
		return
	}
	if rec != nil {
		envs[0].Record = rec
	}
	h.Handoff(sessionID, envs)
}

func (s *Service) isAutoBlocking(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.autoBlocking[id]
}

// ApprovalRecord is the record a permission.requested event announces,
// as the commit held it: the approval and its details as the store
// returns them (Service.Get, Service.Detail).
type ApprovalRecord struct {
	Request permission.Request
	Detail  sqlite.ApprovalDetail
}

// newApprovalRecord copies a just stored approval and its details into
// the form a read gives back (UTC times, the stored defaults).
func newApprovalRecord(p *permission.Request, d *sqlite.ApprovalDetail, autoBlock bool) ApprovalRecord {
	r := ApprovalRecord{Request: *p}
	rq := &r.Request
	rq.Input = append(json.RawMessage(nil), p.InputOrEmpty()...)
	rq.CreatedAt = p.CreatedAt.UTC().Round(0)
	rq.UpdatedAt = p.UpdatedAt.UTC().Round(0)
	rq.ExpiresAt = p.ExpiresAt.UTC().Round(0)
	if p.ResolvedAt != nil {
		t := p.ResolvedAt.UTC().Round(0)
		rq.ResolvedAt = &t
	}
	r.Detail = sqlite.ApprovalDetail{ApprovalID: p.ID, Effects: []string{}, GrantOptions: json.RawMessage("[]"), Applied: json.RawMessage("{}"), AutoBlock: autoBlock}
	if d == nil {
		return r
	}
	r.Detail.Title, r.Detail.Risk, r.Detail.Reason = d.Title, d.Risk, d.Reason
	if d.Effects != nil {
		r.Detail.Effects = slices.Clone(d.Effects)
	}
	if len(d.GrantOptions) > 0 && json.Valid(d.GrantOptions) {
		r.Detail.GrantOptions = slices.Clone(d.GrantOptions)
	}
	if len(d.Applied) > 0 && json.Valid(d.Applied) {
		r.Detail.Applied = slices.Clone(d.Applied)
	}
	if len(d.About) > 0 && json.Valid(d.About) {
		r.Detail.About = slices.Clone(d.About)
	}
	return r
}

// Check implements tools.Gate: evaluate the policy, then either decide
// immediately or create a durable approval and wait for an authorised
// decision, the timeout (EXPIRED) or the requesting execution's
// cancellation (CANCELLED).
func (s *Service) Check(ctx context.Context, req tools.CheckRequest) (bool, string, error) {
	var warning string
	approved, reason, err := s.check(withWarningSlot(ctx, &warning), req)
	if !approved && err == nil && req.CallID != "" {
		// A model's tool call: the model reads the reason.
		byUser := strings.HasPrefix(reason, "decided by ") && !strings.HasPrefix(reason, "decided by tool:")
		reason = s.modelDenial(ctx, req, reason)
		if _, bare := tools.CutBare(reason); bare {
			byUser = false // an SDK host's own words: no note is added
		}
		if byUser && warning != "" && s.warningNote != nil && s.warningNote(ctx, req.SessionID) {
			// Claude Code 2.1.352: the warning the refused prompt
			// showed, after the user's words (warningnote.go).
			reason += WarningNote(warning)
		}
	}
	return approved, reason, err
}

// Claude Code 2.1.337's texts for a refused tool call (bundle bte, AY,
// SGt, the rejection text, ffn).
const (
	// UserRejected is a main conversation's refusal by the user.
	UserRejected = tools.UserRejected
	// UserRejectedSaid precedes the user's words given with a refusal.
	UserRejectedSaid = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). To tell you how to proceed, the user said:\n"
	// SubagentDeclined is the user's refusal of a subagent's call
	// (Claude Code 2.1.354, D354-114, capture
	// cc-2.1.354/subagent-results/declined.txt).
	SubagentDeclined = "Permission for this tool use was denied. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). The user declined it."
	// SubagentDenied is the refusal of a subagent's call by something
	// other than the user (a hook).
	SubagentDenied = "Permission for this tool use was denied. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). Try a different approach or report the limitation to complete your task."
	// SubagentDeniedSaid precedes the user's words given with a
	// subagent's refusal.
	SubagentDeniedSaid = "Permission for this tool use was denied. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). The user said:\n"
)

// SkillDeniedByRule is what the model is told about a Skill call that a
// deny rule stopped.
const SkillDeniedByRule = "Skill execution blocked by permission rules"

// DontAskDeniedSuffix ends the refusal of a call that would have
// asked, in dontAsk mode.
const DontAskDeniedSuffix = " has been denied because sxh is running in don't ask mode. IMPORTANT: You *may* attempt to accomplish this action using other tools that might naturally be used to accomplish this goal, e.g. using head instead of cat. But you *should not* attempt to work around this denial in malicious ways, e.g. do not use your ability to run tests to execute non-test actions. You should only try to work around this restriction in reasonable ways that do not attempt to bypass the intent behind this denial. If you believe this capability is essential to complete the user's request, STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed."

// DontAskDenied is what the model is told about a call of tool that
// dontAsk mode refused (Claude Code 2.1.351, live 2026-12-20: parity
// harness sandbox/dis-dontask; the product name is sxh's).
func DontAskDenied(tool string) string {
	return "Permission to use " + tool + DontAskDeniedSuffix
}

// modelDenial words a refusal for the model as Claude Code does: the
// user's refusal of a prompt, a settings deny rule, dontAsk mode. Other
// reasons are kept.
func (s *Service) modelDenial(ctx context.Context, req tools.CheckRequest, reason string) string {
	if strings.HasPrefix(reason, "decided by ") {
		sub, sdkHost := false, false
		seen := map[string]bool{}
		for id := req.SessionID; id != "" && !seen[id]; {
			seen[id] = true
			sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), id)
			if err != nil {
				break
			}
			if id == req.SessionID {
				sub = sess.ParentSessionID != ""
			}
			sdkHost = sdkHost || sess.Config[ConfigPermissionPromptTool] == PromptToolStdio
			id = sess.ParentSessionID
		}
		return modelDenialBy(reason, sdkHost, sub)
	}
	if strings.HasPrefix(reason, dontAskReason) {
		return tools.Bare(DontAskDenied(req.Tool))
	}
	if _, rule, ok := strings.Cut(reason, "settings rule "); ok && strings.HasPrefix(reason, "denied by ") {
		tool, content, hasContent := strings.Cut(rule, "(")
		if hasContent && strings.HasSuffix(content, ")") {
			content = strings.TrimSuffix(content, ")")
			// Claude Code 2.1.358 (live, case sk4): a Skill call a deny
			// rule stops is told this, whatever the rule's form; only
			// the rule `Skill(skill:<name>)` held against a call that
			// gives that very name has the common text.
			if tool == "Skill" && req.Tool == "Skill" && content != "skill:"+strings.TrimPrefix(strings.TrimSpace(req.Resource), "/") {
				return tools.Bare(SkillDeniedByRule) // told as it is
			}
			return "Permission to use " + tool + " with " + content + " has been denied."
		}
		return "Permission to use " + rule + " has been denied."
	}
	return reason
}

// ConfigPermissionPromptTool is the session config key of
// --permission-prompt-tool; PromptToolStdio is its value when the SDK
// host answers the prompts itself (can_use_tool).
const (
	ConfigPermissionPromptTool = "permission_prompt_tool"
	PromptToolStdio            = "stdio"
)

// modelDenialBy is what the model reads of a refusal somebody decided
// (reason "decided by <who>[: <note>]"). sdkHost: the session's prompts
// are answered by an SDK host (--permission-prompt-tool stdio); sub: a
// subagent's call.
func modelDenialBy(reason string, sdkHost, sub bool) string {
	by := strings.TrimPrefix(reason, "decided by ")
	who, n, _ := strings.Cut(by, ": ")
	note := strings.TrimSpace(n)
	switch {
	case strings.HasPrefix(who, "tool:") && note != "":
		// A --permission-prompt-tool's answer: Claude Code gives the
		// model the tool's message as it stands.
		return tools.Bare(note)
	case sdkHost && !strings.HasPrefix(who, "tool:"):
		// The SDK host's deny (can_use_tool): its message as it stands,
		// an empty one included, and the turn goes on (Claude Code
		// 2.1.353, live: captures cc-2.1.353/sdk-deny-message).
		return tools.Bare(note)
	case sub && note != "":
		return SubagentDeniedSaid + note
	case sub && strings.HasPrefix(who, "hook:"):
		return SubagentDenied
	case sub:
		return SubagentDeclined
	case note != "":
		return UserRejectedSaid + note
	}
	return UserRejected
}

// Peek evaluates a request without deciding it: nobody is asked and
// nothing is recorded. It tells what Check would start from.
func (s *Service) Peek(ctx context.Context, req tools.CheckRequest) (Effect, error) {
	_, v, err := s.evaluate(ctx, req)
	return v.Effect, err
}

// DeniedByRule reports whether a deny rule refuses the request; modes,
// ask rules and the working-directory checks do not count. Claude Code
// 2.1.339 reads what a typed "@" mention names unless a deny rule
// refuses it (dontAsk and files outside the working directories
// included).
func (s *Service) DeniedByRule(ctx context.Context, req tools.CheckRequest) (bool, error) {
	_, v, err := s.evaluate(ctx, req)
	if err != nil {
		return false, err
	}
	return v.Effect == Deny && v.RuleID != "" && strings.HasPrefix(v.Reason, "denied by "), nil
}

// CheckAmended implements tools.AmendGate: the input an approver put in
// place of the call's input is evaluated again (deny rules, protected
// paths, the working-directory blocks, the daemon's own state). A deny
// refuses the call and is recorded as blocked; allow and ask pass, as
// the approver answered the prompt for this input.
func (s *Service) CheckAmended(ctx context.Context, req tools.CheckRequest) (bool, string, error) {
	q, v, err := s.evaluate(ctx, req)
	if err != nil {
		return false, "", err
	}
	if v.Effect != Deny {
		return true, v.Reason, nil
	}
	s.recordBlocked(ctx, req, q, v)
	reason := v.Reason
	if req.CallID != "" {
		if reason = tools.Bare(v.Denial); v.Denial == "" {
			reason = s.modelDenial(ctx, req, v.Reason)
		}
	}
	return false, reason, nil
}

func (s *Service) check(ctx context.Context, req tools.CheckRequest) (bool, string, error) {
	q, v, rs, err := s.evaluateRules(ctx, req)
	if err != nil {
		return false, "", err
	}
	v = applyHookDecision(tools.HookDecisionFrom(ctx), q, v)
	if rv, toModel, decided := scriptReview(ctx, req, v); decided {
		// Code Mode: an inner call of a script auto mode reviewed.
		if rv.Effect == Allow {
			s.callWentThrough(req.SessionID)
			return true, rv.Reason, nil
		}
		s.recordBlocked(ctx, req, q, rv)
		return false, toModel, nil
	} else {
		v = rv
	}
	switch v.Effect {
	case Allow:
		s.callWentThrough(req.SessionID)
		s.denials.allowed(req.SessionID, callFingerprint(req))
		return true, v.Reason, nil
	case Deny:
		s.recordBlocked(ctx, req, q, v)
		if v.Denial != "" && req.CallID != "" {
			return false, tools.Bare(v.Denial), nil
		}
		return false, v.Reason, nil
	}
	if v.ClassifyFirst && s.classify != nil && s.cardScope(ctx, req, q) != "" {
		// D352-55: a recursive delete under an ask rule. The classifier's
		// block stands (the after-turn card lets the user allow a
		// retry); the rule's prompt opens when the classifier allows
		// the command and for the retry allowed on the card.
		cv := v
		cv.blockOnly = true
		done, approved, reason, err := s.autoCheck(ctx, req, q, &cv)
		if err != nil || (done && !approved) {
			return false, reason, err
		}
	}
	if v.Classify {
		// Auto mode: the classifier answers in place of the user. Without
		// a verdict, and after too many blocks, the user is asked.
		done, approved, reason, err := s.autoCheck(ctx, req, q, &v)
		if done || err != nil {
			if approved {
				s.callWentThrough(req.SessionID)
			}
			return approved, reason, err
		}
	}
	if withoutPrompt(ctx) {
		// A skill's shell expansion: nobody is asked (skill_rules.go).
		return false, askMessage(q, v), nil
	}
	if q.DenyInsteadOfPrompting {
		// Nobody is asked (noprompt.go).
		approved, reason := s.refuseWithoutPrompt(ctx, req, q, v)
		return approved, reason, nil
	}

	if why := criticalFloor(q); why != "" && v.Floor != "" && v.AutoBlock == "" &&
		(q.Mode == ModeAuto || q.Mode == ModeBypass) && envx.Get(EnvDisableRemovalTimeout) == "" {
		// In the modes that run without prompts (auto, bypassPermissions)
		// the confirmation of a critical removal does not hold up an
		// unattended session: it waits AutoBlockWindow, and after
		// MaxUnansweredRemovalPrompts unanswered ones it is not shown.
		if n := s.denials.unanswered(req.SessionID, false); n >= MaxUnansweredRemovalPrompts {
			bv := v
			bv.Effect, bv.Reason = Deny, why
			s.recordBlocked(ctx, req, q, bv)
			return false, RemovalUnansweredMessage(req.Resource, n), nil
		}
		v.AutoBlock = RemovalUnansweredMessage(req.Resource, 0)
		v.autoBlocked = func() { s.denials.unanswered(req.SessionID, true) }
	}

	ttl := s.ttl
	if w := s.autoBlockWindow(); v.AutoBlock != "" && (ttl <= 0 || ttl > w) {
		ttl = w
	}
	p := permission.NewRequest(req.SessionID, req.TurnID, req.Tool, req.Operation, req.Resource, req.RequestedBy, ttl)
	p.CallID = req.CallID
	p.Summary = req.Summary
	if len(req.Input) > 0 && json.Valid(req.Input) {
		p.Input = append(json.RawMessage(nil), req.Input...)
	}
	detail := promptDetail(p.ID, q, v, rs, req.About)
	if req.ForRemote {
		// A relayed prompt of a remote agent adds no rule here.
		detail.GrantOptions = json.RawMessage(`[{"scope":"once","label":"Yes"}]`)
	}
	detail.AutoBlock = v.AutoBlock != ""
	if req.Operation == "monitor" && isShellTool(q.Effects) {
		// A Monitor command is authorized as a shell command but titled
		// as Claude Code titles it (BG-15).
		detail.Title = "Monitor"
	}
	if req.Tool == ReplTool {
		// Code Mode: the prompt shows the script's description, not
		// its code, and says what Yes means.
		detail.Reason = codemode.PromptHelp
	}
	if req.Tool == "Workflow" {
		// Claude Code's workflow prompt (WF-15).
		detail.Title = "Run a dynamic workflow?"
	}
	if req.Tool == McpEventsTool && v.Floor == FloorUserInteraction {
		// Claude Code 2.1.346: a person approves each MCP event
		// subscription, so no rule is offered (OWN-043).
		detail.Title = McpEventsTitle
		detail.GrantOptions = json.RawMessage(`[{"scope":"once","label":"Yes"}]`)
	}

	if req.About != nil && req.About.DefaultNo {
		// Claude Code's suppressAlwaysAllowRule: a person approves each
		// call, so no rule is offered.
		detail.GrantOptions = json.RawMessage(`[{"scope":"once","label":"Yes"}]`)
	}

	// Register the waiter before the approval is committed: a client
	// sees the approval as soon as it is committed and may decide it (or
	// the turn may be cancelled) before this goroutine continues; such a
	// decision must find the waiter.
	ch := make(chan decision, 1)
	s.mu.Lock()
	s.waiters[p.ID] = ch
	if s.pendingCalls == nil {
		s.pendingCalls = map[string]pendingCall{}
	}
	s.pendingCalls[p.ID] = pendingCall{req: req, v: v, hooked: tools.HookDecisionFrom(ctx) != nil}
	if detail.AutoBlock {
		if s.autoBlocking == nil {
			s.autoBlocking = map[string]bool{}
		}
		s.autoBlocking[p.ID] = true
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiters, p.ID)
		delete(s.pendingCalls, p.ID)
		delete(s.autoBlocking, p.ID)
		s.mu.Unlock()
	}()

	var appended []events.Envelope
	if err := s.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if err := s.repos.Approvals.InsertTx(ctx, tx, p); err != nil {
			return err
		}
		if err := (sqlite.ApprovalDetailRepo{}).PutTx(ctx, tx, detail); err != nil {
			return err
		}
		var err error
		appended, err = s.repos.Events.AppendTx(ctx, tx, req.SessionID, events.NewEvent{
			Type:    event.PermissionRequested,
			Version: 1,
			Payload: withEscalated(requestedPayload(p, detail), v.Escalated()),
		})
		return err
	}); err != nil {
		return false, "", fmt.Errorf("permissions: persist approval: %w", err)
	}
	s.handoff(req.SessionID, appended, newApprovalRecord(p, detail, s.isAutoBlocking(p.ID)))
	if s.broker != nil {
		s.broker.Ephemeral(ctx, req.SessionID, event.AgentProgress, map[string]any{
			"phase": "awaiting_approval", "approval_id": p.ID, "tool": req.Tool,
			"call_id": req.CallID, "summary": req.Summary, "title": detail.Title, "risk": detail.Risk,
		})
	}

	if s.turnHook != nil && req.TurnID != "" {
		if err := s.turnHook(req.SessionID, req.TurnID, turn.WaitingForApproval); err != nil {
			return false, "", fmt.Errorf("permissions: turn hook: %w", err)
		}
	}

	// A REPL script's wall clock stands still while its call waits here.
	defer tools.PromptWaiting(ctx)()
	remaining := time.Until(p.ExpiresAt)
	if remaining <= 0 {
		remaining = time.Second
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()

	backToRunning := func() {
		if s.turnHook != nil && req.TurnID != "" {
			_ = s.turnHook(req.SessionID, req.TurnID, turn.Running)
		}
	}

	decided := func(dec decision) (bool, string, error) {
		if !dec.cancelled {
			backToRunning()
		}
		if v.Classify && dec.approved {
			s.denials.passed(req.SessionID) // the user reviewed the run of blocks
		}
		if dec.approved && dec.updatedInput != nil {
			tools.SetUpdatedInput(ctx, dec.updatedInput)
		}
		if !dec.approved && !dec.cancelled {
			setRefusedWarning(ctx, promptWarning(q, v))
		}
		return dec.approved, dec.reason, nil
	}

	select {
	case dec := <-ch:
		if dec.recheck {
			// The mode changed under the prompt: it is withdrawn and
			// the call is checked again (modechange.go).
			cur, resolved, err := s.resolveSystem(ctx, p.ID, permission.Cancelled, ReasonModeChanged,
				event.PermissionCancelled, map[string]any{"reason": ReasonModeChanged})
			if err == nil && !resolved && cur != nil && cur.State != permission.Cancelled {
				// Decided just before.
				backToRunning()
				return cur.State == permission.Approved, "decided by " + cur.ResolvedBy, nil
			}
			backToRunning()
			return s.check(ctx, req)
		}
		return decided(dec)
	case <-timer.C:
		cur, resolved, err := s.resolveSystem(context.Background(), p.ID, permission.Expired, "approval timeout", event.PermissionExpired, nil)
		if err == nil && !resolved && cur != nil && cur.State == permission.Approved {
			// A decision committed just before the timer fired.
			backToRunning()
			return true, "decided by " + cur.ResolvedBy, nil
		}
		backToRunning()
		if v.AutoBlock != "" {
			if v.autoBlocked != nil {
				v.autoBlocked()
			}
			return false, v.AutoBlock, nil
		}
		return false, "approval timed out", nil
	case <-ctx.Done():
		if s.shutdown.Load() {
			// Daemon shutdown: leave the record untouched; the next
			// start's Recover cancels it (no execution survives a
			// restart to wait for it).
			return false, "execution interrupted by shutdown", ctx.Err()
		}
		// The requesting execution is going away (turn cancel): the
		// approval is cancelled durably so it cannot linger. The
		// requesting context is already done, so persistence uses a
		// detached context.
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, resolved, err := s.resolveSystem(cctx, p.ID, permission.Cancelled, ReasonExecutionCancelled,
			event.PermissionCancelled, map[string]any{"reason": ReasonExecutionCancelled})
		if err == nil && !resolved {
			// The approval was decided before the cancel arrived (the
			// user refused the call and the turn was cancelled right
			// after, as "No, and tell sxh what to do differently" does):
			// that decision is the call's answer, not the cancel. The
			// decider notifies the waiter right after its commit.
			select {
			case dec := <-ch:
				if !dec.recheck {
					return decided(dec)
				}
			case <-cctx.Done():
			}
		}
		return false, "approval cancelled", ctx.Err()
	}
}

// resolveSystem moves a still-PENDING approval to `to` and appends typ in
// one transaction, re-reading the persisted row first so a system
// resolution never overwrites a concurrent authorised decision. resolved
// is false (with the current record) when the approval was no longer
// pending.
func (s *Service) resolveSystem(ctx context.Context, approvalID string, to permission.State, note, typ string, extra map[string]any) (*permission.Request, bool, error) {
	var p *permission.Request
	var appended []events.Envelope
	resolved := false
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) (err error) {
		p, err = s.repos.Approvals.GetTx(ctx, tx, approvalID)
		if err != nil {
			return err
		}
		if p.State != permission.Pending {
			return nil
		}
		if err := p.Resolve(to, "system", note); err != nil {
			return err
		}
		if err := s.repos.Approvals.UpdateTx(ctx, tx, p); err != nil {
			return err
		}
		appended, err = s.repos.Events.AppendTx(ctx, tx, p.SessionID, events.NewEvent{
			Type: typ, Version: 1, Payload: resolutionPayload(p, extra),
		})
		if err == nil {
			resolved = true
		}
		return err
	})
	if err != nil {
		return nil, false, err
	}
	if resolved {
		s.handoff(p.SessionID, appended, nil)
	}
	return p, resolved, nil
}

// Decide records an authorised decision (approved=true/false) with scope
// "once". See DecideWith.
func (s *Service) Decide(ctx context.Context, approvalID, resolvedBy string, approved bool, note string) (*permission.Request, error) {
	return s.DecideWith(ctx, approvalID, resolvedBy, DecideOptions{Approved: approved, Note: note})
}

// DecideOptions describes an authorised decision.
type DecideOptions struct {
	Approved bool
	Note     string
	// Scope is once (default), session or workspace. Session and
	// workspace also create a grant, in the decision's transaction.
	Scope string
	// Rule is the grant's rule; nil selects the rule the daemon offered
	// for the scope with the request.
	Rule *RuleSpec
	// ThenMode is recorded in the approval's "applied" object; the mode
	// change itself is performed by InTx (the application owns session
	// configuration).
	ThenMode string
	// BlockOutsideReads (a refusal of the choice about reads outside the
	// working directories): "block reads from now on". The caller writes
	// the setting; BlockNote is appended to what the model is told.
	BlockOutsideReads bool
	BlockNote         string
	// UpdatedInput (an approval only, a JSON object) replaces the
	// input the tool runs with: Claude Code's updatedInput.
	UpdatedInput json.RawMessage
	// InTx runs inside the decision's transaction, after the approval and
	// the grant were written; an error rolls everything back.
	InTx func(ctx context.Context, tx *sqlite.Tx, p *permission.Request) error
}

// ErrInvalidDecision marks a decision whose scope, rule or mode cannot
// be applied to the approval.
var ErrInvalidDecision = errors.New("permissions: invalid decision")

// DecideWith records an authorised decision, persists it durably together
// with the grant it creates (scope session|workspace) and whatever InTx
// writes, publishes the lifecycle events and wakes a waiting execution if
// one is attached to this daemon instance. Deciding a non-pending approval
// fails with ErrAlreadyResolved (the first decision wins).
func (s *Service) DecideWith(ctx context.Context, approvalID, resolvedBy string, o DecideOptions) (*permission.Request, error) {
	scope := o.Scope
	if scope == "" {
		scope = ScopeOnce
	}
	switch scope {
	case ScopeOnce, ScopeSession, ScopeWorkspace, ScopeLocal, ScopeUser, ScopeOutsideReads:
	default:
		return nil, fmt.Errorf("%w: scope must be once, session, local or user", ErrInvalidDecision)
	}
	if !o.Approved && (scope != ScopeOnce || o.Rule != nil || o.ThenMode != "") {
		return nil, fmt.Errorf("%w: scope, rule and then_mode apply to approvals only", ErrInvalidDecision)
	}
	if len(o.UpdatedInput) > 0 && (!o.Approved || !tools.IsJSONObject(o.UpdatedInput)) {
		return nil, fmt.Errorf("%w: updated_input must be a JSON object, with an approval", ErrInvalidDecision)
	}
	if o.Approved && o.BlockOutsideReads {
		return nil, fmt.Errorf("%w: block_outside_reads applies to refusals only", ErrInvalidDecision)
	}
	if scope == ScopeOutsideReads && (o.Rule != nil || o.ThenMode != "") {
		return nil, fmt.Errorf("%w: scope outside_reads takes no rule and no then_mode", ErrInvalidDecision)
	}
	outsideChoice := false
	if scope == ScopeOnce && o.Rule != nil {
		return nil, fmt.Errorf("%w: a rule needs scope session", ErrInvalidDecision)
	}
	var p *permission.Request
	var appended []events.Envelope
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) (err error) {
		p, err = s.repos.Approvals.GetTx(ctx, tx, approvalID)
		if err != nil {
			return err
		}
		state := permission.Denied
		if o.Approved {
			state = permission.Approved
		}
		if err := p.Resolve(state, resolvedBy, o.Note); err != nil {
			return fmt.Errorf("%w: %v", ErrAlreadyResolved, err)
		}
		if err := s.repos.Approvals.UpdateTx(ctx, tx, p); err != nil {
			return err
		}
		detail, derr := sqlite.ApprovalDetailRepo{}.GetTx(ctx, tx, p.ID)
		outsideChoice = derr == nil && offersOutsideReads(detail)
		if (scope == ScopeOutsideReads || o.BlockOutsideReads) && !outsideChoice {
			return fmt.Errorf("%w: this approval does not offer the choice about reads outside the working directories", ErrInvalidDecision)
		}
		if outsideChoice && scope != ScopeOnce && scope != ScopeOutsideReads {
			return fmt.Errorf("%w: scope must be once or outside_reads", ErrInvalidDecision)
		}
		applied := map[string]any{"scope": scope}
		if o.BlockOutsideReads {
			applied[DenyBlockOutsideReads] = true
		}
		if scope == ScopeOutsideReads {
			if err := markOutsideReadsSeenTx(ctx, tx, resolvedBy); err != nil {
				return err
			}
		} else if scope != ScopeOnce {
			var opt *GrantOption
			if derr == nil {
				opt = offeredOption(detail, scope)
			}
			switch {
			case opt != nil && opt.Rule == nil && (scope == ScopeLocal || scope == ScopeUser || opt.AddDir != ""):
				// The caller (the application) writes the settings
				// rules and adds the directory; the decision records
				// what the answer was.
				if o.Rule != nil {
					return fmt.Errorf("%w: this answer takes no rule", ErrInvalidDecision)
				}
				if len(opt.SettingsRules) > 0 {
					applied["settings_rules"] = opt.SettingsRules
				}
				if opt.AddDir != "" {
					applied["add_dir"] = opt.AddDir
				}
			default:
				g, err := s.grantForDecisionTx(ctx, tx, p, scope, o.Rule, resolvedBy)
				if err != nil {
					return err
				}
				applied["grant_id"] = g.ID
				applied["rule"] = RuleSpec{ToolPattern: g.ToolPattern, ResourcePattern: g.ResourcePattern}
			}
		}
		if o.ThenMode != "" {
			applied["then_mode"] = o.ThenMode
		}
		if len(o.UpdatedInput) > 0 {
			applied["updated_input"] = json.RawMessage(o.UpdatedInput)
		}
		appliedRaw := marshal(applied)
		if err := (sqlite.ApprovalDetailRepo{}).SetAppliedTx(ctx, tx, p.ID, appliedRaw); err != nil {
			return err
		}
		if o.InTx != nil {
			if err := o.InTx(ctx, tx, p); err != nil {
				return err
			}
		}
		typ := event.PermissionDenied
		if o.Approved {
			typ = event.PermissionApproved
		}
		appended, err = s.repos.Events.AppendTx(ctx, tx, p.SessionID, events.NewEvent{
			Type: typ, Version: 1, Payload: resolutionPayload(p, map[string]any{"applied": appliedRaw}),
		})
		return err
	})
	if err != nil {
		if errors.Is(err, sqlite.ErrNotFound) {
			return nil, ErrUnknownApproval
		}
		return nil, err
	}
	// The envelopes go to the dispatcher's lane (a wake would scan the
	// outbox, racing the hand-off of the turn's next commit).
	s.handoff(p.SessionID, appended, nil)

	dec := decision{approved: o.Approved, reason: "decided by " + resolvedBy}
	if len(o.UpdatedInput) > 0 {
		dec.updatedInput = append(json.RawMessage(nil), o.UpdatedInput...)
	}
	if o.Note != "" {
		dec.reason += ": " + o.Note
	}
	if outsideChoice {
		switch {
		case o.Approved:
			// Either "Yes" ends the asking for the session.
			s.mu.Lock()
			if s.outsideAnswered == nil {
				s.outsideAnswered = map[string]bool{}
			}
			s.outsideAnswered[p.SessionID] = true
			s.mu.Unlock()
		case o.BlockOutsideReads:
			dec.reason = OutsideReadsBlocked + o.BlockNote
		case o.Note != "":
			dec.reason = strings.TrimSuffix(OutsideReadsDeclined, ".") + ": " + o.Note
		default:
			dec.reason = OutsideReadsDeclined
		}
	}
	s.notifyWaiter(approvalID, dec)
	return p, nil
}

// notifyWaiter hands a decision to the execution waiting on approvalID,
// if one is attached to this daemon instance.
func (s *Service) notifyWaiter(approvalID string, dec decision) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, ok := s.waiters[approvalID]; ok {
		delete(s.waiters, approvalID)
		select {
		case ch <- dec:
		default:
		}
	}
}

// CancelPendingForTurn cancels every PENDING approval of turnID with a
// durable permission.cancelled event carrying reason, and releases any
// execution waiting on them (Check returns not-approved without moving
// the turn back to RUNNING). It returns the number of approvals
// cancelled. During daemon shutdown it is a no-op.
func (s *Service) CancelPendingForTurn(ctx context.Context, turnID, reason string) (int, error) {
	if turnID == "" || s.shutdown.Load() {
		return 0, nil
	}
	if reason == "" {
		reason = ReasonExecutionCancelled
	}
	pending, err := s.repos.Approvals.PendingTx(ctx, s.db.SQL())
	if err != nil {
		return 0, fmt.Errorf("permissions: pending approvals: %w", err)
	}
	n := 0
	for _, p := range pending {
		if p.TurnID != turnID {
			continue
		}
		_, resolved, err := s.resolveSystem(ctx, p.ID, permission.Cancelled, reason,
			event.PermissionCancelled, map[string]any{"reason": reason})
		if err != nil {
			return n, fmt.Errorf("permissions: cancel approval %s: %w", p.ID, err)
		}
		if resolved {
			n++
			s.notifyWaiter(p.ID, decision{approved: false, reason: "approval cancelled: " + reason, cancelled: true})
		}
	}
	return n, nil
}

// Recover runs at daemon start, before any execution exists. No execution
// survives a restart, so nothing can be waiting for a PENDING approval:
// every PENDING approval becomes CANCELLED with a durable
// permission.cancelled event (reason "daemon restart"). The application
// interrupts the owning turns. Approval state lives in SQLite, never in
// memory.
func (s *Service) Recover(ctx context.Context) error {
	var cancelled int
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		pending, err := s.repos.Approvals.PendingTx(ctx, tx)
		if err != nil {
			return fmt.Errorf("permissions: recover pending: %w", err)
		}
		for _, p := range pending {
			if err := p.Resolve(permission.Cancelled, "system", ReasonDaemonRestart); err != nil {
				continue
			}
			if err := s.repos.Approvals.UpdateTx(ctx, tx, p); err != nil {
				return err
			}
			if _, err := s.repos.Events.AppendTx(ctx, tx, p.SessionID, events.NewEvent{
				Type: event.PermissionCancelled, Version: 1,
				Payload: resolutionPayload(p, map[string]any{"reason": ReasonDaemonRestart}),
			}); err != nil {
				return err
			}
			cancelled++
		}
		return nil
	})
	if err != nil {
		return err
	}
	if cancelled > 0 {
		s.wake()
	}
	return nil
}

// List returns approvals, optionally filtered by session and state.
func (s *Service) List(ctx context.Context, sessionID, state string) ([]*permission.Request, error) {
	if sessionID != "" {
		return s.repos.Approvals.ListBySessionTx(ctx, s.db.SQL(), sessionID, state)
	}
	if state == "PENDING" || state == "" {
		return s.repos.Approvals.PendingTx(ctx, s.db.SQL())
	}
	return s.repos.Approvals.ListBySessionTx(ctx, s.db.SQL(), "", state)
}

// Get returns one approval.
func (s *Service) Get(ctx context.Context, id string) (*permission.Request, error) {
	return s.repos.Approvals.GetTx(ctx, s.db.SQL(), id)
}

// Engine exposes the policy engine (introspection endpoints).
func (s *Service) Engine() *Engine { return s.engine }

// basePayload holds the fields every approval event carries.
func basePayload(p *permission.Request) map[string]any {
	return map[string]any{
		"approval_id":  p.ID,
		"session_id":   p.SessionID,
		"turn_id":      p.TurnID,
		"tool":         p.Tool,
		"operation":    p.Operation,
		"resource":     p.Resource,
		"state":        string(p.State),
		"call_id":      p.CallID,
		"summary":      p.Summary,
		"requested_by": p.RequestedBy,
		"expires_at":   p.ExpiresAt.UnixNano(),
	}
}

// requestedPayload is the permission.requested payload (B9): it carries
// the raw tool input and the prompt details (title, risk, reason, the
// tool's effects, the grant options offered) so an approver can see
// exactly what is being approved and how it may be answered.
func requestedPayload(p *permission.Request, d *sqlite.ApprovalDetail) json.RawMessage {
	m := basePayload(p)
	m["input"] = p.InputOrEmpty()
	m["effects"] = d.Effects
	m["title"] = d.Title
	m["risk"] = d.Risk
	m["reason"] = d.Reason
	m["grant_options"] = d.GrantOptions
	m["then_modes"] = ThenModes(p.Tool, d)
	if len(d.About) > 0 {
		m["about"] = d.About
	}
	if opts := DenyOptions(d); len(opts) > 0 {
		m["deny_options"] = opts
	}
	if d.AutoBlock {
		m["auto_block"] = true
	}
	return marshal(m)
}

// resolutionPayload is the payload of approved/denied/expired/cancelled
// events: the base fields plus who resolved it and the note.
func resolutionPayload(p *permission.Request, extra map[string]any) json.RawMessage {
	m := basePayload(p)
	m["resolved_by"] = p.ResolvedBy
	m["note"] = p.ResolutionNote
	if p.ResolvedAt != nil {
		m["resolved_at"] = p.ResolvedAt.UnixNano()
	}
	for k, v := range extra {
		m[k] = v
	}
	return marshal(m)
}

func marshal(m map[string]any) json.RawMessage {
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

var _ tools.Gate = (*Service)(nil)

// withEscalated marks a permission.requested payload whose ask is
// escalated (Verdict.Escalated): a remote agent's daemon does not relay
// such a prompt.
func withEscalated(raw json.RawMessage, escalated bool) json.RawMessage {
	if !escalated {
		return raw
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	m["escalated"] = true
	return marshal(m)
}
