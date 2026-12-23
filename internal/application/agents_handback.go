package application

import (
	"context"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// SubagentHandback (Claude Code 2.1.339, interactive sessions): a
// subagent the Agent tool started from an interactive session gets the
// SubagentHandback tool and delivers its final report through it; plain
// text it writes at the end of its run is not delivered.
//
//   - Its first prompt carries the reminder handbackReminder.
//   - A call records the report, answers "Report delivered to your
//     caller." and ends the run (agent.DataEndsTurn). One report per
//     result: a second call in the same run is refused.
//   - A response that ends the run without a report gets
//     handbackEnforce as the next user message, up to
//     maxHandbackEnforce times; after that the run ends with no report.
//   - The agent that spawned it reads the report under Claude Code's
//     hand-back frame (internal/handback, every line indented), or
//     handbackNoReport when none came.
//
// Not offered: under -p outside auto mode, to "context: fork" skills,
// to forks (they send their parent's tools, 2.1.351 signed in), to
// teammates, workflow agents, remote agents and auto-dream forks, and
// when CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK is set (agents.
// disable_subagent_handback for the daemon). ConfigHandback marks
// the subagents that report this way; it is set when the run starts.

// ConfigHandback is daemon-managed on a subagent that reports through
// SubagentHandback ("1").
const ConfigHandback = "subagent_handback"

// envDisableSubagentHandback turns the hand-back off (Claude Code's
// variable).
const envDisableSubagentHandback = "CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK"

// Claude Code 2.1.339's texts.
const (
	handbackReminder   = "Your final report is delivered through SubagentHandback: when your work is complete, call SubagentHandback({message: <your full report>}). The call ends your run, so make it your last step. Only a SubagentHandback call reaches your caller as your result; plain text you write at the end is not delivered."
	handbackNoTwice    = " Do not also send the report with SendMessage: your caller would get it twice."
	handbackEnforce    = "[handback-send-enforce] Your report has not been delivered. Call SubagentHandback({message: <your full report>}) now; the call ends your run."
	maxHandbackEnforce = 3
	handbackDelivered  = "Report delivered to your caller."
	handbackRefused    = "Not sent: this agent has already reported."
	handbackParentGone = "Nothing was sent: the agent that spawned you is no longer running."
	handbackNoReport   = "The subagent ended without delivering a report through SubagentHandback, so no report was delivered."
	handbackUnsent     = " Its unsent text is not shown."
	handbackAskReport  = " Send the agent a message (SendMessage) to ask it to deliver its report.\n"
	handbackSecondCall = "This agent called SubagentHandback again after that report and was refused (one report per result), so anything new in that call has not reached you through it."
)

// ContextSourceHandback is the source of the hand-back reminder.
const ContextSourceHandback = "handback_reminder"

// handbackRun is the hand-back state of one run of a subagent.
type handbackRun struct {
	run      int
	report   string
	sent     bool
	refused  bool
	enforced int
	at       time.Time
}

// handbackOn decides, at spawn, whether a new subagent reports through
// SubagentHandback.
func (m *AgentsModule) handbackOn(ctx context.Context, parent *session.Session, teammate, dream, fork bool) bool {
	// A fork sends its parent's tools and nothing else: Claude Code
	// 2.1.351 signed in gives the fork of a /btw answer no
	// SubagentHandback tool and no reminder (capture
	// cc-2.1.351/signedin/29-btw-fork-request.txt); its last text is
	// its report.
	if fork || teammate || dream || m.s.cfg.Agents.DisableSubagentHandback {
		return false
	}
	// Claude Code 2.1.354 has it in auto mode, in the terminal and under
	// -p alike (live, forwarded-words); that sxh's interactive sessions
	// have it in every mode is an owner decision (2026-12-18).
	if m.headlessTree(ctx, parent) {
		if mode, _, err := m.s.PermissionMode(ctx, parent.ID); err != nil || mode != permissions.ModeAuto {
			return false
		}
	}
	return !providers.EnvTruthy(m.s.sessionLookup(ctx, parent), envDisableSubagentHandback)
}

// handbackSession reports whether a session reports through
// SubagentHandback.
func (m *AgentsModule) handbackSession(ctx context.Context, sessionID string) (*session.Session, bool) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || sess.Kind != session.KindSubagent || sess.Config[ConfigHandback] == "" {
		return nil, false
	}
	return sess, true
}

// handbackTools offers the tool to a session that reports through it.
func (m *AgentsModule) handbackTools(info builtin.SessionInfo) []tools.Tool {
	if info.Config[ConfigHandback] == "" || info.SessionID == "" {
		return nil
	}
	return []tools.Tool{builtin.NewHandbackTool(m.handBack)}
}

// handbackState returns the state of a child's current run (a new run,
// started by a message, starts afresh).
func (m *AgentsModule) handbackState(ctx context.Context, childID string) *handbackRun {
	runNo := 0
	if run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), childID); err == nil {
		runNo = run.Runs
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handbacks == nil {
		m.handbacks = map[string]*handbackRun{}
	}
	if len(m.handbacks) > 256 {
		for id, old := range m.handbacks {
			if time.Since(old.at) > 24*time.Hour {
				delete(m.handbacks, id)
			}
		}
	}
	st := m.handbacks[childID]
	if st == nil || st.run != runNo {
		st = &handbackRun{run: runNo}
		m.handbacks[childID] = st
	}
	st.at = time.Now()
	return st
}

// handback runs a SubagentHandback call.
func (m *AgentsModule) handBack(ctx context.Context, message string) tools.Result {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return tools.Result{Output: handbackParentGone, IsError: true}
	}
	sess, ok := m.handbackSession(ctx, cc.SessionID)
	if !ok {
		return tools.Result{Output: "SubagentHandback is not active for this agent. Write your report as plain text instead.", IsError: true}
	}
	if _, err := m.s.SessionGet(ctx, sess.ParentSessionID); err != nil {
		return tools.Result{Output: handbackParentGone, IsError: true}
	}
	st := m.handbackState(ctx, sess.ID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if st.sent {
		st.refused = true
		return tools.Result{Output: handbackRefused, IsError: true}
	}
	st.sent, st.report = true, message
	return tools.Result{Output: handbackDelivered, Data: map[string]any{agent.DataEndsTurn: true, "handback": "send"}}
}

// handbackRemind adds the reminder to the first prompt of a subagent
// that reports through SubagentHandback.
func (m *AgentsModule) handbackRemind(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	if cs.Iteration != 1 {
		return nil, nil
	}
	if _, ok := m.handbackSession(ctx, cs.SessionID); !ok {
		return nil, nil
	}
	m.mu.Lock()
	if m.handbackReminded == nil {
		m.handbackReminded = map[string]bool{}
	}
	done := m.handbackReminded[cs.SessionID]
	m.handbackReminded[cs.SessionID] = true
	m.mu.Unlock()
	if done {
		return nil, nil
	}
	text := systemReminder(handbackReminder + handbackNoTwice)
	item, err := conversation.NewContext(cs.SessionID, cs.TurnID, text, ContextSourceHandback)
	if err != nil {
		return nil, err
	}
	if _, err := m.s.events.Commit(ctx, cs.SessionID, func(tx *sqlTx) error {
		return m.s.repos.Items.AppendTx(ctx, tx, item)
	}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": cs.TurnID, "type": string(item.Type)})); err != nil {
		return nil, err
	}
	// Claude Code sends it in the prompt's user message: the history
	// joins a context item to the user message before it.
	cs.ReloadHistory = true
	return nil, nil
}

// handbackEnforceNext keeps a run that would end without a report going,
// up to maxHandbackEnforce times.
func (m *AgentsModule) handbackEnforceNext(ctx context.Context, info agent.TurnInfo) string {
	if _, ok := m.handbackSession(ctx, info.SessionID); !ok {
		return ""
	}
	if m.waitingOf(ctx, info.SessionID) != nil {
		return "" // it goes on when its background work ends (2.1.354, live, zfi_nested, zfj_mid)
	}
	st := m.handbackState(ctx, info.SessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if st.sent || st.report != "" || st.enforced >= maxHandbackEnforce {
		return ""
	}
	st.enforced++
	return handbackEnforce
}

// handbackResult is what a background subagent's notice holds of a
// completed run that reports through SubagentHandback: the framed
// report, or the note that none came. ok is false for a subagent that
// reports with its final text.
func (m *AgentsModule) handbackResult(ctx context.Context, childID string) (string, bool) {
	report, note, ok := m.handbackReport(ctx, childID)
	if !ok {
		return "", false
	}
	if report == "" {
		return note, true
	}
	return HandbackText(report, note != ""), true
}

// handbackReport is the report of a completed run that reports through
// SubagentHandback and the note above it (a second call was refused);
// without a report the note says that none came.
func (m *AgentsModule) handbackReport(ctx context.Context, childID string) (report, note string, ok bool) {
	if _, ok := m.handbackSession(ctx, childID); !ok {
		return "", "", false
	}
	st := m.handbackState(ctx, childID)
	m.mu.Lock()
	sent, report, refused := st.sent, st.report, st.refused
	m.mu.Unlock()
	if !sent && report == "" {
		return "", handbackNoReport + handbackUnsent + handbackAskReport, true
	}
	if refused {
		note = handbackSecondCall
	}
	if strings.TrimSpace(report) == "" {
		report = handback.NoOutput
	}
	return report, note, true
}

// HandbackReport is the report the current run of childID delivered
// through SubagentHandback (ok false when none): a SubagentStop hook's
// last_assistant_message (Claude Code 2.1.353, D353-36).
func (m *AgentsModule) HandbackReport(ctx context.Context, childID string) (string, bool) {
	if _, ok := m.handbackSession(ctx, childID); !ok {
		return "", false
	}
	st := m.handbackState(ctx, childID)
	m.mu.Lock()
	defer m.mu.Unlock()
	return st.report, st.report != ""
}

// handbackReopen lets a subagent that a blocking SubagentStop hook
// keeps going report again (Claude Code 2.1.353, D353-36).
func (m *AgentsModule) handbackReopen(ctx context.Context, childID string) {
	if _, ok := m.handbackSession(ctx, childID); !ok {
		return
	}
	st := m.handbackState(ctx, childID)
	m.mu.Lock()
	st.sent, st.refused = false, false
	m.mu.Unlock()
}

// HandbackText frames a report as Claude Code hands it to the agent
// that spawned its author: the notes, the frame line, then the report,
// every line but the frame indented.
func HandbackText(report string, refusedAgain bool) string {
	r := handback.Result{Report: report, Framed: true}
	if refusedAgain {
		r.Notes = []string{handbackSecondCall + "\n"}
	}
	return r.Text()
}
