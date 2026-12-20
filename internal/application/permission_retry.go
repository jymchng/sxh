package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/shellenv"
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
// As Claude Code 2.1.341 (live, docs/cc-parity/knowledge/04-permissions-and-modes.md):
//
//   - the notice row ("∷ Told sxh it may retry …", or "At your next
//     prompt, sxh will be told …" mid-turn) is a transcript row that
//     lands at once, where the dialog closed, and stays: nothing clears
//     it, and its words never change;
//   - idle, the /permissions record follows it, and the model reads the
//     record and the grant after it; a retry starts a turn at once with
//     the grant as its input (source "system", trigger
//     "permission_retry");
//   - mid-turn, nothing reaches the running turn: the grant alone waits
//     for the next prompt, for an approval and a retry alike.

// TriggerPermissionRetry is the MetaTrigger of the turn a retry starts.
const TriggerPermissionRetry = "permission_retry"

// metaRetryCalls carries the approved calls (JSON array) on that turn.
const metaRetryCalls = "permission_retry_calls"

// metaRetryDrawn marks a retry turn whose grant the notice and the
// /permissions record before it already show (RetryGrant.Drawn).
const metaRetryDrawn = "permission_retry_drawn"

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
	// NotRun (an after-turn card answer): why the answer did nothing
	// (the folder of the block is gone, or the shell cannot go back).
	NotRun string `json:"not_run,omitempty"`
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
	key := func(part string) string {
		if idemKey == "" {
			return ""
		}
		return idemKey + ":" + part
	}
	// The notice row (Claude Code's permission_retry system message):
	// in the transcript at once, where /permissions closed, a running
	// turn included, and kept there; the model never reads it.
	lead, tail := tools.RetryNotice(len(calls), busy)
	notice := lead + " " + strings.Join(calls, ", ") + ". " + tail
	rec, err := s.SessionRecordLocalCommand(ctx, LocalCommandOptions{
		SessionID: sessionID, Command: "permissions", Stdout: &notice, Display: LocalCommandDisplayOnly, Immediate: true,
		IdempotencyKey: key("notice"), Retry: &RetryGrant{Calls: calls, AtNextPrompt: busy},
	})
	if err != nil {
		return nil, err
	}
	res.ItemID = rec.ItemID
	empty := ""
	switch {
	case busy:
		// Mid-turn the grant waits for the next prompt, alone: Claude
		// Code records no /permissions command then, and starts no turn
		// for a retry.
		if _, err := s.SessionRecordLocalCommand(ctx, LocalCommandOptions{
			SessionID: sessionID, Command: "permissions", Stdout: &empty, Display: LocalCommandDisplaySystem,
			IdempotencyKey: key("grant"), Retry: &RetryGrant{Calls: calls, Text: grant, AtNextPrompt: true, Hidden: true},
		}); err != nil {
			return nil, err
		}
	default:
		// Idle: the /permissions record ("❯ /permissions"; the caveat,
		// the command and "(no content)" for the model), the grant after
		// it: in the record for an approval, as the input of the turn a
		// retry starts at once.
		g := &RetryGrant{Calls: calls, Record: true}
		if !retry {
			g.Text = grant
		}
		if _, err := s.SessionRecordLocalCommand(ctx, LocalCommandOptions{
			SessionID: sessionID, Command: "permissions", Stdout: &empty, IdempotencyKey: key("record"), Retry: g,
		}); err != nil {
			return nil, err
		}
		if retry {
			raw, _ := json.Marshal(calls)
			tr, err := s.TurnSubmitWith(ctx, SubmitOptions{SessionID: sessionID, Input: grant, Queue: true, Source: SourceSystem,
				IdempotencyKey: idemKey, Meta: map[string]string{MetaTrigger: TriggerPermissionRetry, metaRetryCalls: string(raw), metaRetryDrawn: "1"}})
			if err != nil {
				return nil, err
			}
			res.TurnID = tr.ID
		}
	}
	// A retried block stays listed (the retry is reviewed again); an
	// approved one leaves the list.
	if !retry {
		if err := s.perms.ApproveBlocked(ctx, sessionID, sequences, calls, retry); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// PermissionBlockedRetryCard answers the after-turn card about one
// shell command auto mode blocked (Claude Code 2.1.351, signed in,
// docs/cc-parity/captures/cc-2.1.351/signedin): scope "once" (ctrl+x o:
// the notice "Told sxh it may retry …", the grant ends "This covers one
// run."), "session" (ctrl+x y on a compound command: the notice
// "Allowed for this session.") or "always" (ctrl+x y on a single command,
// after the client saved the rule: "Saved a rule for this project."); the
// last two end the grant with "It covers the rest of this session, in
// this folder (…)". Claude Code records no /permissions command here: the
// notice row, then a turn whose input is the grant. The classifier
// reviews the retry like any call (a saved rule lets it through); a later
// block of the same command gets no card.
//
// childSessionID names the subagent whose call was blocked (D349-40:
// the card of a command auto mode blocked in a subagent, shown once the
// subagent has finished): sequence is then in that session's log, and
// the grant ends "A subagent made this call. Run it yourself, not
// through a subagent.": the session the card is in runs the command.
func (s *Services) PermissionBlockedRetryCard(ctx context.Context, sessionID string, sequence int64, scope, childSessionID, idemKey string) (*BlockedRetryResult, error) {
	switch scope {
	case tools.CardOnce, tools.CardSession, tools.CardAlways:
	default:
		return nil, invalidParams("scope must be once, session or always")
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Closed() {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	blockedIn := sessionID
	if childSessionID != "" && childSessionID != sessionID {
		descendant := false
		if ag := s.Agents(); ag != nil {
			for _, anc := range ag.ancestors(ctx, childSessionID) {
				descendant = descendant || anc == sessionID
			}
		}
		if !descendant {
			return nil, invalidParams("session %s is not a subagent of session %s", childSessionID, sessionID)
		}
		blockedIn = childSessionID
	}
	recent, err := s.perms.RecentBlocked(ctx, blockedIn, 200)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	for _, b := range recent {
		if b.Sequence == sequence {
			raw = b.Payload
		}
	}
	if raw == nil {
		return nil, fmt.Errorf("%w: blocked call %d", ErrNotFound, sequence)
	}
	var p struct {
		Resource string   `json:"resource"`
		Source   string   `json:"source"`
		Effects  []string `json:"effects"`
		Cwd      string   `json:"cwd"`
	}
	_ = json.Unmarshal(raw, &p)
	call := strings.TrimSpace(p.Resource)
	shell := false
	for _, e := range p.Effects {
		shell = shell || e == string(tools.EffectShell)
	}
	if p.Source != "classifier" || !shell || call == "" {
		return nil, invalidParams("blocked call %d is not a shell command auto mode blocked", sequence)
	}
	// The answer is for the folder of the block. When the session's
	// shell is elsewhere (a subagent's folder, mostly): a one-run answer
	// moves it back, a lasting one names both folders; a folder that is
	// gone or outside the session's roots ends the answer (Claude Code
	// 2.1.351's texts; inferred, see tools.CardGrantTextIn).
	folder, shellNow := SessionCwd(sess), ""
	if p.Cwd != "" && filepath.Clean(p.Cwd) != filepath.Clean(folder) {
		real, err := filepath.EvalSymlinks(p.Cwd)
		if st, serr := os.Stat(p.Cwd); err != nil || serr != nil || !st.IsDir() || !shellenv.InRoots(real, sess.WorkspacePath, ExtraRoots(sess)) {
			return &BlockedRetryResult{Calls: []string{call}, NotRun: tools.CardFolderGone}, nil
		}
		folder, shellNow = p.Cwd, folder
		if scope == tools.CardOnce {
			if _, err := s.SessionSetCwd(ctx, sessionID, real, "system"); err != nil {
				return &BlockedRetryResult{Calls: []string{call}, NotRun: tools.CardCannotGoBack}, nil
			}
		}
	}
	s.perms.MarkCardAnswered(sessionID, call)
	// An answered block is no longer one to review: its transcript row
	// drops "· /permissions to review" in Claude Code, and it leaves the
	// recent blocks here.
	if err := s.perms.ApproveBlocked(ctx, blockedIn, []int64{sequence}, []string{call}, true); err != nil {
		return nil, err
	}
	grant := tools.CardGrantTextIn(call, scope, folder, shellNow)
	if blockedIn != sessionID {
		grant += tools.CardSubagentSuffix
	}
	var one int
	busy := s.db.SQL().QueryRowContext(ctx, `SELECT 1 FROM turns WHERE session_id=? AND status IN (?,?,?,?) LIMIT 1`,
		sessionID, turn.Queued, turn.Pending, turn.Running, turn.WaitingForApproval).Scan(&one) == nil
	res := &BlockedRetryResult{Calls: []string{call}, AtNextPrompt: busy}
	key := func(part string) string {
		if idemKey == "" {
			return ""
		}
		return idemKey + ":" + part
	}
	notice := tools.CardNotice(scope)
	g := &RetryGrant{Calls: []string{call}, AtNextPrompt: busy, Notice: notice, Scope: scope}
	if scope == tools.CardOnce {
		lead, tail := tools.RetryNotice(1, busy)
		notice = lead + " " + call + ". " + tail
		g.Notice = ""
	}
	rec, err := s.SessionRecordLocalCommand(ctx, LocalCommandOptions{
		SessionID: sessionID, Command: "permissions", Stdout: &notice, Display: LocalCommandDisplayOnly, Immediate: true,
		IdempotencyKey: key("notice"), Retry: g,
	})
	if err != nil {
		return nil, err
	}
	res.ItemID = rec.ItemID
	if busy {
		empty := ""
		_, err := s.SessionRecordLocalCommand(ctx, LocalCommandOptions{
			SessionID: sessionID, Command: "permissions", Stdout: &empty, Display: LocalCommandDisplaySystem,
			IdempotencyKey: key("grant"), Retry: &RetryGrant{Calls: []string{call}, Text: grant, AtNextPrompt: true, Hidden: true},
		})
		return res, err
	}
	calls, _ := json.Marshal([]string{call})
	tr, err := s.TurnSubmitWith(ctx, SubmitOptions{SessionID: sessionID, Input: grant, Queue: true, Source: SourceSystem,
		IdempotencyKey: idemKey, Meta: map[string]string{MetaTrigger: TriggerPermissionRetry, metaRetryCalls: string(calls), metaRetryDrawn: "1"}})
	if err != nil {
		return nil, err
	}
	res.TurnID = tr.ID
	return res, nil
}

// retryUserItem is the user item of a turn a retry started: the grant,
// marked so that clients draw the retry notice and the classifier reads
// it as the user's word.
func retryUserItem(tr *turn.Turn) (*conversation.Item, error) {
	var calls []string
	_ = json.Unmarshal([]byte(tr.Metadata[metaRetryCalls]), &calls)
	raw, _ := json.Marshal(map[string]any{
		"text": tr.Input, "source": SourceSystem, "trigger": TriggerPermissionRetry, "retry": RetryGrant{Calls: calls, Text: tr.Input, Drawn: tr.Metadata[metaRetryDrawn] == "1"},
	})
	return conversation.New(tr.SessionID, tr.ID, conversation.UserMessage, raw)
}

// isPermissionRetry reports the turn a retry started.
func isPermissionRetry(tr *turn.Turn) bool {
	return tr.Kind() == turn.KindAgent && tr.Metadata[turn.MetaSource] == SourceSystem && tr.Metadata[MetaTrigger] == TriggerPermissionRetry
}
