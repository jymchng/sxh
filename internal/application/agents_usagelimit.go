package application

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/workflow"
)

// ConcurrentLimitText is Claude Code 2.1.354's answer to an Agent call
// made while the session has as many subagents as it may (capture
// cc-2.1.354/subagent-results/limit.txt).
func ConcurrentLimitText(running int) string {
	return fmt.Sprintf("Concurrent subagent limit reached: %d are already running, so this one has not started. Launch it again once one you started has finished, without asking the user first. If one of yours is still running, you'll be notified when it finishes, so don't retry, sleep or poll until then. If you haven't started any, do not retry. If the user stops all of yours, ask before you go on. The user can raise the limit with CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS.", running)
}

// usageLimitStopped reports whether a plan's usage limit ended a turn
// (not a rate limit of requests), and when the limit resets.
func usageLimitStopped(tr *turn.Turn) (resets time.Time, ok bool) {
	if tr == nil || tr.Status != turn.Failed || tr.Metadata[MetaErrorAPI] != providers.APIErrorUsageLimit {
		return time.Time{}, false
	}
	if sec, err := strconv.ParseInt(tr.Metadata[MetaErrorResetsAt], 10, 64); err == nil {
		resets = time.Unix(sec, 0)
	}
	return resets, true
}

// usageLimitNote ends the note of a background subagent a usage limit
// stopped ("" for any other).
func usageLimitNote(tr *turn.Turn, now time.Time) string {
	resets, ok := usageLimitStopped(tr)
	if !ok {
		return ""
	}
	when := ""
	if !resets.IsZero() {
		when = " The limit resets at " + providers.ResetTime(resets, now.Local()) + "."
	}
	return " This agent's work so far is saved." + when + " Once its requests are accepted again, send the agent a message (SendMessage) to let it continue from where it stopped instead of starting a new agent."
}

// noticeResumedAfterLimit is the notice of a subagent that goes on after
// a usage limit.
const noticeResumedAfterLimit = "resumed_after_limit"

// notePaused remembers that turn t resumes a subagent whose last turn a
// usage limit ended.
func (m *AgentsModule) notePaused(ctx context.Context, t TurnStart, lastTurnID string) {
	if lastTurnID == "" {
		return
	}
	last, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), lastTurnID)
	if err != nil {
		return
	}
	if _, ok := usageLimitStopped(last); !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pausedTurns == nil {
		m.pausedTurns = map[string]string{}
	}
	m.pausedTurns[t.SessionID] = t.TurnID
}

// pausedNotice tells such a subagent, once, that files may have changed
// while it was stopped (Claude Code 2.1.354, D354-115).
func (m *AgentsModule) pausedNotice(_ context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	m.mu.Lock()
	turnID := m.pausedTurns[info.SessionID]
	m.mu.Unlock()
	if turnID == "" || turnID != info.TurnID || announced == turnID {
		return "", announced, nil
	}
	return workflow.ResumedAgentNote, turnID, nil
}
