package application

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/hookfeedback"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// GoalsModuleName is the module owning session goals (/goal, BE-E1,
// docs/protocol/schedules.md).
const GoalsModuleName = "goals"

func init() {
	RegisterModule(GoalsModuleName, func() Module { return &GoalsModule{} })
}

// GoalsModule wires the goal loop (internal/goals) into the daemon. The
// evaluation runs after a turn has finished (on its terminal durable
// event), never inside the turn: turn.completed is not delayed by the
// evaluator call, and a continuation starts at once on the idle session
// instead of queueing behind the turn that triggered it.
type GoalsModule struct {
	s   *Services
	svc *goals.Service
	bg  *bgWork
}

// Name implements Module.
func (m *GoalsModule) Name() string { return GoalsModuleName }

// Service returns the goal service (nil before Init).
func (m *GoalsModule) Service() *goals.Service { return m.svc }

// GoalsOf returns the daemon's goal service, or nil when the module is
// not loaded.
func GoalsOf(s *Services) *goals.Service {
	if gm, ok := s.Module(GoalsModuleName).(*GoalsModule); ok {
		return gm.svc
	}
	return nil
}

// Init implements Module.
func (m *GoalsModule) Init(s *Services) error {
	m.s, m.bg = s, newBgWork()
	c := s.cfg.Goals
	svc, err := goals.New(goals.Config{
		MaxIterations: c.MaxIterations, EvalTimeout: c.EvalTimeout.D(), CheckinInterval: c.CheckinInterval.D(),
	}, goals.Deps{
		Store: goalStore{s}, Complete: m.complete, HookInput: m.hookInput,
		Enqueue: s.enqueueTurnID, TurnQueued: s.turnQueued, Logger: s.log, Note: m.note, UserCleared: m.userCleared,
		BackgroundWork: m.backgroundWork, SessionBusy: s.sessionBusy, Go: m.bg.spawn,
		CheckinMinutes: func(sessionID string) (int, bool) {
			return EnvInt(s.SessionEnvLookup(context.Background(), sessionID), envGoalCheckinMinutes, 0, goalCheckinMinutesMax)
		},
		PauseTool: m.pauseTool,
		BlockCap: func(sessionID string) int {
			return StopBlockCap(envx.Source(s.SessionEnvLookup(context.Background(), sessionID)))
		},
	})
	if err != nil {
		return err
	}
	m.svc = svc
	s.RegisterToolProvider(m.goalToolsProvider)
	for _, typ := range []string{event.TurnCompleted, event.TurnFailed, event.TurnCancelled} {
		s.OnEvent(typ, m.onTurnEnd)
	}
	s.OnEvent(event.SessionArchived, func(ctx context.Context, env events.Envelope) {
		if _, err := svc.Clear(ctx, env.SessionID, goals.ClearedArchived); err != nil {
			s.log.Warn("goals: clear on archive", "session", env.SessionID, "err", err)
		}
	})
	s.OnEvent(event.SessionTerminated, func(ctx context.Context, env events.Envelope) {
		if _, err := svc.Clear(ctx, env.SessionID, goals.ClearedTerminated); err != nil {
			s.log.Warn("goals: clear on terminate", "session", env.SessionID, "err", err)
		}
	})
	return nil
}

// Recover implements Module. Goals are durable rows and a restart never
// sends a continuation; a goal whose evaluation was deferred takes up
// its deferral state (the run, its check-ins, the idle cap) and its
// idle check-in is armed again.
func (m *GoalsModule) Recover(ctx context.Context) error {
	list, err := sqlite.GoalRepo{}.ListDeferredTx(ctx, m.s.db.SQL())
	if err != nil {
		return err
	}
	for _, g := range list {
		m.svc.Restore(g)
	}
	return nil
}

// Close implements Module: evaluations in flight are cancelled.
func (m *GoalsModule) Close(ctx context.Context) error { return m.bg.close(ctx) }

// onTurnEnd evaluates the session's goal after one of its turns ended.
func (m *GoalsModule) onTurnEnd(ctx context.Context, env events.Envelope) {
	if m.s.ShuttingDown() {
		return
	}
	var p struct {
		TurnID    string `json:"turn_id"`
		Error     string `json:"error"`
		ErrorCode string `json:"error_code"`
		ErrorAPI  string `json:"error_api"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.TurnID == "" {
		return
	}
	g, err := m.svc.Get(ctx, env.SessionID)
	if err != nil {
		return // no goal: nothing to do
	}
	if !env.OccurredAt.IsZero() && env.OccurredAt.Before(g.SetAt) {
		// The turn ended before the goal was set; its end event merely
		// arrived late. Claude Code's goal is a Stop hook registered by
		// /goal: a turn that had already stopped is never checked.
		return
	}
	end := goals.TurnEnd{
		SessionID: env.SessionID, TurnID: p.TurnID, Error: p.Error,
		Failed: env.Type == event.TurnFailed, Cancelled: env.Type == event.TurnCancelled,
	}
	// A queued input the user (or a restart) removed is not the goal's
	// business unless it was the goal's own continuation.
	if end.Cancelled && p.Error == "dequeued" && g.PendingTurnID != p.TurnID {
		return
	}
	if !end.Cancelled {
		if sess, err := m.s.SessionGet(ctx, env.SessionID); err == nil {
			end.NonInteractive = sess.Config[ConfigEntrypoint] == EntrypointHeadless || sess.Config[ConfigNonInteractive] == "true"
		}
		if tr, err := m.s.TurnLookup(ctx, p.TurnID); err == nil {
			end.ByUser = tr.Metadata[metaSource] == SourceUser
			end.Continued = tr.Metadata[goals.MetaKind] == goals.KindGoalContinue
			if !end.Failed {
				end.FinalText = tr.Result
				// A response cut at the output limit ends the turn with
				// that error as its result (the loop's continuations are
				// spent).
				if strings.HasPrefix(tr.Result, outputLimitErrorPrefix) {
					end.ErrorCode, end.Error = goals.CodeOutputLimit, tr.Result
				}
			}
		}
	}
	if end.Failed {
		end.ErrorCode = goalErrorCode(p.ErrorCode, p.Error)
		if p.ErrorAPI == providers.APIErrorUsageLimit {
			end.ErrorCode = goals.CodeUsageLimit
		}
	} else if !end.Cancelled {
		end.UsedTools = m.s.TurnUsedTools(ctx, env.SessionID, p.TurnID)
	}
	m.bg.spawn(func(ctx context.Context) { m.svc.OnTurnEnd(ctx, end) })
}

// outputLimitErrorPrefix starts agent.OutputLimitError's text.
const outputLimitErrorPrefix = "API Error: Claude's response exceeded the "

var (
	goalBillingWords  = regexp.MustCompile(`(?i)credit balance is too low|billing|insufficient_quota|payment required`)
	goalNotFoundWords = regexp.MustCompile(`(?i)model_not_found|model[^.]{0,40}(?:not found|does not exist|not exist)|not_found_error`)
)

// goalErrorCode refines a failed turn's error code for the goal loop
// (Claude Code's mR): a request too long for the model is the context
// limit; a billing refusal and a missing model are unrecoverable.
func goalErrorCode(code, text string) string {
	switch code {
	case ErrCodeBadRequest, ErrCodeProvider:
		pe := &providers.Error{Kind: providers.ErrBadRequest, Msg: text}
		if _, ok := providers.PromptTooLong(pe); ok {
			return goals.CodeContextLimit
		}
		if goalBillingWords.MatchString(text) {
			return goals.CodeBilling
		}
		if goalNotFoundWords.MatchString(text) {
			return goals.CodeModelNotFound
		}
	}
	return code
}

// backgroundWork lists a session's running background work as Claude
// Code counts it for a deferred goal evaluation (its Ch: running agent
// tasks and local_bash tasks, monitors included; WebSocket monitors are
// not counted): the session's running background subagents (a subagent
// waiting on its own background work still runs), its running processes
// (background shells, `!` commands moved to the background, processes
// a client started) and the processes of its command monitors.
func (m *GoalsModule) backgroundWork(ctx context.Context, sessionID string) ([]goals.Work, error) {
	var work []goals.Work
	if am := m.s.Agents(); am != nil {
		runs, err := am.runs.RunsByParentTx(ctx, m.s.db.SQL(), sessionID)
		if err != nil {
			return nil, err
		}
		for _, r := range runs {
			if r.Background && r.Status == sqlite.RunRunning {
				work = append(work, goals.Work{ID: r.ChildSessionID, Kind: goals.WorkSubagent, Text: r.Description, StartedAt: r.StartedAt})
			}
		}
	}
	if pm := ProcsOf(m.s); pm != nil {
		list, err := pm.List(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			if p.Status != procs.StatusRunning {
				continue
			}
			w := goals.Work{ID: p.ID, Kind: goals.WorkShell, Text: p.Command, StartedAt: p.StartedAt}
			if p.StartedBy == procs.StartedByMonitor {
				if strings.HasPrefix(p.Command, "websocket ") {
					continue // Claude Code's monitor_ws is not background work
				}
				w.Kind = goals.WorkMonitor
				if mons := pm.MonitorsOfProcess(p.ID); len(mons) > 0 {
					w.ID, w.Text = mons[0].ID, mons[0].Description
				} else {
					w.Text = strings.TrimPrefix(p.Name, "monitor: ")
				}
			}
			work = append(work, w)
		}
	}
	goals.SortWork(work)
	return work, nil
}

// TurnUsedTools reports whether the turn made a tool call.
func (s *Services) TurnUsedTools(ctx context.Context, sessionID, turnID string) bool {
	var one int
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT 1 FROM conversation_items WHERE session_id=? AND turn_id=? AND type=? LIMIT 1`, sessionID, turnID, conversation.ToolCall).Scan(&one)
	return err == nil
}

// StopBlockCap is the number of consecutive blocked stops honoured under
// lookup (CLAUDE_CODE_STOP_HOOK_BLOCK_CAP or its SXH_ name; 0 or less:
// no cap).
func StopBlockCap(lookup envx.Source) int {
	v, _ := envx.Aliased(lookup)("CLAUDE_CODE_STOP_HOOK_BLOCK_CAP")
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
		return n
	}
	return hookfeedback.DefaultStopBlockCap
}

// StopHookInputFunc builds the Stop event's JSON of a session's turn.
type StopHookInputFunc func(ctx context.Context, sessionID, turnID, lastMessage string, active bool) string

// SetAgentSkillBlocks installs the extensions module's texts of the
// skills a subagent's definition preloads.
func (s *Services) SetAgentSkillBlocks(f func(context.Context, *session.Session) []string) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.agentSkillBlocks = f
}

// skillBlocks are the texts of the skills sess preloads.
func (s *Services) skillBlocks(ctx context.Context, sess *session.Session) []string {
	s.ext.mu.RLock()
	f := s.ext.agentSkillBlocks
	s.ext.mu.RUnlock()
	if f == nil || sess.Config[ConfigAgentSkills] == "" {
		return nil
	}
	return f(ctx, sess)
}

// SetStopHookInput installs the extensions module's StopHookInputFunc.
func (s *Services) SetStopHookInput(f StopHookInputFunc) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.stopHookInput = f
}

// hookInput is the Stop event the goal's check judges.
// ContextSourceGoalFeedback is the source of the context item that
// keeps the feedback of a goal check nothing answered: the check that
// went over the cap of blocked stops (goals.Deps.Note).
const ContextSourceGoalFeedback = "goal_feedback"

// note adds text to the session's conversation as a context item of the
// turn that ended; the model reads it with the next message.
func (m *GoalsModule) note(ctx context.Context, sessionID, turnID, text string) error {
	raw, err := json.Marshal(map[string]any{"text": text, "source": ContextSourceGoalFeedback})
	if err != nil {
		return err
	}
	item, err := conversation.New(sessionID, turnID, conversation.Context, raw)
	if err != nil {
		return err
	}
	s := m.s
	_, err = s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
		return s.repos.Items.AppendTx(ctx, tx, item)
	}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type), "source": ContextSourceGoalFeedback}))
	return err
}

// ContextSourceGoalCleared is the source of the context items that keep
// the record of the user's /goal clear for the model.
const ContextSourceGoalCleared = "goal_cleared"

// userCleared implements goals.Deps.UserCleared: the model reads the
// record Claude Code 2.1.358 leaves of a "/goal clear" that cleared a
// goal (live, auto-tui-goal), the command and
// "<local-command-stdout>Goal cleared: <condition></local-command-stdout>",
// with its next message. They are context items, not a local_command
// item: the clients draw the clear from goal.cleared, whoever cleared
// it. While a turn runs they wait for its end, as a client's record
// does (SessionRecordLocalCommand).
func (m *GoalsModule) userCleared(ctx context.Context, sessionID, condition string) error {
	s := m.s
	wm, err := s.wsModule()
	if err != nil {
		return err
	}
	out := goals.ClearedText(condition)
	texts := LocalCommandBlocks("goal", "clear", &out, nil)[1:] // without the caveat, as a "system" record
	var items []*conversation.Item
	for _, t := range texts {
		raw, err := json.Marshal(map[string]any{"text": t, "source": ContextSourceGoalCleared})
		if err != nil {
			return err
		}
		item, err := conversation.New(sessionID, "", conversation.Context, raw)
		if err != nil {
			return err
		}
		items = append(items, item)
	}
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, err = s.RunInSession(recCtx, sessionID, func(ctx context.Context) (any, error) {
		cur, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			return nil, ErrNotFound
		}
		active := false
		if cur.CurrentTurnID != "" {
			if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), cur.CurrentTurnID); err == nil && tr.Status.Active() {
				active = true
			}
		}
		if active {
			return nil, s.db.WithTx(ctx, func(tx *sqlTx) error {
				for n, it := range items {
					if _, err := tx.ExecContext(ctx, `INSERT INTO pending_shell_items(item_id, session_id, item_type, content, created_at) VALUES(?,?,?,?,?)`,
						it.ID, sessionID, string(it.Type), string(it.Content), it.CreatedAt.UnixNano()+int64(n)); err != nil {
						return err
					}
				}
				return nil
			})
		}
		if err := wm.flushPendingShell(ctx, sessionID); err != nil {
			return nil, err
		}
		evs := make([]Event, 0, len(items))
		for _, it := range items {
			evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": it.ID, "turn_id": "", "type": string(it.Type), "source": ContextSourceGoalCleared}))
		}
		_, err = s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
			for _, it := range items {
				if err := s.repos.Items.AppendTx(ctx, tx, it); err != nil {
					return err
				}
			}
			return nil
		}, evs...)
		return nil, err
	})
	return err
}

func (m *GoalsModule) hookInput(ctx context.Context, end goals.TurnEnd) string {
	m.s.ext.mu.RLock()
	f := m.s.ext.stopHookInput
	m.s.ext.mu.RUnlock()
	if f == nil {
		return ""
	}
	return string(hooks.WithoutTurnID([]byte(f(ctx, end.SessionID, end.TurnID, end.FinalText, end.Continued))))
}

// complete asks the goal's evaluator: a prompt hook's request (the
// conversation, then the question; evaluateHook) to
// goals.provider/goals.model, else a prompt hook's default model.
func (m *GoalsModule) complete(ctx context.Context, sessionID, system, user string) (goals.Completion, error) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return goals.Completion{}, err
	}
	ms, err := m.s.modelSettingsNoCache(sess)
	if err != nil {
		return goals.Completion{}, err
	}
	ctx = m.s.WithSessionEnv(ctx, sess) // the project's settings env (NET-23)
	c := m.s.cfg.Goals
	first, prov := ModelTarget{Provider: ms.ProviderName, Model: ms.Model}, ms.Provider
	if c.Provider != "" {
		if prov, err = m.s.provReg.Get(c.Provider); err != nil {
			return goals.Completion{}, fmt.Errorf("goals.provider: %w", err)
		}
		first = ModelTarget{Provider: c.Provider, Model: m.s.providerModel(c.Provider)}
	}
	if c.Model != "" {
		first.Model = c.Model
	} else {
		first.Model = m.s.hookDefaultModel(ctx, sess, prov, first.Provider, first.Model)
	}
	if use := m.s.helperModel(sess, first.Model, ms.Model); use != first.Model {
		first = ModelTarget{Provider: ms.ProviderName, Model: ms.Model}
	}
	a, err := m.s.evaluateHook(ctx, sess, hookEval{system: system, text: user, schema: goals.VerdictSchema, transcript: true, first: first})
	out := goals.Completion{Text: a.text, Provider: a.used.Provider, Model: a.used.Model}
	if u := a.usage; u != nil && !u.IsZero() {
		out.Usage = map[string]int64{
			"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
			"cache_read_tokens": u.CacheReadTokens, "cache_write_tokens": u.CacheWriteTokens,
		}
	}
	return out, err
}

// CLAUDE_CODE_GOAL_CHECKIN_MINUTES is Claude Code's first "Goal
// check-in" threshold in minutes (int, 0 to 10080; 0 turns check-ins
// off). It is read from the session's environment and wins over
// goals.checkin_interval.
const (
	envGoalCheckinMinutes = "CLAUDE_CODE_GOAL_CHECKIN_MINUTES"
	goalCheckinMinutesMax = 10080
)
