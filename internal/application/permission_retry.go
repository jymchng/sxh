package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/tools"
)

// Approving blocked calls in /permissions (Claude Code 2.1.337, the
// Recently blocked tab: "Enter to approve", "r to retry", "Approving adds
// no rule"). The user's approval becomes part of the conversation: the
// model is told it may retry the exact calls, and the auto mode
// classifier, which reviews the retried call like any other, reads the
// grant as the user's word. No rule is added and nothing skips the
// review.
//
//   - retry while the session is idle: a turn starts at once with the
//     grant as its input (source "system", trigger "permission_retry");
//   - otherwise the grant is recorded like a client command's record and
//     reaches the model with the next request: at once when the session
//     is idle, when the running turn ends otherwise.

// TriggerPermissionRetry is the MetaTrigger of the turn a retry starts.
const TriggerPermissionRetry = "permission_retry"

// metaRetryCalls carries the approved calls (JSON array) on that turn.
const metaRetryCalls = "permission_retry_calls"

// BlockedRetryResult is the outcome of PermissionBlockedRetry.
type BlockedRetryResult struct {
	// Calls are the approved calls, as the model is told them.
	Calls []string `json:"calls"`
	// AtNextPrompt: the model learns of the grant after the running turn.
	AtNextPrompt bool `json:"at_next_prompt"`
	// TurnID is the turn a retry started.
	TurnID string `json:"turn_id,omitempty"`
	// ItemID is the record of the grant when no turn was started.
	ItemID string `json:"item_id,omitempty"`
}

// PermissionBlockedRetry approves blocked calls of a session for a retry.
// Only calls the auto mode classifier blocked can be approved: a deny
// rule, plan mode and dontAsk are the user's own configuration.
func (s *Services) PermissionBlockedRetry(ctx context.Context, sessionID string, sequences []int64, retry bool, idemKey string) (*BlockedRetryResult, error) {
	if len(sequences) == 0 {
		return nil, invalidParams("sequences is required")
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Closed() {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	recent, err := s.perms.RecentBlocked(ctx, sessionID, 200)
	if err != nil {
		return nil, err
	}
	bySeq := map[int64]json.RawMessage{}
	for _, b := range recent {
		bySeq[b.Sequence] = b.Payload
	}
	var calls []string
	commands := true
	for _, q := range sequences {
		raw, ok := bySeq[q]
		if !ok {
			return nil, fmt.Errorf("%w: blocked call %d", ErrNotFound, q)
		}
		var p struct {
			Tool       string   `json:"tool"`
			Resource   string   `json:"resource"`
			Summary    string   `json:"summary"`
			Source     string   `json:"source"`
			Effects    []string `json:"effects"`
			Classifier struct {
				Unavailable bool `json:"unavailable"`
			} `json:"classifier"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.Source != "classifier" {
			return nil, invalidParams("blocked call %d was not blocked by auto mode: it cannot be approved here", q)
		}
		call := strings.TrimSpace(p.Resource)
		shell := false
		for _, e := range p.Effects {
			shell = shell || e == string(tools.EffectShell)
		}
		if !shell || call == "" {
			commands = false
			what := p.Resource
			if what == "" {
				what = p.Summary
			}
			call = strings.TrimSpace(p.Tool + " " + what)
		}
		calls = append(calls, call)
	}
	grant := tools.RetryGrantText(calls, commands)
	// A turn of the session running or waiting in its queue.
	var one int
	busy := s.db.SQL().QueryRowContext(ctx, `SELECT 1 FROM turns WHERE session_id=? AND status IN (?,?,?,?) LIMIT 1`,
		sessionID, turn.Queued, turn.Pending, turn.Running, turn.WaitingForApproval).Scan(&one) == nil
	res := &BlockedRetryResult{Calls: calls, AtNextPrompt: busy}
	if retry && !busy {
		raw, _ := json.Marshal(calls)
		tr, err := s.TurnSubmitWith(ctx, SubmitOptions{SessionID: sessionID, Input: grant, Queue: true, Source: SourceSystem,
			IdempotencyKey: idemKey, Meta: map[string]string{MetaTrigger: TriggerPermissionRetry, metaRetryCalls: string(raw)}})
		if err != nil {
			return nil, err
		}
		res.TurnID = tr.ID
		// The blocked calls stay listed: the retry is reviewed again.
		return res, nil
	}
	lead, tail := tools.RetryNotice(len(calls), busy)
	notice := lead + " " + strings.Join(calls, ", ") + ". " + tail
	rec, err := s.SessionRecordLocalCommand(ctx, LocalCommandOptions{
		SessionID: sessionID, Command: "permissions", Stdout: &notice, Display: LocalCommandDisplaySystem, IdempotencyKey: idemKey,
		Retry: &RetryGrant{Calls: calls, Text: grant, AtNextPrompt: busy},
	})
	if err != nil {
		return nil, err
	}
	res.ItemID = rec.ItemID
	if !retry {
		if err := s.perms.ApproveBlocked(ctx, sessionID, sequences, calls, retry); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// retryUserItem is the user item of a turn a retry started: the grant,
// marked so that clients draw the retry notice and the classifier reads
// it as the user's word.
func retryUserItem(tr *turn.Turn) (*conversation.Item, error) {
	var calls []string
	_ = json.Unmarshal([]byte(tr.Metadata[metaRetryCalls]), &calls)
	raw, _ := json.Marshal(map[string]any{
		"text": tr.Input, "source": SourceSystem, "trigger": TriggerPermissionRetry, "retry": RetryGrant{Calls: calls, Text: tr.Input},
	})
	return conversation.New(tr.SessionID, tr.ID, conversation.UserMessage, raw)
}

// isPermissionRetry reports the turn a retry started.
func isPermissionRetry(tr *turn.Turn) bool {
	return tr.Kind() == turn.KindAgent && tr.Metadata[turn.MetaSource] == SourceSystem && tr.Metadata[MetaTrigger] == TriggerPermissionRetry
}
