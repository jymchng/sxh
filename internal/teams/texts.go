package teams

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Claude Code 2.1.339's texts of agent teams (captured from the live
// binary, docs/cc-parity/captures/teams, and its bundle).
const (
	// SpawnedText is the Agent tool's result for a new teammate.
	SpawnedText = "Spawned successfully. (This tool result is internal metadata — never quote or paste any part of it, including the ID below, into a user-facing reply.)\nagent_id: %s\nname: %s\nThe agent is now running and will receive instructions via mailbox."

	// NestedTeammate refuses a teammate's Agent call with a name.
	NestedTeammate = "Teammates cannot spawn other teammates — the team roster is flat. To spawn a subagent instead, omit the `name` parameter."
	// NoBackground refuses a teammate's background Agent call.
	NoBackground = "In-process teammates cannot spawn background agents. Use run_in_background=false for synchronous subagents."

	// ProtocolOff: a structured message without agent teams.
	ProtocolOff = "<tool_use_error>InputValidationError: SendMessage failed due to the following issue:\nThe parameter `message` type is expected as `string` but provided as `object`</tool_use_error>"

	// NotReachable answers a protocol message to a name that is no
	// teammate's ("main" in a print run, 2.1.358).
	NotReachable = "No agent named '%s' is reachable.\nA teammate is addressed by its name: check the spelling against your team roster."

	// Shutdown texts.
	ShutdownRequestSent    = "Shutdown request sent to %s. Request ID: %s"
	ShutdownUnknownRequest = "No shutdown request with that ID from your team lead has reached this session, so nothing was done and you keep running. If your team lead asked you to shut down, reply with the requestId copied exactly from its message."
	ShutdownNotTeammate    = "Only a teammate can approve a shutdown request, and this session is not running as one. Nothing was sent. To shut down a teammate, send that teammate a shutdown_request message. The teammate is the one that approves it."
	ShutdownApproved       = "Shutdown approved. Sent confirmation to team-lead. Agent %s is now exiting."
	ShutdownRejected       = "Shutdown rejected. Reason: \"%s\". Continuing to work."
	ShutdownReasonRequired = "reason is required when rejecting a shutdown request"
	ShutdownToLead         = "shutdown_response must be sent to \"team-lead\""
	// ShutdownInstruction follows a shutdown request in the teammate's
	// envelope.
	ShutdownInstruction = "This is a shutdown request. To approve it, call SendMessage with exactly this input, where \"message\" is a JSON object rather than a string: %s. Approving ends your process; a plain-text acknowledgment does not shut you down. To decline, for example because you're mid-task, send the same input with \"approve\": false and a \"reason\"."

	// Plan approval texts (Claude Code 2.1.337 bundle; the strings are
	// still in 2.1.346).
	PlanApproved      = "Plan approved for %s. They will receive the approval and can proceed with implementation."
	PlanRejected      = "Plan rejected for %s with feedback: \"%s\""
	PlanApproveLead   = "Only the team lead can approve plans. Teammates cannot approve their own or other plans."
	PlanRejectLead    = "Only the team lead can reject plans. Teammates cannot reject their own or other plans."
	PlanApproveFailed = "Failed to write the plan approval to %s's inbox — nothing was sent. Try again."
	PlanRejectFailed  = "Failed to write the plan rejection to %s's inbox — nothing was sent. Try again."
	PlanUnknownTarget = "No teammate named '%s' is currently on team '%s'."
	// PlanApprovedNote and PlanRejectedNote are what a teammate's model
	// reads for the lead's answer (Claude Code's ymo); PlanVerdict builds
	// them.
	PlanApprovedNote = "[Plan Approved] You can now proceed with implementation"
	PlanRejectedNote = "[Plan Rejected] Please revise your plan"
	planApprovedHead = "[Plan Approved] "
	planRejectedHead = "[Plan Rejected] "
	// PlanRejectDefault is the feedback of a rejection that gives none.
	PlanRejectDefault = "Plan needs revision"
	// PlanMismatch is the feedback a teammate reads when the lead's
	// answer names another request than the one it waits on.
	PlanMismatch = "The team lead's answer did not match this plan request, so it was not used. Call ExitPlanMode again to resubmit your plan for approval."
	// PlanSubmitted is ExitPlanMode's result for a teammate whose plan
	// went to its lead (plan file path, request id).
	PlanSubmitted = "Your plan has been submitted to the team lead for approval.\n\nPlan file: %s\n\n**What happens next:**\n1. Wait for the team lead to review your plan\n2. You will receive a message in your inbox with approval/rejection\n3. If approved, you can proceed with implementation\n4. If rejected, refine your plan based on the feedback\n\n**Important:** Do NOT proceed until you receive approval. Check your inbox for response.\n\nRequest ID: %s"
	// PlanNoFile: a teammate called ExitPlanMode without a plan.
	PlanNoFile = "No plan file found at %s. Please write your plan to this file before calling ExitPlanMode."
	// PlanSubmitFailed: the request could not reach the lead's mailbox.
	PlanSubmitFailed = "Failed to write the plan approval request to the lead's inbox — plan not submitted; try again"
	// PlanMovedOut is what a teammate waiting for its lead reads when a
	// person moves it out of plan mode.
	PlanMovedOut = "The person moved you out of plan mode. Continue your work."
	// PlanFeedbackMax bounds the feedback a teammate reads (Claude
	// Code's _be).
	PlanFeedbackMax = 4000

	// SentToInbox is the message of a successful send to a member.
	SentToInbox = "Message sent to %s's inbox. If %s is busy, it will not see this message until its current turn ends."
	// UnknownMember: no member of that name.
	UnknownMember = "No teammate named '%s' is currently on team '%s'. Spawn a new one or use the agent ID."

	// Addendum is the teammate's system prompt section (Claude Code's
	// "# Agent Teammate Communication").
	Addendum = "# Agent Teammate Communication\n\nIMPORTANT: You are running as an agent in a team. To communicate with anyone on your team, use the SendMessage tool with `to: \"<name>\"` to send messages to specific teammates.\n\nJust writing a response in text is not visible to others on your team - you MUST use the SendMessage tool.\n\nThe user interacts primarily with the team lead. Your work is coordinated through the task system and teammate messaging.\n"

	// AgentToolTeammateLine replaces the report line of the Agent
	// tool's text in a teammate, and AgentToolTeammateLimit follows the
	// isolation bullets there.
	AgentToolReportLine    = "- The agent's final report is not shown to the user — relay what matters."
	AgentToolTeammateLine  = "- The agent's final message is returned to you as the tool result; it is not shown to the user — relay what matters."
	AgentToolTeammateLimit = "- `run_in_background` and `name` are unavailable here — only synchronous subagents."
)

// SendInboxException is the sentence SendMessage's text gains with agent
// teams turned on (Claude Code 2.1.358), after SendInboxExceptionAfter.
const (
	SendInboxExceptionAfter = "(its `ListAgents` row says whether it is busy or idle right now)."
	SendInboxException      = " Exception: when the result says \"Message sent to <name>'s inbox\", a busy teammate or team lead sees that message only after its current turn ends."
)

// SendProtocolSection ends SendMessage's text with agent teams on
// (Claude Code 2.1.337; still in 2.1.346).
const SendProtocolSection = "\n\n## Protocol responses (legacy)\n\nIf you receive a JSON message with `type: \"shutdown_request\"` or `type: \"plan_approval_request\"`, respond with the matching `_response` type — echo the `request_id`, set `approve` true/false:\n\n```json\n{\"to\": \"team-lead\", \"message\": {\"type\": \"shutdown_response\", \"request_id\": \"...\", \"approve\": true}}\n{\"to\": \"researcher\", \"message\": {\"type\": \"plan_approval_response\", \"request_id\": \"...\", \"approve\": false, \"feedback\": \"add error handling\"}}\n```\n\nApproving shutdown terminates your process. Rejecting plan sends the teammate back to revise. Don't originate `shutdown_request` unless asked. Don't send structured JSON status messages — report progress through your task tools if you have them, otherwise in plain prose."

// Agent tool parameters that agent teams add (Claude Code 2.1.339's
// schema with teams on).
const (
	SchemaName     = `{"description":"Name for the spawned agent. Makes it addressable via SendMessage({to: name}) while running.","type":"string","pattern":"^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$"}`
	SchemaTeamName = `{"description":"Deprecated; ignored. The session has a single implicit team.","type":"string"}`
	SchemaMode     = `{"description":"Deprecated; ignored. Subagents inherit the parent session's permission mode; agent-definition frontmatter may override it.","type":"string","enum":["acceptEdits","auto","bypassPermissions","default","dontAsk","plan"]}`
)

// SchemaMessage is SendMessage's message parameter with agent teams on:
// plain text, or one of the protocol objects (Claude Code 2.1.339).
const SchemaMessage = `{"default":"","anyOf":[{"description":"Plain text message content. The recipient's human sees only the FIRST LINE as a one-line preview until they expand it, so make the first line a clear, self-contained sentence saying what this is about — not a greeting, preamble, or bare @-mention.","type":"string"},{"anyOf":[{"type":"object","properties":{"type":{"type":"string","const":"shutdown_request"},"reason":{"type":"string"}},"required":["type"],"additionalProperties":false},{"type":"object","properties":{"type":{"type":"string","const":"shutdown_response"},"request_id":{"type":"string","minLength":1,"allOf":[{"pattern":"^[^\\n\\r]*$"},{"pattern":"^[\\s\\S]{0,300}$"}]},"approve":{"type":"boolean"},"reason":{"type":"string"}},"required":["type","request_id","approve"],"additionalProperties":false},{"type":"object","properties":{"type":{"type":"string","const":"plan_approval_response"},"request_id":{"type":"string","minLength":1,"allOf":[{"pattern":"^[^\\n\\r]*$"},{"pattern":"^[\\s\\S]{0,300}$"}]},"approve":{"type":"boolean"},"feedback":{"type":"string"}},"required":["type","request_id","approve"],"additionalProperties":false}]}]}`

// Envelope is Claude Code's <teammate-message> block.
func Envelope(from, color, summary, body string) string {
	open := `<teammate-message teammate_id="` + attr(from) + `"`
	if color != "" {
		open += ` color="` + attr(color) + `"`
	}
	if summary != "" {
		open += ` summary="` + attr(summary) + `"`
	}
	return open + ">\n" + closing.ReplaceAllString(strings.TrimRight(body, "\n"), `<\$1`) + "\n</teammate-message>"
}

var closing = regexp.MustCompile(`(?i)<(/\s*teammate-message)`)

func attr(s string) string {
	return strings.NewReplacer(`"`, "", "<", "", ">", "", "\n", " ", "\r", " ").Replace(s)
}

// EntryEnvelope renders a mailbox entry for its recipient.
func EntryEnvelope(e Entry) string {
	body := e.Text
	if p, ok := ParseProtocol(e.Text); ok && p.Type == "shutdown_request" {
		in := marshal(struct {
			To      string          `json:"to"`
			Message orderedResponse `json:"message"`
		}{LeadName, orderedResponse{Type: "shutdown_response", RequestID: p.RequestID, Approve: true}})
		body = e.Text + "\n\n" + fmt.Sprintf(ShutdownInstruction, in)
	}
	return Envelope(e.From, e.Color, e.Summary, body)
}

type orderedResponse struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Approve   bool   `json:"approve"`
}

// Protocol is a structured team message (Claude Code's protocol frames).
type Protocol struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId,omitempty"`
	From      string `json:"from,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Feedback  string `json:"feedback,omitempty"`
	Approve   *bool  `json:"approve,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
	// plan_approval_request
	PlanFilePath string `json:"planFilePath,omitempty"`
	PlanContent  string `json:"planContent,omitempty"`
	// plan_approval_response
	Approved       *bool  `json:"approved,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	PlanDigest     string `json:"planDigest,omitempty"`
}

// ParseProtocol reads a protocol frame from a mailbox text.
func ParseProtocol(text string) (Protocol, bool) {
	var p Protocol
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "{") || json.Unmarshal([]byte(t), &p) != nil {
		return p, false
	}
	switch p.Type {
	case "shutdown_request", "shutdown_approved", "shutdown_rejected", "plan_approval_request", "plan_approval_response", "idle_notification":
		return p, true
	}
	return p, false
}

// IdleNotification is the JSON a teammate sends the lead when it goes
// idle. With peerSummary (the teammate's last message to another
// teammate, "[to <peer>] <summary>") Claude Code writes summary in
// place of idleReason.
func IdleNotification(from string, now time.Time, peerSummary, result, failure string) string {
	type withReason struct {
		Type       string `json:"type"`
		From       string `json:"from"`
		Timestamp  string `json:"timestamp"`
		IdleReason string `json:"idleReason"`
		Result     string `json:"result,omitempty"`
		Error      string `json:"error,omitempty"`
	}
	type withSummary struct {
		Type      string `json:"type"`
		From      string `json:"from"`
		Timestamp string `json:"timestamp"`
		Summary   string `json:"summary"`
		Result    string `json:"result,omitempty"`
	}
	var v any
	switch {
	case failure != "":
		v = withReason{Type: "idle_notification", From: from, Timestamp: Timestamp(now), IdleReason: "failed", Error: failure}
	case peerSummary != "":
		v = withSummary{Type: "idle_notification", From: from, Timestamp: Timestamp(now), Summary: peerSummary, Result: result}
	default:
		v = withReason{Type: "idle_notification", From: from, Timestamp: Timestamp(now), IdleReason: "available", Result: result}
	}
	return marshal(v)
}

// IdleInterrupted is the idle notification of a teammate whose work a
// person interrupted (Claude Code 2.1.337's in-process runner:
// idleReason "interrupted", no result).
func IdleInterrupted(from string, now time.Time, peerSummary string) string {
	if peerSummary != "" {
		return IdleNotification(from, now, peerSummary, "", "")
	}
	return marshal(struct {
		Type       string `json:"type"`
		From       string `json:"from"`
		Timestamp  string `json:"timestamp"`
		IdleReason string `json:"idleReason"`
	}{"idle_notification", from, Timestamp(now), "interrupted"})
}

// ShutdownRequest is the frame the lead's shutdown_request becomes.
func ShutdownRequest(requestID, reason string, now time.Time) string {
	return marshal(struct {
		Type      string `json:"type"`
		RequestID string `json:"requestId"`
		From      string `json:"from"`
		Reason    string `json:"reason,omitempty"`
		Timestamp string `json:"timestamp"`
	}{"shutdown_request", requestID, LeadName, reason, Timestamp(now)})
}

// ShutdownRequestID is Claude Code's id of a shutdown request.
func ShutdownRequestID(target string, now time.Time) string {
	return fmt.Sprintf("shutdown-%d@%s", now.UnixMilli(), target)
}

// ShutdownAnswer is the frame a teammate's answer becomes in the lead's
// mailbox.
func ShutdownAnswer(approved bool, requestID, from, reason string, now time.Time) string {
	if approved {
		return marshal(struct {
			Type        string `json:"type"`
			RequestID   string `json:"requestId"`
			From        string `json:"from"`
			Timestamp   string `json:"timestamp"`
			PaneID      string `json:"paneId"`
			BackendType string `json:"backendType"`
		}{"shutdown_approved", requestID, from, Timestamp(now), PaneInProcess, BackendInProces})
	}
	return marshal(struct {
		Type      string `json:"type"`
		RequestID string `json:"requestId"`
		From      string `json:"from"`
		Reason    string `json:"reason"`
		Timestamp string `json:"timestamp"`
	}{"shutdown_rejected", requestID, from, reason, Timestamp(now)})
}

// SystemName is the sender of the harness's own team mail (Claude
// Code's "system").
const SystemName = "system"

// Texts SendMessage refuses a plain-text message with, when the text
// is a frame of the team protocol (Claude Code 2.1.337).
const (
	TextIsProtocolFrame  = `message text must not be a teammate protocol frame (permission/mode/plan/shutdown JSON) — to respond to a plan or shutdown request, use the structured object form ({"message": {"type": ...}}); otherwise send plain text`
	TextIsLifecycleFrame = "message text must not be a teammate lifecycle/task frame (idle/terminated/task/shutdown JSON) — send plain text instead"
)

// FrameRefusal is the refusal of a plain-text message that is a
// protocol frame ("" when it is none): only the harness writes those.
func FrameRefusal(text string) string {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "{") {
		return ""
	}
	var f struct {
		Type any `json:"type"`
	}
	if json.Unmarshal([]byte(t), &f) != nil {
		return ""
	}
	typ, _ := f.Type.(string)
	switch typ {
	case "permission_request", "permission_response", "sandbox_permission_request", "sandbox_permission_response",
		"shutdown_request", "shutdown_response", "shutdown_approved", "team_permission_update", "mode_set_request",
		"plan_approval_request", "plan_approval_response":
		return TextIsProtocolFrame
	case "idle_notification", "teammate_terminated", "task_assignment", "task_completed", "shutdown_rejected":
		return TextIsLifecycleFrame
	}
	return ""
}

// TaskAssignment is the frame the owner of a task is sent when
// TaskUpdate gives it the task (Claude Code's field order).
func TaskAssignment(taskID, subject, description, assignedBy string, now time.Time) string {
	return marshal(struct {
		Type        string `json:"type"`
		TaskID      string `json:"taskId"`
		Subject     string `json:"subject"`
		Description string `json:"description"`
		AssignedBy  string `json:"assignedBy"`
		Timestamp   string `json:"timestamp"`
	}{"task_assignment", taskID, subject, description, assignedBy, Timestamp(now)})
}

// TaskRef names a task in a notice.
type TaskRef struct{ ID, Subject string }

// TerminatedMessage is the notice of a teammate that left: "<name> has
// shut down." (or "was terminated."), and the tasks that went back to
// the list.
func TerminatedMessage(name string, terminated bool, unassigned []TaskRef) string {
	msg := name + " has shut down."
	if terminated {
		msg = name + " was terminated."
	}
	if len(unassigned) == 0 {
		return msg
	}
	list := make([]string, len(unassigned))
	for i, t := range unassigned {
		list[i] = fmt.Sprintf("#%s %q", t.ID, t.Subject)
	}
	return msg + fmt.Sprintf(" %d task(s) were unassigned: %s. Use TaskList to check availability and TaskUpdate with owner to reassign them to idle teammates.", len(unassigned), strings.Join(list, ", "))
}

// TeammateTerminated is the frame the lead is sent, from SystemName,
// when a teammate's approved shutdown is processed.
func TeammateTerminated(message string) string {
	return marshal(struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}{"teammate_terminated", message})
}

// IsTeammateTerminated reports such a frame.
func IsTeammateTerminated(text string) bool {
	var f struct {
		Type string `json:"type"`
	}
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "{") && json.Unmarshal([]byte(t), &f) == nil && f.Type == "teammate_terminated"
}

// PlanRequestID is Claude Code's id of a plan approval request:
// "plan_approval-<ms>@<name>@<team>".
func PlanRequestID(name, team string, now time.Time) string {
	return fmt.Sprintf("plan_approval-%d@%s", now.UnixMilli(), AgentID(name, team))
}

// PlanRequest is the frame a teammate's ExitPlanMode writes to the
// lead's mailbox (Claude Code's field order).
func PlanRequest(from, planFilePath, planContent, requestID string, now time.Time) string {
	return marshal(struct {
		Type         string `json:"type"`
		From         string `json:"from"`
		Timestamp    string `json:"timestamp"`
		PlanFilePath string `json:"planFilePath"`
		PlanContent  string `json:"planContent"`
		RequestID    string `json:"requestId"`
	}{"plan_approval_request", from, Timestamp(now), planFilePath, planContent, requestID})
}

// PlanResponse is the frame of the lead's answer in the teammate's
// mailbox. permissionMode (the mode the teammate works in once
// approved) and planDigest (PlanDigest of the plan the lead was shown)
// go with an approval.
func PlanResponse(requestID string, approved bool, feedback, permissionMode, planDigest string, now time.Time) string {
	return marshal(struct {
		Type           string `json:"type"`
		RequestID      string `json:"requestId"`
		Approved       bool   `json:"approved"`
		Feedback       string `json:"feedback,omitempty"`
		Timestamp      string `json:"timestamp"`
		PermissionMode string `json:"permissionMode,omitempty"`
		PlanDigest     string `json:"planDigest,omitempty"`
	}{"plan_approval_response", requestID, approved, feedback, Timestamp(now), permissionMode, planDigest})
}

// PlanDigest is the digest of a plan's text (hex SHA-256).
func PlanDigest(plan string) string {
	sum := sha256.Sum256([]byte(plan))
	return hex.EncodeToString(sum[:])
}

// PlanVerdict is the text a teammate's model reads for the lead's
// answer: "[Plan Approved] …" or "[Plan Rejected] …", the feedback cut
// at PlanFeedbackMax characters.
func PlanVerdict(approved bool, feedback string) string {
	if r := []rune(feedback); len(r) > PlanFeedbackMax {
		feedback = strings.TrimRight(string(r[:PlanFeedbackMax]), " \t\n") + "\n[truncated]"
	}
	switch {
	case approved && feedback != "":
		return planApprovedHead + feedback
	case approved:
		return PlanApprovedNote
	case feedback != "":
		return planRejectedHead + feedback
	}
	return PlanRejectedNote
}

// ParsePlanVerdict reads a PlanVerdict text back (clients draw the
// outcome from it).
func ParsePlanVerdict(text string) (approved bool, feedback string, ok bool) {
	t := strings.TrimSpace(text)
	switch {
	case t == PlanApprovedNote:
		return true, "", true
	case t == PlanRejectedNote:
		return false, "", true
	case strings.HasPrefix(t, planApprovedHead):
		return true, strings.TrimPrefix(t, planApprovedHead), true
	case strings.HasPrefix(t, planRejectedHead):
		return false, strings.TrimPrefix(t, planRejectedHead), true
	}
	return false, "", false
}

// Routing is the routing object of a send result.
type Routing struct {
	Sender      string `json:"sender"`
	SenderColor string `json:"senderColor,omitempty"`
	Target      string `json:"target"`
	TargetColor string `json:"targetColor,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Content     string `json:"content"`
}

// SendResult is SendMessage's result for a message to a member.
func SendResult(target, msgID string, r Routing) string {
	return marshal(struct {
		Success bool    `json:"success"`
		Message string  `json:"message"`
		MsgID   string  `json:"msg_id"`
		Routing Routing `json:"routing"`
	}{true, fmt.Sprintf(SentToInbox, target, target), msgID, r})
}

// RoutingContent is the routing preview of a message: Claude Code
// keeps 49 characters and "…" of a longer one (captured).
func RoutingContent(text string) string {
	r := []rune(text)
	if len(r) <= 50 {
		return text
	}
	return string(r[:49]) + "…"
}

// Result is a {success, message, ...} tool result.
func Result(success bool, message string, extra ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `{"success":%t,"message":%s`, success, marshal(message))
	for i := 0; i+1 < len(extra); i += 2 {
		fmt.Fprintf(&b, ",%s:%s", marshal(extra[i]), marshal(extra[i+1]))
	}
	b.WriteString("}")
	return b.String()
}

func marshal(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}
