package application

// A subagent that ended on an API error, a subagent whose model was
// switched, and the spending limit of a session tree, with Claude Code
// 2.1.337's texts (bundle: `Fqe` AgentApiErrorTerminationError, `gia`,
// `Fu`, the finalize note "This agent switched to", `Ct` in the Agent
// tool).

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// AgentAPIErrorHead starts the error of a subagent an API error ended.
const AgentAPIErrorHead = "Agent terminated early due to an API error"

// AgentPartialNote follows that error when the agent had already
// written something: the text below it is what it wrote before the
// error.
const AgentPartialNote = "Everything below is PARTIAL output recovered from the agent before it was cut off. The agent did NOT finish its task — treat these results as incomplete."

// agentAPIError is Claude Code's text for a child turn that an API
// error ended ("" when the turn did not fail on one). partial is true
// for the kinds whose partial output Claude Code hands on (rate_limit,
// overloaded, server_error).
func agentAPIError(tr *turn.Turn) (text string, partial bool) {
	code, _, ok := TurnErrorCode(tr)
	if !ok {
		return "", false
	}
	switch code {
	case ErrCodeRateLimit, ErrCodeOverloaded, ErrCodeServer:
		partial = true
	case ErrCodeTimeout, ErrCodeNetwork, ErrCodeAuth, ErrCodeBadRequest, ErrCodeProvider:
	default:
		return "", false
	}
	msg := TurnErrorMessage(tr) // Claude Code's text of the API error
	if msg == "" {
		msg = tr.Error
	}
	if msg == "" {
		msg = code
	}
	text = AgentAPIErrorHead + ": " + msg
	if facts := apiErrorFacts(tr); facts != "" {
		text += " (" + facts + ")"
	}
	return text, partial
}

// outputLimitFailure is Claude Code's text for a subagent whose reply
// was cut at the output limit until its continuations were spent ("" for
// any other turn). The turn itself ends with the API error as its last
// message (internal/runtime/agent); for the agent's caller that is a
// failure: Claude Code 2.1.358 answers the Agent call with this text as
// an error, and its notice says `failed` (live, auto-agent-ends).
func outputLimitFailure(tr *turn.Turn) string {
	msg := strings.TrimSpace(tr.Result)
	if tr.Status != turn.Completed || !strings.HasPrefix(msg, "API Error: Claude's response exceeded the ") || !strings.Contains(msg, " output token maximum.") {
		return ""
	}
	return AgentAPIErrorHead + ": " + msg + " (error type max_output_tokens)"
}

// agentFailure is that error for subagent.completed (feature
// agent_failure): Claude Code 2.1.354's text, and its message and facts
// apart, as its task_notification has them (nil when the turn did not
// fail on an API error).
func agentFailure(tr *turn.Turn) map[string]any {
	text, _ := agentAPIError(tr)
	if text == "" || TurnErrorMessage(tr) == "" {
		return nil
	}
	return map[string]any{"text": text, "message": TurnErrorMessage(tr), "details": apiErrorFacts(tr)}
}

// apiErrorFacts is what Claude Code 2.1.354 adds to that text, in
// brackets, for the model that reads it: "(error type rate_limit, HTTP 429, request id
// req_…, model sent to the API: claude-…)" (probe print/subagent-errors).
func apiErrorFacts(tr *turn.Turn) string {
	if TurnErrorMessage(tr) == "" {
		return "" // not an API error message
	}
	md := tr.Metadata
	class := md[MetaErrorClass]
	if class == "" {
		class = "unknown"
	}
	facts := []string{"error type " + class}
	if st := md[MetaErrorStatus]; st != "" {
		facts = append(facts, "HTTP "+st)
	}
	if id := md[MetaErrorRequestID]; id != "" {
		facts = append(facts, "request id "+id)
	}
	if model := md[MetaErrorModel]; model != "" {
		facts = append(facts, "model sent to the API: "+model)
	}
	return strings.Join(facts, ", ")
}

// AgentRefusedNote tells the parent what to do about a subagent the
// model's safeguards stopped.
const AgentRefusedNote = "Safeguards stopped this agent. Pass the message above on to the user. Don't do the agent's work yourself: safeguards cover this conversation too."

// partialReport is the last text a child wrote in a turn that did not
// complete ("" for none), scanned like a report.
func (m *AgentsModule) partialReport(ctx context.Context, turnID string) string {
	return agents.SanitizeReport(m.partialText(ctx, turnID))
}

// partialText is partialReport before the scan.
func (m *AgentsModule) partialText(ctx context.Context, turnID string) string {
	rows, err := m.s.db.SQL().QueryContext(ctx,
		`SELECT content FROM conversation_items WHERE turn_id = ? AND type = ? ORDER BY seq DESC LIMIT 20`,
		turnID, string(conversation.AssistantMessage))
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			return ""
		}
		var c struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(raw), &c) == nil && strings.TrimSpace(c.Text) != "" {
			return strings.TrimSpace(c.Text)
		}
	}
	return ""
}

// modelSwitchNote is Claude Code's line ahead of the report of an agent
// whose turn fell back to another model ("" when it did not).
func (m *AgentsModule) modelSwitchNote(ctx context.Context, childID, turnID string) string {
	evs, err := sqlite.HistoryRepo{}.LatestEventsTx(ctx, m.s.db.SQL(), childID, event.ModelFallback, 8)
	if err != nil {
		return ""
	}
	for _, ev := range evs { // newest first
		var p struct {
			TurnID string `json:"turn_id"`
			To     struct {
				Model string `json:"model"`
			} `json:"to"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.TurnID == turnID && p.To.Model != "" {
			return "⚠ This agent switched to " + p.To.Model + " because its earlier model could not be used.\n"
		}
	}
	return ""
}

// ConfigMaxBudgetUSD is the session config key holding the spending
// limit of a session and its subagents, in US dollars (Claude Code's
// --max-budget-usd; "sxh -p" sets it). At the limit the Agent tool
// starts no agent.
const ConfigMaxBudgetUSD = "max_budget_usd"

func validateMaxBudget(_ context.Context, c ConfigCheck) error {
	if c.Value == "" {
		return nil
	}
	if v, err := strconv.ParseFloat(c.Value, 64); err != nil || v <= 0 {
		return fmt.Errorf("%s: a positive amount in US dollars", c.Key)
	}
	return nil
}

// budgetOf is the spending limit of the session tree a session
// belongs to and what the tree has spent, in US dollars. limit is "" for
// a tree without one.
func (m *AgentsModule) budgetOf(ctx context.Context, sessionID string) (root *session.Session, spent float64, limit string, reached bool) {
	rootID := m.rootOf(ctx, sessionID)
	root, err := m.s.SessionGet(ctx, rootID)
	if err != nil {
		return nil, 0, "", false
	}
	raw := strings.TrimSpace(root.Config[ConfigMaxBudgetUSD])
	max, err := strconv.ParseFloat(raw, 64)
	if err != nil || max <= 0 {
		return root, 0, "", false
	}
	ids := []string{rootID}
	if kids, err := m.descendants(ctx, rootID); err == nil {
		for _, k := range kids {
			ids = append(ids, k.ID)
		}
	}
	usage, err := m.runs.UsageBySessionTx(ctx, m.s.db.SQL(), ids)
	if err != nil {
		return root, 0, raw, false
	}
	var micro int64
	for _, u := range usage {
		micro += u.CostMicroUSD
	}
	spent = float64(micro) / 1e6
	return root, spent, raw, spent >= max
}

// budgetRefusal is Claude Code's refusal of an Agent call in a session
// tree that has spent its budget ("" below the limit or without one).
func (m *AgentsModule) budgetRefusal(ctx context.Context, sessionID string) string {
	_, spent, limit, reached := m.budgetOf(ctx, sessionID)
	if !reached {
		return ""
	}
	return fmt.Sprintf("Budget limit reached ($%.2f spent of the $%s maximum). New agents cannot be started. Complete the remaining work directly with your tools, or wrap up with the results you already have.", spent, limit)
}

// haltOverBudget stops the background subagents of a headless session
// tree that has spent its budget, as "claude -p" does ("print budget
// halt"): the agents end without a notice of their own, and the root
// session's log gets agent.budget_halt with Claude Code's line for the
// standard error stream.
func (m *AgentsModule) haltOverBudget(ctx context.Context, sessionID string) {
	root, spent, limit, reached := m.budgetOf(ctx, sessionID)
	if !reached || root.Config[ConfigEntrypoint] != EntrypointHeadless {
		return
	}
	kids, err := m.descendants(ctx, root.ID)
	if err != nil {
		return
	}
	stopped := []string{}
	for _, k := range kids {
		if k.Kind != session.KindSubagent {
			continue
		}
		run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), k.ID)
		if err != nil || run.Status != sqlite.RunRunning || !run.Background {
			continue
		}
		m.markGroupStopped(k.ID, true)
		if cancelled, _, err := m.Cancel(ctx, k.ID); err != nil || !cancelled {
			m.markGroupStopped(k.ID, false)
			continue
		}
		stopped = append(stopped, k.ID)
	}
	if len(stopped) == 0 {
		return
	}
	text := fmt.Sprintf("Budget limit reached ($%.2f of $%s); stopping background agents.", spent, limit)
	m.s.log.Info("agents: budget halt", "session", root.ID, "spent_usd", spent, "max_budget_usd", limit, "stopped", len(stopped))
	if err := m.s.events.Durable(ctx, root.ID, event.AgentBudgetHalt, map[string]any{
		"spent_usd": spent, "max_budget_usd": limit, "stopped": stopped, "message": text,
	}); err != nil {
		m.s.log.Warn("agents: budget halt event", "session", root.ID, "err", err)
	}
}
