package interactions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// ModuleName is the application module name of this area.
const ModuleName = "interactions"

func init() {
	application.RegisterModule(ModuleName, func() application.Module { return &Module{} })
}

// Module is the interactions application module: it owns the service,
// registers the AskUserQuestion and ExitPlanMode tools, hides
// ExitPlanMode outside plan mode, and cancels interactions left pending
// by a restart. Protocol routes (internal/server/routes_interactions.go)
// reach it through Services.Module(ModuleName).
type Module struct {
	app *application.Services
	svc *Service
}

// Name implements application.Module.
func (m *Module) Name() string { return ModuleName }

// Init implements application.Module.
func (m *Module) Init(s *application.Services) error {
	m.app = s
	cfg := s.Config()
	var plans *PlanStore
	if cfg.DataDir != "" {
		plans = NewPlanStore(filepath.Join(cfg.DataDir, "plans"))
		plans.DirFor = m.plansDirectory
		plans.NameFor = func(sessionID, dir string) string {
			return s.PlanFileName(context.Background(), sessionID, dir, "")
		}
	}
	m.svc = NewService(s.DB(), committer{ev: s.Events()}, plans, cfg.Permissions.InteractionTimeout.D())
	m.svc.SetTurnHook(s.SetTurnWaiting)
	m.svc.SetShutdownProbe(s.ShuttingDown)
	s.SetGoalApprover(m.approveGoal)
	s.RegisterToolProvider(func(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
		return []tools.Tool{
			builtin.NewAskUserQuestionWith(m.askQuestion, builtin.AskOptions{
				Extended: cfg.Tools.AskUserQuestion.Extended, PreviewFormat: cfg.Tools.AskUserQuestion.PreviewFormat,
				// A print-mode session (application.ConfigNonInteractive).
				SDK: info.Config["mcp_non_interactive"] == "true",
			}),
			builtin.NewExitPlanMode(m.exitPlanMode),
			builtin.NewEnterPlanMode(m.enterPlanMode, m.validateEnterPlanMode),
		}, nil
	})
	if plans != nil {
		s.SetPlanFiles(func(sessionID string) (string, bool) {
			path, err := plans.Path(sessionID)
			if err != nil {
				return "", false
			}
			_, serr := facts.Cached.Stat(path) // PERF-DMN-15
			return path, serr == nil
		})
	}
	s.AddHooks(&agent.Hooks{
		UnavailableTexts: map[string]string{builtin.ToolExitPlanMode: notInPlanMode},
	})
	return nil
}

// Recover implements application.Module: no tool survives a restart, so
// every pending interaction is cancelled (the core interrupts its turn).
func (m *Module) Recover(ctx context.Context) error {
	_, err := m.svc.Recover(ctx)
	return err
}

// Close implements application.Module.
func (m *Module) Close(context.Context) error {
	m.svc.SetShutdown(true)
	return nil
}

// Service returns the interaction service.
func (m *Module) Service() *Service { return m.svc }

// committer adapts the application event service to Committer.
type committer struct{ ev *application.EventService }

func (c committer) Commit(ctx context.Context, sessionID string, fn func(tx *sqlite.Tx) error, evs ...Event) error {
	out := make([]application.Event, 0, len(evs))
	for _, e := range evs {
		out = append(out, application.NewEvent(e.Type, e.Payload))
	}
	_, err := c.ev.Commit(ctx, sessionID, fn, out...)
	return err
}

// notInPlanMode answers ExitPlanMode outside plan mode (Claude Code's
// ExitPlanMode text, sxh tool name), whether the loop refuses the hidden
// tool or the tool itself runs.
const notInPlanMode = "You are not in plan mode. To enter plan mode, call the EnterPlanMode tool first. If your plan was already approved, continue with implementation."

// validateEnterPlanMode refuses EnterPlanMode in a subagent before the
// user is asked (Claude Code's text).
func (m *Module) validateEnterPlanMode(ctx context.Context) string {
	call, ok := tools.CallFrom(ctx)
	if !ok || call.SessionID == "" {
		return ""
	}
	sess, err := m.app.SessionGet(ctx, call.SessionID)
	if err == nil && sess.ParentSessionID != "" {
		return "Only the main session can enter plan mode."
	}
	return ""
}

// enterPlanMode implements EnterPlanMode: the permission gate has asked
// the user (permissions.EnterPlanModeTool), so the session switches to
// plan mode.
func (m *Module) enterPlanMode(ctx context.Context) (tools.Result, error) {
	call, ok := tools.CallFrom(ctx)
	if !ok || call.SessionID == "" {
		return errResult("EnterPlanMode needs a session"), nil
	}
	if msg := m.validateEnterPlanMode(ctx); msg != "" {
		return errResult("%s", msg), nil
	}
	mode, _, err := m.app.PermissionMode(ctx, call.SessionID)
	if err != nil {
		return errResult("EnterPlanMode: %v", err), nil
	}
	if mode != permissions.ModePlan {
		if _, err := m.app.SessionConfigure(ctx, call.SessionID, map[string]string{permissions.SessionConfigKey: string(permissions.ModePlan)}, "model"); err != nil {
			return errResult("could not enter plan mode: %v", err), nil
		}
	}
	return tools.Result{Output: builtin.EnterPlanModeResult, Data: map[string]any{"mode": string(permissions.ModePlan), "previous_mode": string(mode)}}, nil
}

// Answer records an answer from an authorised client (the route checked
// the role). Approving a plan switches the session's permission mode to
// the answer's next_mode in the same transaction, serialized with the
// session actor.
func (m *Module) Answer(ctx context.Context, id, by string, raw json.RawMessage, idempotencyKey string) (*sqlite.Interaction, error) {
	in, err := m.svc.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if Kind(in.Kind) != KindPlan {
		return m.svc.Answer(ctx, id, by, raw, AnswerOptions{IdempotencyKey: idempotencyKey})
	}
	opts := AnswerOptions{
		IdempotencyKey: idempotencyKey,
		Prepare: func(cur *sqlite.Interaction, plan *PlanAnswer) (TxExtra, error) {
			if plan == nil || !plan.Approved {
				return TxExtra{}, nil
			}
			sessionID, next := cur.SessionID, plan.NextMode
			if next == NextModeAuto {
				sess, err := m.app.SessionGet(ctx, sessionID)
				if err != nil {
					return TxExtra{}, err
				}
				if ok, source := m.app.AutoModeAvailable(ctx, sess); !ok {
					return TxExtra{}, fmt.Errorf("%w: next_mode auto: auto mode is disabled by %s", ErrInvalid, source)
				}
			}
			return TxExtra{InTx: func(ctx context.Context, tx *sqlite.Tx) error {
				return m.app.SetPermissionModeTx(ctx, tx, sessionID, next, by)
			}}, nil
		},
	}
	out, err := m.app.RunInSession(ctx, in.SessionID, func(ctx context.Context) (any, error) {
		return m.svc.Answer(ctx, id, by, raw, opts)
	})
	if err != nil {
		return nil, err
	}
	return out.(*sqlite.Interaction), nil
}

// PlanUpdate replaces a session's plan file (plan.update) and records
// plan.updated.
func (m *Module) PlanUpdate(ctx context.Context, sessionID, content, by string) (Plan, error) {
	if _, err := m.app.SessionGet(ctx, sessionID); err != nil {
		return Plan{}, err
	}
	if m.svc.Plans() == nil {
		return Plan{}, fmt.Errorf("%w: plan files are not configured", ErrInvalid)
	}
	p, err := m.svc.Plans().Write(sessionID, content)
	if err != nil {
		return Plan{}, err
	}
	if err := m.app.Events().Durable(ctx, sessionID, event.PlanUpdated, map[string]any{
		"session_id": sessionID, "by": by, "bytes": len(content), "path": p.Path,
	}); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// PlanGet returns a session's plan file (plan.get).
func (m *Module) PlanGet(ctx context.Context, sessionID string) (Plan, error) {
	if _, err := m.app.SessionGet(ctx, sessionID); err != nil {
		return Plan{}, err
	}
	if m.svc.Plans() == nil {
		return Plan{}, fmt.Errorf("%w: plan files are not configured", ErrInvalid)
	}
	return m.svc.Plans().Read(sessionID)
}

func errResult(format string, args ...any) tools.Result {
	return tools.Result{Output: fmt.Sprintf(format, args...), IsError: true}
}

func decodeStrict(input json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// askQuestion implements AskUserQuestion.
func (m *Module) askQuestion(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	call, ok := tools.CallFrom(ctx)
	if !ok || call.SessionID == "" {
		return errResult("AskUserQuestion needs a session"), nil
	}
	var p QuestionPayload
	if err := decodeStrict(builtin.NormalizeAskInput(input), &p); err != nil {
		return errResult("invalid AskUserQuestion input: %v", err), nil
	}
	ask := m.app.Config().Tools.AskUserQuestion
	p.PreviewFormat = ""
	if ask.PreviewFormat == "html" {
		p.PreviewFormat = "html"
	}
	if !ask.Extended && p.extended() {
		return errResult("invalid AskUserQuestion input: title, kind and the text and number question fields are not available here"), nil
	}
	if n := len(p.Questions); n > MaxQuestions && !ask.Extended {
		// The terminal form takes 1-4 questions; the extended form 1-8
		// (Claude Code 2.1.352).
		return errResult("invalid AskUserQuestion input: between 1 and %d questions are required", MaxQuestions), nil
	}
	if err := p.Validate(); err != nil {
		if errors.Is(err, ErrTooLong) {
			// Claude Code 2.1.353: the user is not asked.
			return tools.Result{Output: "<tool_use_error>" + QuestionTooLong + "</tool_use_error>", IsError: true}, nil
		}
		return errResult("invalid AskUserQuestion input: %v", trimErr(err)), nil
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return errResult("invalid AskUserQuestion input: %v", err), nil
	}
	asked := time.Now()
	out, err := m.svc.Ask(ctx, Request{SessionID: call.SessionID, TurnID: call.TurnID, CallID: call.CallID, Kind: KindQuestion, Payload: payload})
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		return errResult("could not ask the user: %v", err), nil
	}
	// wait_ms is the time the dialog was open: Claude Code's hooks get a
	// duration_ms without it.
	data := map[string]any{"interaction_id": out.Interaction.ID, "state": out.State, "wait_ms": time.Since(asked).Milliseconds()}
	switch out.State {
	case sqlite.InteractionAnswered:
		var a QuestionAnswer
		if err := json.Unmarshal(out.Answer, &a); err != nil {
			return errResult("could not read the answer: %v", err), nil
		}
		data["answers"] = json.RawMessage(out.Answer)
		if a.AFKTimeoutMs > 0 {
			// The client's dialog continued by itself (Claude Code's
			// afkTimeoutMs): not an error, the model goes on.
			data["afk_timeout_ms"] = a.AFKTimeoutMs
		}
		data[tools.DataToolUseResult] = questionResultObject(input, p, &a)
		res := tools.Result{Output: QuestionResult(p, a), Data: data}
		if len(a.Images) > 0 {
			// Claude Code's contentBlocks: the answer's text, then the
			// images pasted into the dialog.
			res.Parts = []tools.Part{{Type: tools.PartText, Text: res.Output}}
			for _, im := range a.Images {
				if im.Error != "" {
					res.Parts = append(res.Parts, tools.Part{Type: tools.PartText, Text: tools.UnusableImageText(im.Error)})
					continue
				}
				res.Parts = append(res.Parts, tools.Part{Type: tools.PartImage, MediaType: im.MediaType, Data: im.Data})
			}
			data["images"] = len(a.Images)
			data["answers"] = PublicAnswer(out.Answer)
		}
		return res, nil
	case sqlite.InteractionExpired:
		return tools.Result{Output: "Nobody answered the questions in time. Continue with your best judgment and state the assumptions you make.", Data: data, IsError: true}, nil
	}
	if out.Note == ReasonNotAnswered {
		data[tools.DataToolUseResult] = questionResultObject(input, p, nil)
	}
	return m.questionDeclined(ctx, call.SessionID, p, out, data), nil
}

// questionResultObject is an AskUserQuestion result as Claude Code's
// tool_use_result has it (2.1.358, live, parity runs sdk/question and
// sdk/unanswered): the questions as asked, the answers by question
// text, and the annotations when there are any. a nil: nobody could be
// asked, every question is annotated as skipped.
func questionResultObject(input json.RawMessage, p QuestionPayload, a *QuestionAnswer) map[string]any {
	var in struct {
		Questions json.RawMessage `json:"questions"`
	}
	_ = json.Unmarshal(input, &in)
	if len(in.Questions) == 0 {
		in.Questions = json.RawMessage("[]")
	}
	answers, notes := map[string]string{}, map[string]Annotation{}
	for _, q := range p.Questions {
		if a == nil {
			notes[q.Question] = Annotation{Unanswered: "skipped"}
			continue
		}
		if v, ok := a.Answers[q.Question]; ok {
			answers[q.Question] = strings.Join(v.Labels, ", ")
			if v.Other != "" {
				answers[q.Question] = v.Other
			}
		}
		if an, ok := a.Annotations[q.Question]; ok && an != (Annotation{}) {
			notes[q.Question] = an
		}
	}
	res := map[string]any{"questions": in.Questions, "answers": answers}
	if len(notes) > 0 {
		res["annotations"] = notes
	}
	return res
}

// ReasonNotAnswered is the cancel reason of a question dialog whose
// call was allowed although nobody could answer it; QuestionsNotAnswered
// is what the model is told then (Claude Code's words).
const (
	ReasonNotAnswered    = "not answered"
	QuestionsNotAnswered = "The user did not answer the questions."
)

// ReasonChatAboutThis is the interaction.cancel reason of a question
// dialog's "Chat about this" row: the model is told the user wants to
// clarify the questions, and the turn goes on.
const ReasonChatAboutThis = "chat about this"

// questionDeclined is AskUserQuestion's result when the questions were
// declined, as Claude Code 2.1.337 gives it. Esc rejects the call and
// interrupts the turn (tools.UserRejected: no further model request, so
// no Stop hook); "Chat about this" rejects it with the user's wish to
// clarify and the model answers. Neither is a tool failure: the call
// did not run, so no PostToolUse or PostToolUseFailure hook follows. A
// subagent's turn goes on with Claude Code's subagent wording, and a
// hook's or a permission prompt tool's refusal keeps its reason.
func (m *Module) questionDeclined(ctx context.Context, sessionID string, p QuestionPayload, out Outcome, data map[string]any) tools.Result {
	if out.Note == ReasonNotAnswered {
		// The call was allowed where nobody can be shown the questions
		// (-p with a --permission-prompt-tool that allows it without
		// answers): Claude Code 2.1.351 and 2.1.353's result, not an
		// error.
		return tools.Result{Output: QuestionsNotAnswered, Data: data}
	}
	if strings.HasPrefix(out.By, "hook:") || strings.HasPrefix(out.By, "tool:") {
		text := "The user declined to answer the questions. Do not ask them again right away; continue with what you know or ask what they want instead."
		if note := strings.TrimSpace(out.Note); note != "" && note != ReasonDeclined {
			text = note
		}
		return tools.Result{Output: text, Data: data, IsError: true}
	}
	sub := false
	if sess, err := m.app.SessionGet(ctx, sessionID); err == nil && sess.Kind == session.KindSubagent {
		sub = true
	}
	switch {
	case out.Note == ReasonChatAboutThis && sub:
		return tools.Result{Output: SubagentDeniedSaid + ClarifyText(p), Data: data, IsError: true, NotRun: true}
	case out.Note == ReasonChatAboutThis:
		return tools.Result{Output: PlanRejectedSaid + ClarifyText(p), Data: data, IsError: true, NotRun: true}
	case sub:
		return tools.Result{Output: SubagentDeclined, Data: data, IsError: true, NotRun: true}
	}
	return tools.Result{Output: PlanRejected, Data: data, IsError: true, NotRun: true}
}

// Claude Code's results of a call the user refused in a subagent (the
// first 2.1.354's, the second since 2.1.337).
const (
	SubagentDeclined   = "Permission for this tool use was denied. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). The user declined it."
	SubagentDeniedSaid = "Permission for this tool use was denied. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). The user said:\n"
)

// ClarifyText is what Claude Code 2.1.337 tells the model when the user
// chose "Chat about this" on a question dialog.
func ClarifyText(p QuestionPayload) string {
	var b strings.Builder
	b.WriteString("The user wants to clarify these questions.\n" +
		"    This means they may have additional information, context or questions for you.\n" +
		"    Take their response into account and then reformulate the questions if appropriate.\n" +
		"    Start by asking them what they would like to clarify.\n\n" +
		"    Questions asked:")
	for _, q := range p.Questions {
		b.WriteString("\n- \"" + q.Question + "\"\n  (No answer provided)")
	}
	return b.String()
}

// PlanNotShown is the error result of an ExitPlanMode call that gives a
// plan in its input while the session has no plan file at path (Claude
// Code 2.1.352's words, with the tags of its input errors).
func PlanNotShown(path string) string {
	return "<tool_use_error>The user was not shown your plan: this tool shows them the plan file, not a plan in its input, and there is no file at " + path +
		". Write the whole plan to that file, then call this tool again. If you can't write files, give the plan in your reply, then call this tool with no input.</tool_use_error>"
}

// PlanNobodyAnswers is the error result of an ExitPlanMode call where
// nobody can be asked (Claude Code 2.1.358: the dialog's question).
const PlanNobodyAnswers = "Exit plan mode?"

// exitPlanMode implements ExitPlanMode.
func (m *Module) exitPlanMode(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	call, ok := tools.CallFrom(ctx)
	if !ok || call.SessionID == "" {
		return errResult("ExitPlanMode needs a session"), nil
	}
	mode, source, err := m.app.PermissionMode(ctx, call.SessionID)
	if err != nil {
		return errResult("ExitPlanMode: %v", err), nil
	}
	if mode != permissions.ModePlan {
		return errResult("%s", notInPlanMode), nil
	}
	if ag := m.app.Agents(); ag != nil && ag.IsTeammate(ctx, call.SessionID) {
		return m.teammatePlan(ctx, call, input)
	}
	if source == permissions.ModeSourceParent {
		return errResult("Only the main conversation can ask for plan approval in this session. Give your plan in your final message."), nil
	}
	// Claude Code's input: allowedPrompts (deprecated, ignored). The plan
	// is the session's plan file, which the model wrote with Write and
	// Edit; the user is shown that file, never a plan given in the
	// input. A call that carries a plan while there is no plan file is
	// refused with Claude Code 2.1.352's text (D352-34; live, 2.1.353):
	// it used to open the approval of a blank plan there (and sxh
	// 0.1.34's form saved the input as the file). A call with no plan
	// in its input and no file opens the approval: the plan is in the
	// reply above it.
	var in struct {
		Plan string `json:"plan"`
	}
	_ = json.Unmarshal(input, &in)
	given := strings.TrimSpace(in.Plan) != ""
	in.Plan = ""
	plans := m.svc.Plans()
	payload := PlanPayload{}
	if plans != nil {
		cur, err := plans.Read(call.SessionID)
		if err != nil {
			return errResult("could not read the plan file: %v", err), nil
		}
		if cur.Exists {
			in.Plan = cur.Content
			if strings.TrimSpace(cur.Content) != "" {
				payload.PlanPath = cur.Path
			}
		} else if given {
			return tools.Result{Output: PlanNotShown(cur.Path), IsError: true}, nil
		}
	}
	if len(in.Plan) > MaxPlanBytes {
		return errResult("The plan is %d bytes, over the %d that the user's approval card can carry. Shorten the plan and call this tool again.", len(in.Plan), MaxPlanBytes), nil
	}
	if m.app.NobodyAnswers(ctx, call.SessionID) {
		// A subagent in plan mode of its own (its agent file) in a print
		// run: nobody can approve, and Claude Code 2.1.358 answers the
		// question itself as the error; plan mode stays (live,
		// auto-agent-special).
		return tools.Result{Output: PlanNobodyAnswers, IsError: true}, nil
	}
	payload.Plan = in.Plan
	if sess, err := m.app.SessionGet(ctx, call.SessionID); err == nil {
		payload.AutoMode, _ = m.app.AutoModeAvailable(ctx, sess)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return errResult("invalid plan: %v", err), nil
	}
	out, err := m.svc.Ask(ctx, Request{SessionID: call.SessionID, TurnID: call.TurnID, CallID: call.CallID, Kind: KindPlan, Payload: raw})
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		return errResult("could not present the plan: %v", err), nil
	}
	data := map[string]any{"interaction_id": out.Interaction.ID, "state": out.State, "plan_path": payload.PlanPath}
	switch out.State {
	case sqlite.InteractionAnswered:
		var a PlanAnswer
		if err := json.Unmarshal(out.Answer, &a); err != nil {
			return errResult("could not read the decision: %v", err), nil
		}
		content, edited := in.Plan, false
		if plans != nil {
			if cur, err := plans.Read(call.SessionID); err == nil && cur.Exists {
				content, edited = cur.Content, cur.Content != in.Plan
			}
		}
		data["approved"], data["next_mode"], data["edited"] = a.Approved, a.NextMode, edited
		if a.Approved {
			// Claude Code names the session from the approved plan.
			m.app.NameSessionFromPlan(ctx, call.SessionID, content)
		}
		return tools.Result{Output: PlanResult(a, content, payload.PlanPath, edited), Data: data, IsError: !a.Approved}, nil
	case sqlite.InteractionExpired:
		return tools.Result{Output: PlanRejected, Data: data, IsError: true}, nil
	}
	return tools.Result{Output: PlanRejected, Data: data, IsError: true}, nil
}

// teammatePlan is ExitPlanMode in a teammate of an agent team (Claude
// Code 2.1.337): nobody is asked here. The plan file goes to the team
// lead as a plan_approval_request and the teammate waits for the
// lead's plan_approval_response (application.SubmitTeammatePlan).
func (m *Module) teammatePlan(ctx context.Context, call tools.CallContext, input json.RawMessage) (tools.Result, error) {
	plans := m.svc.Plans()
	if plans == nil {
		return errResult("plan files are not configured"), nil
	}
	var in struct {
		Plan string `json:"plan"`
	}
	_ = json.Unmarshal(input, &in)
	cur, err := plans.Read(call.SessionID)
	if err != nil {
		return errResult("could not read the plan file: %v", err), nil
	}
	if strings.TrimSpace(in.Plan) != "" && in.Plan != cur.Content {
		// A plan passed in the call (older conversations) is saved first.
		if cur, err = plans.Write(call.SessionID, in.Plan); err != nil {
			return errResult("could not save the plan: %v", err), nil
		}
	}
	res, _ := m.app.Agents().SubmitTeammatePlan(ctx, call.SessionID, cur.Path, cur.Content)
	return res, nil
}

// ElicitRequest is an MCP server's elicitation/create, routed to the
// session whose tool call is running on that server.
type ElicitRequest struct {
	SessionID, TurnID, CallID string
	Server, Tool              string
	Message                   string
	RequestedSchema           json.RawMessage
	// Mode "url" asks the user to open URL (ElicitationID names the
	// request in the server's completion notification).
	Mode, URL, ElicitationID string
	// Purpose: PurposeSignIn for sxh's sign-in request (url mode).
	Purpose string
}

// Elicit raises an elicitation interaction and waits for its outcome. It
// returns the MCP result ({action, content?}): accept or decline from an
// answer, cancel when the user cancels, the interaction expires or ctx
// ends (the request was cancelled or the connection closed). An invalid
// request (unsupported schema) is an error, answered to the server as a
// JSON-RPC error.
//
// Under permissions.denyInsteadOfPrompting nobody is asked: the request
// is cancelled at once, as in Claude Code (sxh has no Elicitation hook
// that could answer it).
func (m *Module) Elicit(ctx context.Context, req ElicitRequest) (map[string]any, error) {
	if m.app != nil && m.app.DenyInsteadOfPrompting(ctx, req.SessionID) {
		return map[string]any{"action": ActionCancel}, nil
	}
	payload := ElicitationPayload{Server: req.Server, Message: req.Message, RequestedSchema: req.RequestedSchema, Mode: "form", Tool: req.Tool}
	if req.Mode == "url" {
		payload.Mode, payload.URL, payload.ElicitationID, payload.RequestedSchema = "url", req.URL, req.ElicitationID, nil // no form
		payload.Purpose = req.Purpose
	}
	if len(payload.RequestedSchema) == 0 || string(payload.RequestedSchema) == "null" {
		payload.RequestedSchema = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	if err := payload.Validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	out, err := m.svc.Ask(ctx, Request{SessionID: req.SessionID, TurnID: req.TurnID, CallID: req.CallID, Kind: KindElicitation, Payload: raw})
	if err != nil {
		if ctx.Err() != nil {
			return map[string]any{"action": ActionCancel}, nil
		}
		return nil, err
	}
	res := ElicitationResult(out)
	if req.Mode == "url" {
		delete(res, "content") // a url-mode answer carries no form
	}
	return res, nil
}

// PendingElicitation reports whether an MCP input request of a session
// waits for an answer, and the server that asked.
func (m *Module) PendingElicitation(ctx context.Context, sessionID string) (server string, ok bool) {
	list, err := m.svc.List(ctx, sessionID, "PENDING")
	if err != nil {
		return "", false
	}
	for _, in := range list {
		if in.Kind == string(KindElicitation) {
			var p ElicitationPayload
			_ = json.Unmarshal(in.Payload, &p)
			return p.Server, true
		}
	}
	return "", false
}

// trimErr drops the package prefix of a validation error for the model.
func trimErr(err error) string {
	msg := err.Error()
	prefix := ErrInvalid.Error() + ": "
	if len(msg) > len(prefix) && msg[:len(prefix)] == prefix {
		return msg[len(prefix):]
	}
	return msg
}

// IsInvalid reports whether err is a validation error (invalid params).
func IsInvalid(err error) bool { return errors.Is(err, ErrInvalid) }
