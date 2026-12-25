package goals

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"time"
	"unicode/utf8"
)

// A turn that ended before the goal could be evaluated (Claude Code
// 2.1.337, bundle: y_, mR, pR, g_ and the re-prompt timer M1l/V of the
// goal check-in module). The turn's failure is classified:
//
//   - retry: a failure that may pass (the API was unavailable, an
//     unexpected response, the output limit, the goal check failed). The
//     goal stays active and the session is re-prompted with a "Goal
//     check-in: continuing after the last turn ended early" notification
//     after 1, 5 and 15 minutes (each up to 20 % later), with the notice
//     "Goal still active · <cause> · retrying in N min (k/3) · send a
//     message to retry now". After three re-prompts in a row the goal
//     pauses: "Goal paused after 3 automatic retries · <cause> · send a
//     message to continue".
//   - pause: only the user can go on (a rejected request, a rate limit,
//     a hook that ended the turn, a goal check that timed out): the goal
//     pauses with Claude Code's notice for the cause.
//   - stop: an unrecoverable failure (authentication, billing, the
//     context limit, a model that is not available): the goal is
//     cleared, "Goal cleared after an unrecoverable error (<label>):
//     "<condition>". Run /goal again to continue."
//
// The streak of re-prompts ends when a turn of the goal is evaluated,
// when a turn is interrupted, and when the goal is set or cleared. With
// check-ins off (goals.checkin_interval negative,
// CLAUDE_CODE_GOAL_CHECKIN_MINUTES=0) and in a session nobody watches
// (-p) nothing is re-prompted and no notice is written, as in Claude
// Code.

// Error codes OnTurnEnd classifies (TurnEnd.ErrorCode). The provider
// codes are the daemon's turn.failed error_code values.
const (
	CodeRateLimit = "rate_limit"
	// CodeUsageLimit: the plan's usage limit, not a rate limit of
	// requests.
	CodeUsageLimit     = "usage_limit"
	CodeOverloaded     = "overloaded"
	CodeTimeout        = "timeout"
	CodeNetwork        = "network"
	CodeServer         = "server"
	CodeAuth           = "auth"
	CodeBadRequest     = "bad_request"
	CodeProvider       = "provider"
	CodeIterationLimit = "iteration_limit"
	CodeHook           = "hook"
	// CodeContextLimit: the request does not fit the model's context.
	CodeContextLimit = "context_limit"
	// CodeOutputLimit: the response hit the output token limit (the turn
	// ended with that error as its result).
	CodeOutputLimit = "max_output_tokens"
	// CodeBilling, CodeModelNotFound, CodeVerification: provider refusals
	// no retry cures.
	CodeBilling       = "billing"
	CodeModelNotFound = "model_not_found"
	CodeVerification  = "verification_required"
	// CodeImage and CodeToolCall: an image could not be sent; the model's
	// tool call could not be read.
	CodeImage    = "image"
	CodeToolCall = "unreadable_tool_call"
)

// EventRetry is the durable event of an armed re-prompt (payload: cause,
// cause_text, attempt, max_attempts, delay_ms, minutes, notice).
// EventReprompt records the re-prompt's delivery.
const (
	EventRetry    = "goal.retry"
	EventReprompt = "goal.reprompt"
)

// CheckinReprompt is the MetaCheckin value of a re-prompt input.
const CheckinReprompt = "reprompt"

// ClearedError is the goal.cleared reason of an unrecoverable error
// (payload detail: the label; error_code: Claude Code's cleared_* code).
const ClearedError = "error"

// PausedRetriesExhausted is the goal.paused cause after the last
// automatic retry.
const PausedRetriesExhausted = "retries_exhausted"

// OutcomeRetry: the turn ended early and a re-prompt is armed.
const OutcomeRetry Outcome = "retry"

// repromptDelays is Ec; repromptJitter is dR (a delay is up to 20 %
// longer).
var repromptDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

const repromptJitter = 0.2

// retryCauses is uR: the cause texts of a retry.
var retryCauses = map[string]string{
	"api_unavailable":      "the API was unavailable or the connection dropped",
	"unclassified":         "the API returned an unexpected response",
	"output_limit":         "the response hit the output token limit",
	"cloud_credentials":    "cloud credentials did not load",
	"host_auth":            "sign-in was being refreshed",
	"image":                "an image could not be sent",
	"unreadable_tool_call": "Claude's tool call could not be read",
	"goal_check":           "the goal check could not complete",
}

// pauseNotices is cR: the notice of a pause, by cause.
var pauseNotices = map[string]string{
	"request_rejected":    "Goal paused · the API rejected the last request · send a message to continue, or run /goal clear",
	PausedTurnError:       "Goal paused · the last turn could not finish · send a message to continue",
	"hook_stopped":        "Goal paused · a hook ended the turn · send a message to continue",
	"goal_check_timeout":  "Goal paused · the goal check timed out · send a message to continue",
	"goal_check_capped":   "Goal paused · goal checks kept finding it unmet this turn · send a message to continue",
	"rate_limited":        "Goal paused · the request was rate limited · send a message to retry",
	"daily_cap":           "Goal paused · usage is paused for your organization",
	"usage_limit":         "Goal paused · usage limit reached · send a message after it resets to continue",
	"usage_limit_waiting": "Goal paused · usage limit reached · continues automatically when it resets",
}

// stopCauses is iR: label and error code of an unrecoverable error.
var stopCauses = map[string][2]string{
	"auth":                  {"authentication failed", "cleared_auth"},
	"disk_full":             {"disk full", "cleared_disk_full"},
	"verification_required": {"organization verification required", "cleared_verification_required"},
	"billing":               {"credit balance too low", "cleared_billing"},
	"context_limit":         {"context limit reached", "cleared_context_limit"},
	"model_unavailable":     {"model unavailable", "cleared_model_unavailable"},
}

// Interruption kinds (mR's "kind").
const (
	interruptNone  = "none"
	interruptRetry = "retry"
	interruptPause = "pause"
	interruptStop  = "stop"
)

// classifyInterruption is mR for a turn that failed with the given error
// code.
func classifyInterruption(code string) (kind, cause string) {
	switch code {
	case CodeIterationLimit:
		return interruptNone, "" // max_turns
	case CodeHook:
		return interruptPause, "hook_stopped"
	case CodeContextLimit:
		return interruptStop, "context_limit"
	case CodeImage:
		return interruptRetry, "image"
	case CodeToolCall:
		return interruptRetry, "unreadable_tool_call"
	case CodeRateLimit:
		return interruptPause, "rate_limited"
	case CodeUsageLimit:
		return interruptPause, "usage_limit"
	case CodeOutputLimit:
		return interruptRetry, "output_limit"
	case CodeOverloaded, CodeServer, CodeTimeout, CodeNetwork:
		return interruptRetry, "api_unavailable"
	case CodeProvider:
		return interruptRetry, "unclassified"
	case CodeBadRequest:
		return interruptPause, "request_rejected"
	case CodeAuth:
		return interruptStop, "auth"
	case CodeVerification:
		return interruptStop, "verification_required"
	case CodeBilling:
		return interruptStop, "billing"
	case CodeModelNotFound:
		return interruptStop, "model_unavailable"
	}
	return interruptPause, PausedTurnError // model_error
}

// streak is a goal's run of re-prompts (Claude Code's
// goalInterruptionStreak and pendingGoalReprompt). Its count and the
// pending re-prompt are stored with the goal (DeferralState) and read
// back when the daemon starts (Restore).
type streak struct {
	setAt     time.Time
	retries   int
	announced string
	stop      func()    // pending re-prompt
	at        time.Time // when it is due
	cause     string    // its cause sentence
}

// resetStreak is y$o: the pending re-prompt is cancelled and the streak
// forgotten.
func (s *Service) resetStreak(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.streaks[sessionID]; st != nil {
		if st.stop != nil {
			st.stop()
		}
		delete(s.streaks, sessionID)
	}
}

// RetryNotice is the notice of an armed re-prompt.
func RetryNotice(causeText string, delay time.Duration, attempt int) string {
	return fmt.Sprintf("Goal still active · %s · retrying in %d min (%d/%d) · send a message to retry now",
		causeText, int(math.Round(float64(delay)/float64(time.Minute))), attempt, len(repromptDelays))
}

// GaveUpNotice is the notice once the automatic retries are spent.
func GaveUpNotice(causeText string) string {
	return fmt.Sprintf("Goal paused after %d automatic retries · %s · send a message to continue", len(repromptDelays), causeText)
}

// ClearedErrorNotice is g_'s warning for a goal an unrecoverable error
// cleared.
func ClearedErrorNotice(label, condition string) string {
	return "Goal cleared after an unrecoverable error (" + label + "): \"" + cutEllipsis(condition, 80) + "\". Run /goal again to continue."
}

// cutEllipsis cuts s to n characters, the last one an ellipsis.
func cutEllipsis(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// interrupted is y_ for a turn of an active goal that ended unevaluated
// (kind is not none). Called with the session lock held.
func (s *Service) interrupted(ctx context.Context, g *Goal, end TurnEnd, kind, cause string) Outcome {
	if g.PendingTurnID == end.TurnID {
		g.PendingTurnID = ""
	}
	if kind == interruptStop {
		s.resetStreak(g.SessionID)
		s.dropDeferral(g.SessionID)
		sc := stopCauses[cause]
		ev := clearedEvent(g, ClearedError, sc[0])
		ev.Payload["error_code"], ev.Payload["cause"] = sc[1], cause
		ev.Payload["notice"] = ClearedErrorNotice(sc[0], g.Condition)
		if end.TurnID != "" {
			ev.Payload["turn_id"] = end.TurnID
		}
		if err := s.deps.Store.Delete(ctx, g.SessionID, ev); err != nil {
			s.log.Warn("goals: clear after an unrecoverable error", "session", g.SessionID, "err", err)
		}
		return OutcomeCleared
	}
	if g.Paused() || s.checkinInterval(g.SessionID) == 0 || end.NonInteractive {
		s.resetStreak(g.SessionID)
		if err := s.deps.Store.Put(ctx, g); err != nil {
			s.log.Warn("goals: record interrupted turn", "session", g.SessionID, "err", err)
		}
		return OutcomeInterrupted
	}
	s.mu.Lock()
	st := s.streaks[g.SessionID]
	if st == nil || !st.setAt.Equal(g.SetAt) {
		if st != nil && st.stop != nil {
			st.stop()
		}
		st = &streak{setAt: g.SetAt}
		s.streaks[g.SessionID] = st
	}
	pending, retries := st.stop != nil, st.retries
	s.mu.Unlock()

	now := s.now()
	if kind == interruptRetry {
		text := retryCauses[cause]
		if pending {
			return OutcomeSkipped // a re-prompt is already armed
		}
		if retries >= len(repromptDelays) {
			s.mu.Lock()
			st.announced = "gave_up"
			s.mu.Unlock()
			return s.pauseInterrupted(ctx, g, end, PausedRetriesExhausted, text, GaveUpNotice(text), now)
		}
		base := repromptDelays[retries]
		delay := time.Duration(math.Round(float64(base) * (1 + s.deps.Rand()*repromptJitter)))
		s.mu.Lock()
		st.retries, st.announced = retries+1, ""
		s.mu.Unlock()
		s.armReprompt(g, text, delay)
		g.UpdatedAt = now
		if err := s.deps.Store.Put(ctx, g, Event{Type: EventRetry, Payload: map[string]any{
			"session_id": g.SessionID, "turn_id": end.TurnID, "condition": g.Condition, "reason": end.Error,
			"cause": cause, "cause_text": text, "attempt": retries + 1, "max_attempts": len(repromptDelays),
			"delay_ms": delay.Milliseconds(), "minutes": int(math.Round(float64(base) / float64(time.Minute))),
			"retry_at": now.Add(delay).Format(time.RFC3339Nano),
			"notice":   RetryNotice(text, base, retries+1),
		}}); err != nil {
			s.log.Warn("goals: record retry", "session", g.SessionID, "err", err)
		}
		return OutcomeRetry
	}
	// pause: a pending re-prompt is dropped (YQn), the streak's count
	// stays.
	s.mu.Lock()
	if st.stop != nil {
		st.stop()
		st.stop = nil
	}
	st.announced = cause
	s.mu.Unlock()
	return s.pauseInterrupted(ctx, g, end, cause, end.Error, pauseNotices[cause], now)
}

func (s *Service) pauseInterrupted(ctx context.Context, g *Goal, end TurnEnd, cause, reason, notice string, now time.Time) Outcome {
	g.PausedAt, g.PausedReason, g.UpdatedAt = &now, reason, now
	if err := s.deps.Store.Put(ctx, g, Event{Type: EventPaused, Payload: map[string]any{
		"session_id": g.SessionID, "turn_id": end.TurnID, "condition": g.Condition, "reason": reason,
		"cause": cause, "notice": notice, "iterations": g.Iterations, "evaluations": g.Evaluations,
	}}); err != nil {
		s.log.Warn("goals: record pause", "session", g.SessionID, "err", err)
	}
	return OutcomePaused
}

// armReprompt is M1l/L: the re-prompt fires after delay.
func (s *Service) armReprompt(g *Goal, causeText string, delay time.Duration) {
	s.armRepromptAt(g, causeText, s.now().Add(delay), delay)
}

// armRepromptAt arms the re-prompt due at the given time, delay from
// now.
func (s *Service) armRepromptAt(g *Goal, causeText string, at time.Time, delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streaks[g.SessionID]
	if st == nil {
		return
	}
	if st.stop != nil {
		st.stop()
	}
	sessionID, setAt, cond := g.SessionID, g.SetAt, g.Condition
	st.at, st.cause = at, causeText
	st.stop = s.deps.AfterFunc(delay, func() {
		s.deps.Go(func(ctx context.Context) { s.fireReprompt(ctx, sessionID, setAt, cond, causeText) })
	})
}

// FireReprompt delivers the session's pending re-prompt now (tests and
// diagnostics; the timer calls it). causeText is the cause sentence.
func (s *Service) FireReprompt(ctx context.Context, sessionID, causeText string) Outcome {
	g, err := s.deps.Store.Get(ctx, sessionID)
	if err != nil {
		return OutcomeNoGoal
	}
	return s.fireReprompt(ctx, sessionID, g.SetAt, g.Condition, causeText)
}

// fireReprompt is V.
func (s *Service) fireReprompt(ctx context.Context, sessionID string, setAt time.Time, cond, causeText string) Outcome {
	defer s.lock(sessionID)()
	s.mu.Lock()
	if st := s.streaks[sessionID]; st != nil {
		st.stop = nil
	}
	s.mu.Unlock()
	g, err := s.deps.Store.Get(ctx, sessionID)
	if err != nil || !g.SetAt.Equal(setAt) || g.Condition != cond {
		return OutcomeNoGoal
	}
	defer s.saveState(ctx, g) // the pending re-prompt is spent or armed again
	if g.Paused() || s.checkinInterval(sessionID) == 0 {
		return OutcomeNoGoal
	}
	if s.deps.SessionBusy != nil && s.deps.SessionBusy(ctx, sessionID) {
		s.armReprompt(g, causeText, checkinRetry)
		return OutcomeSkipped
	}
	summary, body := RepromptText(g.Condition, causeText)
	turnID, err := s.deps.Enqueue(ctx, sessionID, CheckinNotification(summary, body), SourceSystem,
		map[string]string{MetaKind: KindGoalCheckin, MetaCheckin: CheckinReprompt})
	if err != nil {
		s.log.Warn("goals: re-prompt not delivered", "session", sessionID, "err", err)
		return OutcomeSkipped
	}
	g.PendingTurnID = turnID
	s.putEvents(ctx, g, Event{Type: EventReprompt, Payload: map[string]any{
		"session_id": sessionID, "condition": g.Condition, "turn_id": turnID, "cause_text": causeText,
	}})
	s.log.Debug("[goal] re-prompt delivered after an unevaluated turn", "session", sessionID)
	return OutcomeCheckin
}

// RepromptText is the re-prompt's summary and body.
func RepromptText(condition, causeText string) (summary, body string) {
	return "Goal check-in: continuing after the last turn ended early",
		"Goal check-in: «" + xmlEscape(sanitize(condition)) + "» is still active. The last turn ended before the goal could be evaluated: " + causeText + ". Continue toward the goal."
}

func defaultRand() float64 { return rand.Float64() }
