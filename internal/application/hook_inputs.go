package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/storage/sqlite"

	"github.com/sxh-io/sxh/internal/providers"
)

// HookEffort is the effort level hooks receive (effort.level and
// CLAUDE_EFFORT) as Claude Code 2.1.337 computes it: the session's
// effective effort, the model's default when none is set, and nothing
// for a model that takes no effort.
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
	// None set: the level the model's requests carry (Claude Code
	// 2.1.351: "medium" for the 5.5 models, parity scenarios sdk/hookask
	// and sdk/hookfail; "high" for the others).
	return providers.DefaultEffortFor(model)
}

// TriggerAsyncHookRewake marks (turn metadata "trigger") the turn an
// asyncRewake hook's wake-up started.
const TriggerAsyncHookRewake = "async_hook_rewake"

// DeliverHookNotice hands a hook's <task-notification> (an asyncRewake
// hook that exited with code 2) to its session: a turn starts when the
// session is idle, else it waits for the next one.
func (s *Services) DeliverHookNotice(ctx context.Context, sessionID, text string) error {
	_, err := s.deliverNotice(ctx, sessionID, text, SourceSystem, map[string]string{"trigger": TriggerAsyncHookRewake})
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
// turn is stored, else the session's current or last turn. A session
// without a turn yet (the SessionStart hooks of its first prompt run
// before the turn is stored) keeps the row without a turn, ahead of the
// first prompt: Claude Code 2.1.339 writes the rows of its SessionStart
// hooks at the head of the transcript, before the first user row.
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

// hookTextCap is where Claude Code cuts a description, a command or a
// prompt in a Stop hook's background_tasks and session_crons.
const hookTextCap = 1000

func capHookText(s string) string {
	r := []rune(s)
	if len(r) <= hookTextCap {
		return s
	}
	return string(r[:hookTextCap]) + "… [+" + strconv.Itoa(len(r)-hookTextCap) + " chars]"
}

// StopHookWork lists what a Stop hook is told about the session
// (Claude Code 2.1.337's background_tasks and session_crons): the
// background work in flight ({id, type, status, description} with a
// shell's command and a subagent's agent_type) and the schedules that
// will wake the session ({id, schedule, recurring, prompt}). Both are
// empty lists, never nil, when there is none.
func (s *Services) StopHookWork(ctx context.Context, sessionID string) (tasks, crons []map[string]any) {
	tasks, crons = []map[string]any{}, []map[string]any{}
	if pm, ok := s.Module(ProcsModuleName).(*ProcsModule); ok && pm.Manager() != nil {
		monitored := map[string]bool{}
		if mons, err := pm.Manager().ListMonitors(ctx, sessionID); err == nil {
			for _, mo := range mons {
				if mo.State != procs.MonitorActive {
					continue
				}
				monitored[mo.ProcessID] = true
				t := map[string]any{"id": mo.ID, "type": "monitor", "status": "running", "description": capHookText(mo.Description)}
				if mo.Command != "" {
					t["command"] = capHookText(mo.Command)
				}
				tasks = append(tasks, t)
			}
		}
		if list, err := pm.Manager().List(ctx, sessionID); err == nil {
			for _, p := range list {
				if p.Status != procs.StatusRunning || monitored[p.ID] {
					continue
				}
				desc := p.Name
				if desc == "" {
					desc = p.Command
				}
				tasks = append(tasks, map[string]any{"id": p.ID, "type": "shell", "status": "running",
					"description": capHookText(desc), "command": capHookText(p.Command)})
			}
		}
	}
	if am := s.Agents(); am != nil {
		if runs, err := am.runs.RunsByParentTx(ctx, s.db.SQL(), sessionID); err == nil {
			for _, r := range runs {
				if r.Background && r.Status == sqlite.RunRunning {
					tasks = append(tasks, map[string]any{"id": r.ChildSessionID, "type": "subagent", "status": "running",
						"description": capHookText(r.Description), "agent_type": r.SubagentType})
				}
			}
		}
	}
	if sm, ok := s.Module(SchedulerModuleName).(*SchedulerModule); ok && sm.Service() != nil {
		if list, err := sm.Service().List(ctx, sessionID, false); err == nil {
			for _, sch := range list {
				if !sch.Enabled {
					continue
				}
				spec := sch.Cron
				switch {
				case spec != "":
				case sch.IntervalMS > 0:
					spec = "@every " + (time.Duration(sch.IntervalMS) * time.Millisecond).String()
				case sch.NextRunAt != nil:
					// A one-shot wake-up: the cron fields of its fire time.
					t := sch.NextRunAt.Local()
					spec = fmt.Sprintf("%d %d %d %d *", t.Minute(), t.Hour(), t.Day(), int(t.Month()))
				}
				crons = append(crons, map[string]any{"id": sch.ID, "schedule": spec,
					"recurring": sch.Kind == scheduler.KindRecurring, "prompt": capHookText(sch.Prompt)})
			}
		}
	}
	return tasks, crons
}
