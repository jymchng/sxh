package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/goals"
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
		Store: goalStore{s}, Complete: m.complete, Transcript: m.transcript,
		Enqueue: s.enqueueTurnID, TurnQueued: s.turnQueued, Logger: s.log,
		BackgroundWork: m.backgroundWork, SessionBusy: m.sessionBusy, Go: m.bg.spawn,
	})
	if err != nil {
		return err
	}
	m.svc = svc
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

// Recover implements Module. Goals are durable rows; nothing is resumed
// (a restart never sends a continuation).
func (m *GoalsModule) Recover(context.Context) error { return nil }

// Close implements Module: evaluations in flight are cancelled.
func (m *GoalsModule) Close(ctx context.Context) error { return m.bg.close(ctx) }

// onTurnEnd evaluates the session's goal after one of its turns ended.
func (m *GoalsModule) onTurnEnd(ctx context.Context, env events.Envelope) {
	if m.s.ShuttingDown() {
		return
	}
	var p struct {
		TurnID string `json:"turn_id"`
		Error  string `json:"error"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.TurnID == "" {
		return
	}
	g, err := m.svc.Get(ctx, env.SessionID)
	if err != nil {
		return // no goal: nothing to do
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
	if !end.Failed && !end.Cancelled {
		if tr, err := m.s.TurnLookup(ctx, p.TurnID); err == nil {
			end.FinalText = tr.Result
			end.ByUser = tr.Metadata[metaSource] == SourceUser
		}
	}
	m.bg.spawn(func(ctx context.Context) { m.svc.OnTurnEnd(ctx, end) })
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

// sessionBusy reports a turn of the session running or waiting in its
// queue.
func (m *GoalsModule) sessionBusy(ctx context.Context, sessionID string) bool {
	var one int
	err := m.s.db.SQL().QueryRowContext(ctx, `SELECT 1 FROM turns WHERE session_id=? AND status IN (?,?,?,?) LIMIT 1`,
		sessionID, turn.Queued, turn.Pending, turn.Running, turn.WaitingForApproval).Scan(&one)
	return err == nil
}

// complete makes the evaluator's model call: tool-less, one user
// message, on goals.provider/goals.model or the session's provider and
// model.
func (m *GoalsModule) complete(ctx context.Context, sessionID, system, user string) (goals.Completion, error) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return goals.Completion{}, err
	}
	ms, err := m.s.modelSettings(sess)
	if err != nil {
		return goals.Completion{}, err
	}
	ctx = m.s.WithSessionEnv(ctx, sess) // the project's settings env (NET-23)
	c := m.s.cfg.Goals
	if c.Provider != "" {
		prov, err := m.s.provReg.Get(c.Provider)
		if err != nil {
			return goals.Completion{}, fmt.Errorf("goals.provider: %w", err)
		}
		ms.Provider, ms.ProviderName, ms.Model = prov, c.Provider, m.s.providerModel(c.Provider)
	}
	if c.Model != "" {
		ms.Model = c.Model
	}
	out := goals.Completion{Provider: ms.ProviderName, Model: ms.Model}
	stream, err := ms.Provider.CreateResponse(ctx, providers.Request{
		Model: ms.Model, System: system, MaxTokens: 512,
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: user}}}},
	})
	if err != nil {
		return out, err
	}
	defer stream.Close()
	var text strings.Builder
	var final *providers.Message
	for {
		ev, err := stream.Next(ctx)
		if errors.Is(err, providers.ErrStreamClosed) || errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		switch ev.Kind {
		case providers.EventDelta:
			text.WriteString(ev.Delta)
		case providers.EventMessageComplete:
			final = ev.Message
			if ev.Usage != nil && !ev.Usage.IsZero() {
				out.Usage = map[string]int64{
					"input_tokens": ev.Usage.InputTokens, "output_tokens": ev.Usage.OutputTokens,
					"cache_read_tokens": ev.Usage.CacheReadTokens, "cache_write_tokens": ev.Usage.CacheWriteTokens,
				}
			}
		case providers.EventError:
			return out, ev.Err
		}
		if final != nil {
			break
		}
	}
	out.Text = text.String()
	if final != nil {
		out.Text = final.Text()
	}
	return out, nil
}

// transcriptItems bounds the conversation items rendered for the
// evaluator.
const transcriptItems = 120

// transcript renders the session's recent conversation as plain text,
// most recent last, keeping the last maxBytes.
func (m *GoalsModule) transcript(ctx context.Context, sessionID string, maxBytes int) (string, error) {
	var maxSeq int64
	if err := m.s.db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM conversation_items WHERE session_id=?`, sessionID).Scan(&maxSeq); err != nil {
		return "", err
	}
	after := maxSeq - transcriptItems
	if after < 0 {
		after = 0
	}
	items, err := m.s.ConversationList(ctx, sessionID, after, transcriptItems)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, it := range items {
		if line := renderItem(it); line != "" {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	out := b.String()
	if maxBytes > 0 && len(out) > maxBytes {
		out = "…" + out[len(out)-maxBytes:]
	}
	return out, nil
}

func renderItem(it *conversation.Item) string {
	var c struct {
		Text      string          `json:"text"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Output    json.RawMessage `json:"output"`
		IsError   bool            `json:"is_error"`
	}
	_ = json.Unmarshal(it.Content, &c)
	cut := func(s string, n int) string {
		if len(s) > n {
			return s[:n] + "…"
		}
		return s
	}
	switch it.Type {
	case conversation.UserMessage:
		return "user: " + c.Text
	case conversation.AssistantMessage:
		return "assistant: " + c.Text
	case conversation.ToolCall:
		return fmt.Sprintf("tool_call %s %s", c.Name, cut(string(c.Arguments), 1000))
	case conversation.ToolResult:
		out := string(c.Output)
		var inner struct {
			Output string `json:"output"`
		}
		if json.Unmarshal(c.Output, &inner) == nil && inner.Output != "" {
			out = inner.Output
		}
		label := "tool_result"
		if c.IsError {
			label = "tool_result (error)"
		}
		return label + ": " + cut(out, 3000)
	case conversation.Context:
		return "context: " + cut(c.Text, 2000)
	}
	return ""
}
