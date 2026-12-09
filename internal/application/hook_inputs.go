package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"

	"github.com/sxh-io/sxh/internal/providers"
)

// HookEffort is the effort level hooks receive (effort.level and
// CLAUDE_EFFORT) as Claude Code 2.1.337 computes it: the session's
// effective effort, "high" when none is set, and nothing for a model
// that takes no effort.
func (s *Services) HookEffort(ctx context.Context, sessionID string) string {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	provider, model := s.ModelSelection(sess)
	if model == "" {
		return ""
	}
	if effort, _, _ := providers.GuessCapabilities(s.ProviderType(provider), model); !effort {
		return ""
	}
	if e := s.settingsEffort(sess, model); e != "" {
		return e
	}
	return "high"
}

// DeliverHookNotice hands a hook's <task-notification> (an asyncRewake
// hook that exited with code 2) to its session: a turn starts when the
// session is idle, else it waits for the next one.
func (s *Services) DeliverHookNotice(ctx context.Context, sessionID, text string) error {
	_, err := s.deliverNotice(ctx, sessionID, text, SourceSystem, map[string]string{"trigger": "async_hook_rewake"})
	return err
}

// RunningBackgroundAgents counts the session's running background
// subagents (an idle_prompt notification waits for them).
func (s *Services) RunningBackgroundAgents(ctx context.Context, sessionID string) int {
	return s.runningBackgroundAgents(ctx, sessionID)
}

// ResponseUsage is the usage of a session's last model response.
type ResponseUsage struct {
	At                                                              time.Time
	InputTokens, OutputTokens, CacheReadTokens, CacheCreationTokens int64
	// CacheWriteUSDPerMTok is the model's cache write price (0: none).
	CacheWriteUSDPerMTok float64
	// OneHourCache: the response wrote to the one-hour prompt cache.
	OneHourCache bool
}

// LastResponseUsage reads the usage of the session's last model
// response (its last usage.recorded event of the main loop); ok is false
// when the session has none.
func (s *Services) LastResponseUsage(ctx context.Context, sessionID string) (ResponseUsage, bool) {
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT occurred_at, payload FROM events
		WHERE session_id=? AND type=? ORDER BY sequence DESC LIMIT 20`, sessionID, event.UsageRecorded)
	if err != nil {
		return ResponseUsage{}, false
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var payload string
		if rows.Scan(&at, &payload) != nil {
			continue
		}
		var p struct {
			Provider     string `json:"provider"`
			Model        string `json:"model"`
			Purpose      string `json:"purpose"`
			Input        int64  `json:"input_tokens"`
			Output       int64  `json:"output_tokens"`
			CacheRead    int64  `json:"cache_read_tokens"`
			CacheWrite   int64  `json:"cache_write_tokens"`
			CacheWrite1h int64  `json:"cache_write_1h_tokens"`
		}
		if json.Unmarshal([]byte(payload), &p) != nil || p.Purpose != "" {
			continue
		}
		u := ResponseUsage{At: time.Unix(0, at), InputTokens: p.Input, OutputTokens: p.Output,
			CacheReadTokens: p.CacheRead, CacheCreationTokens: p.CacheWrite, OneHourCache: p.CacheWrite1h > 0}
		if pm, ok := s.Module("usage").(interface {
			CacheWritePerMTok(context.Context, string, string) float64
		}); ok {
			u.CacheWriteUSDPerMTok = pm.CacheWritePerMTok(ctx, p.Provider, p.Model)
		}
		return u, true
	}
	return ResponseUsage{}, false
}

// AppendHookRow stores a row about the session's hooks in its
// conversation (a system item the model never reads): Claude Code's hook
// attachments and its stop_hook_summary. The row joins turnID when that
// turn is stored, else the session's current or last turn; it is dropped
// when the session has no turn yet.
func (s *Services) AppendHookRow(ctx context.Context, sessionID, turnID string, content map[string]any) error {
	raw, err := json.Marshal(content)
	if err != nil {
		return err
	}
	if turnID != "" {
		if _, err := s.TurnLookup(ctx, turnID); err != nil {
			turnID = ""
		}
	}
	if turnID == "" {
		sess, err := s.SessionGet(ctx, sessionID)
		if err != nil {
			return err
		}
		turnID = sess.CurrentTurnID
		if turnID == "" {
			if list, err := s.TurnList(ctx, sessionID, 1); err == nil && len(list) > 0 {
				turnID = list[0].ID
			}
		}
	}
	if turnID == "" {
		return errors.New("application: the session has no turn for a hook row")
	}
	item, err := conversation.New(sessionID, turnID, conversation.System, raw)
	if err != nil {
		return err
	}
	_, err = s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
		return s.repos.Items.AppendTx(ctx, tx, item)
	}, NewEvent(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type)}))
	return err
}

// BackgroundAgentLabel names a subagent run for the agent_needs_input
// and agent_completed notifications: its description (else its agent
// type). ok is false when the child is not a background run.
func (s *Services) BackgroundAgentLabel(ctx context.Context, childID string) (label string, ok bool) {
	m := s.Agents()
	if m == nil {
		return "", false
	}
	run, err := m.runs.GetRunTx(ctx, s.db.SQL(), childID)
	if err != nil || !run.Background {
		return "", false
	}
	label = run.Description
	if label == "" {
		label = run.SubagentType
	}
	if label == "" {
		label = "Agent"
	}
	return label, true
}
