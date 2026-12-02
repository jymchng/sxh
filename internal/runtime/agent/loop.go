// Package agent implements the agent execution loop: context assembly,
// provider streaming, tool-call orchestration with permission gating,
// checkpointing and durable lifecycle events. The loop is cancellable at
// every stage and never blocks an actor: it runs on its own goroutine
// inside a supervised worker.
//
// Extension points (see hooks.go): Config.Resolve re-selects provider,
// model, system prompt and effort before every model call; Config.Hooks
// adds context builders, model/tool call hooks, tool filters, turn-end
// observers and item mappers for history reconstruction.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/agent"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// Store is the loop's durable-side facade, satisfied by the application
// event/persistence service. Durable calls append events and items
// atomically with any related state and wake the outbox dispatcher.
type Store interface {
	// History returns the session conversation in order.
	History(ctx context.Context, sessionID string) ([]conversation.Item, error)
	// CommitMessage persists one conversation item plus its durable
	// message.created event atomically.
	CommitMessage(ctx context.Context, sessionID, turnID string, it *conversation.Item) error
	// Checkpoint records a loop-stage checkpoint.
	Checkpoint(ctx context.Context, sessionID, turnID, stage string, state any) error
	// Durable appends a durable domain event.
	Durable(ctx context.Context, sessionID, typ string, payload map[string]any) error
	// Ephemeral publishes a transient progress signal (droppable).
	Ephemeral(ctx context.Context, sessionID, typ string, payload map[string]any)
}

// ArtifactSink stores oversized tool outputs out-of-band.
type ArtifactSink interface {
	PutRef(ctx context.Context, sessionID string, data []byte, contentType string) (json.RawMessage, error)
}

// Config bounds loop behaviour.
type Config struct {
	MaxIterations int
	RetryAttempts int
	RetryBackoff  time.Duration
	MaxOutput     int // truncation of model-visible tool output (bytes)

	// Hooks are optional extension points (nil = none).
	Hooks *Hooks
	// Resolve, when set, selects provider/model/system/effort before
	// every model call (see Resolver). Nil keeps the constructor provider
	// and the TurnRequest values.
	Resolve Resolver
}

// DefaultConfig matches the documented daemon defaults.
func DefaultConfig() Config {
	return Config{MaxIterations: 25, RetryAttempts: 2, RetryBackoff: 300 * time.Millisecond, MaxOutput: 16 << 10}
}

// TurnRequest is one agent execution request.
type TurnRequest struct {
	SessionID     string
	TurnID        string
	WorkspacePath string
	Model         string
	SystemPrompt  string
	MaxTokens     int
	// Effort is sent as providers.Request.Effort when no Resolver is set.
	Effort string
}

// Loop executes agent turns.
type Loop struct {
	prov      providers.Provider
	provName  string
	registry  *tools.Registry
	executor  *tools.Executor
	store     Store
	artifacts ArtifactSink
	cfg       Config
	logger    *slog.Logger
}

// New builds a loop. A Config with MaxIterations <= 0 takes the
// DefaultConfig bounds (Hooks and Resolve are kept).
func New(prov providers.Provider, provName string, registry *tools.Registry, executor *tools.Executor, store Store, arts ArtifactSink, cfg Config, logger *slog.Logger) *Loop {
	if cfg.MaxIterations <= 0 {
		d := DefaultConfig()
		d.Hooks, d.Resolve = cfg.Hooks, cfg.Resolve
		cfg = d
	}
	if cfg.MaxOutput <= 0 {
		cfg.MaxOutput = DefaultConfig().MaxOutput
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Loop{prov: prov, provName: provName, registry: registry, executor: executor, store: store, artifacts: arts, cfg: cfg, logger: logger}
}

// ErrInterrupted wraps cancellation for callers distinguishing user
// cancellation from failures.
var ErrInterrupted = errors.New("agent: interrupted")

// resolve returns the effective settings for the next model call.
func (l *Loop) resolve(ctx context.Context, tr TurnRequest) (ModelSettings, error) {
	s := ModelSettings{Model: tr.Model, System: tr.SystemPrompt, Effort: tr.Effort}
	if l.cfg.Resolve != nil {
		r, err := l.cfg.Resolve(ctx)
		if err != nil {
			return ModelSettings{}, fmt.Errorf("agent: resolve model settings: %w", err)
		}
		s = r
	}
	if s.Provider == nil {
		s.Provider = l.prov
		if s.ProviderName == "" {
			s.ProviderName = l.provName
		}
	}
	if s.ProviderName == "" && s.Provider != nil {
		s.ProviderName = s.Provider.Name()
	}
	if s.Provider == nil {
		return ModelSettings{}, errors.New("agent: no provider configured")
	}
	return s, nil
}

// Run executes the full agent loop for one turn and returns the final
// assistant text.
//
// Per model response the loop persists: the assistant_message item (when
// the response has text; its id is the pre-allocated id carried by the
// response's message.delta/agent.thinking events), then ALL tool_call
// items (tagged with response_id), then each tool's tool_result item as
// it completes. The provider sees one assistant message per response and
// one tool message carrying all of its results; HistoryToMessages
// rebuilds exactly that grouping from storage.
func (l *Loop) Run(ctx context.Context, tr TurnRequest) (final string, err error) {
	hooks := l.cfg.Hooks
	iteration := 0
	defer func() {
		hooks.turnEnd(context.WithoutCancel(ctx), TurnEnd{
			SessionID: tr.SessionID, TurnID: tr.TurnID, Iterations: iteration, FinalText: final, Err: err,
		})
	}()
	fail := func(e error) (string, error) {
		if ctx.Err() == nil {
			payload := map[string]any{"turn_id": tr.TurnID, "error": e.Error()}
			if iteration > 0 {
				payload["iteration"] = iteration
			}
			_ = l.store.Durable(ctx, tr.SessionID, event.AgentFailed, payload)
		}
		return "", e
	}

	settings, err := l.resolve(ctx, tr)
	if err != nil {
		return fail(err)
	}
	if err := l.store.Durable(ctx, tr.SessionID, event.AgentStarted, map[string]any{
		"turn_id": tr.TurnID, "provider": settings.ProviderName, "model": settings.Model,
	}); err != nil {
		return "", err
	}
	history, err := l.store.History(ctx, tr.SessionID)
	if err != nil {
		return "", fmt.Errorf("agent: load history: %w", err)
	}
	messages := HistoryToMessagesWith(history, hooks.mappers())

	finalText := ""
	for {
		iteration++
		if iteration > l.cfg.MaxIterations {
			return fail(fmt.Errorf("agent: iteration limit %d reached", l.cfg.MaxIterations))
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if iteration > 1 {
			if settings, err = l.resolve(ctx, tr); err != nil {
				return fail(err)
			}
		}
		info := TurnInfo{
			SessionID: tr.SessionID, TurnID: tr.TurnID, WorkspacePath: tr.WorkspacePath,
			Iteration: iteration, ProviderName: settings.ProviderName, Model: settings.Model,
		}

		// Offered tools: registry, narrowed by the tool filters.
		var defs []tools.Definition
		if l.registry != nil {
			defs = l.registry.List()
		}
		defs = hooks.filterTools(ctx, info, defs)
		allowed := make(map[string]tools.Definition, len(defs))
		names := make([]string, 0, len(defs))
		for _, d := range defs {
			allowed[d.Name] = d
			names = append(names, d.Name)
		}
		sections, err := hooks.contextSections(ctx, info)
		if err != nil {
			return fail(fmt.Errorf("agent: context builder: %w", err))
		}

		req := providers.Request{
			Model:     settings.Model,
			System:    systemPrompt(settings.System, tr.WorkspacePath, names, sections),
			Messages:  append([]providers.Message(nil), messages...),
			Tools:     toProviderDefs(defs),
			MaxTokens: tr.MaxTokens,
			Effort:    settings.Effort,
		}
		cs := &CallState{TurnInfo: info, Provider: settings.Provider, Request: &req}
		if err := hooks.beforeModel(ctx, cs); err != nil {
			return fail(fmt.Errorf("agent: before model call: %w", err))
		}

		_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageModel), map[string]any{
			"iteration": iteration,
		})
		res, err := l.callProvider(ctx, cs, domain.NewItemID())
		if err != nil {
			return fail(err)
		}
		// AfterModelCall hooks run first so they may adjust the response
		// (and its Usage) before anything is recorded. Pricing/ledger
		// code enriches usage.recorded transactionally through an event
		// commit hook (application.EventService.RegisterCommitHook).
		hooks.afterModel(ctx, cs, res)
		if res.Usage != nil && !res.Usage.IsZero() {
			_ = l.store.Durable(ctx, tr.SessionID, event.UsageRecorded, map[string]any{
				"turn_id":            tr.TurnID,
				"item_id":            res.ItemID,
				"iteration":          iteration,
				"provider":           cs.ProviderName,
				"model":              cs.Request.Model,
				"input_tokens":       res.Usage.InputTokens,
				"output_tokens":      res.Usage.OutputTokens,
				"cache_read_tokens":  res.Usage.CacheReadTokens,
				"cache_write_tokens": res.Usage.CacheWriteTokens,
				"duration_ms":        res.Duration.Milliseconds(),
				"stop_reason":        res.StopReason,
			})
		}

		text := res.Message.Text()
		uses := res.Message.ToolUses()
		if text != "" {
			item, err := conversation.NewAssistantMessage(tr.SessionID, tr.TurnID, text)
			if err == nil {
				item.ID = res.ItemID
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
					return "", fmt.Errorf("agent: persist assistant message: %w", err)
				}
			}
		}
		if text != "" || len(uses) > 0 {
			messages = append(messages, assistantMessage(text, uses))
		}

		if len(uses) == 0 {
			finalText = text
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageComplete), map[string]any{
				"iteration": iteration,
			})
			break
		}

		// Persist every tool call of the response before executing any.
		for _, use := range uses {
			item, err := toolCallItem(tr, res.ItemID, use)
			if err != nil {
				continue
			}
			if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
				return "", fmt.Errorf("agent: persist tool call: %w", err)
			}
		}

		results := make([]providers.ContentBlock, 0, len(uses))
		for i, use := range uses {
			if err := ctx.Err(); err != nil {
				l.abandonCalls(ctx, tr, uses[i:], "turn cancelled before the tool ran")
				return "", err
			}
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageTools), map[string]any{
				"iteration": iteration, "pending_call": use.CallID, "tool": use.Name,
			})
			l.store.Ephemeral(ctx, tr.SessionID, event.AgentProgress, map[string]any{
				"phase": agent.PhaseToolCall, "tool": use.Name, "call_id": use.CallID, "turn_id": tr.TurnID,
			})
			out, err := l.runTool(ctx, hooks, info, use, allowed)
			if err != nil {
				l.abandonCalls(ctx, tr, uses[i:], "turn aborted: "+err.Error())
				return fail(fmt.Errorf("agent: before tool call: %w", err))
			}
			output := l.boundOutput(ctx, tr.SessionID, out.Output)
			resultItem, _ := conversation.NewToolResult(tr.SessionID, tr.TurnID, use.CallID, mustJSON(map[string]any{
				"output": output, "is_error": out.IsError,
			}), out.IsError)
			if resultItem != nil {
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, resultItem); err != nil {
					return "", fmt.Errorf("agent: persist tool result: %w", err)
				}
			}
			results = append(results, providers.ToolResultBlock{CallID: use.CallID, Content: output, IsError: out.IsError})
		}
		messages = append(messages, providers.Message{Role: providers.RoleTool, Blocks: results})
	}

	if err := l.store.Durable(ctx, tr.SessionID, event.AgentCompleted, map[string]any{
		"turn_id": tr.TurnID, "iterations": iteration,
	}); err != nil {
		return "", err
	}
	return finalText, nil
}

// runTool authorises (filters + BeforeToolCall hooks) and executes one
// tool call. The error is reserved for hook failures that abort the turn.
func (l *Loop) runTool(ctx context.Context, hooks *Hooks, info TurnInfo, use providers.ToolUseBlock, allowed map[string]tools.Definition) (tools.Result, error) {
	def, ok := allowed[use.Name]
	call := &ToolCallInfo{TurnInfo: info, CallID: use.CallID, Name: use.Name, Input: use.Input, Definition: def}
	var res tools.Result
	switch {
	case !ok:
		res = tools.Result{Output: fmt.Sprintf("tool %s is not available", use.Name), IsError: true}
	default:
		pre, err := hooks.beforeTool(ctx, call)
		if err != nil {
			return tools.Result{}, err
		}
		if pre != nil {
			res = *pre
			break
		}
		r, execErr := l.executor.ExecuteCall(ctx, tools.Call{
			SessionID: info.SessionID, TurnID: info.TurnID, CallID: use.CallID,
			RequestedBy: "agent", Name: use.Name, Input: call.Input,
		})
		res = r
		if execErr != nil {
			res.Output = fmt.Sprintf("tool execution aborted: %v", execErr)
			res.IsError = true
		}
	}
	hooks.afterTool(ctx, call, &res)
	return res, nil
}

// boundOutput keeps model-visible tool output bounded: oversized outputs
// become artifacts and the model sees an excerpt plus a reference.
func (l *Loop) boundOutput(ctx context.Context, sessionID, output string) string {
	if len(output) <= l.cfg.MaxOutput {
		return output
	}
	if l.artifacts != nil {
		if refRaw, err := l.artifacts.PutRef(ctx, sessionID, []byte(output), "text/plain"); err == nil {
			return fmt.Sprintf("%s\n[full output stored as artifact %s]", output[:l.cfg.MaxOutput], refRaw)
		}
	}
	return output[:l.cfg.MaxOutput] + "\n[output truncated]"
}

// abandonCalls records error results for persisted tool calls that will
// never run, so the stored history stays well-formed (every tool_use has
// a tool_result) for the next turn. Best effort; runs uncancelled.
func (l *Loop) abandonCalls(ctx context.Context, tr TurnRequest, uses []providers.ToolUseBlock, reason string) {
	bg := context.WithoutCancel(ctx)
	for _, use := range uses {
		item, err := conversation.NewToolResult(tr.SessionID, tr.TurnID, use.CallID, mustJSON(map[string]any{
			"output": "tool call not executed: " + reason, "is_error": true,
		}), true)
		if err != nil {
			continue
		}
		if err := l.store.CommitMessage(bg, tr.SessionID, tr.TurnID, item); err != nil {
			l.logger.Warn("agent: record abandoned tool call", "call_id", use.CallID, "err", err)
		}
	}
}

// callProvider opens the stream, forwards text and reasoning deltas as
// ephemeral events correlated by itemID, retries retryable failures and
// returns the completed response.
func (l *Loop) callProvider(ctx context.Context, cs *CallState, itemID string) (*ModelResult, error) {
	prov, name := cs.Provider, cs.ProviderName
	var lastErr error
	for attempt := 0; attempt <= l.cfg.RetryAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(l.cfg.RetryBackoff):
			}
		}
		start := time.Now()
		stream, err := prov.CreateResponse(ctx, *cs.Request)
		if err != nil {
			lastErr = err
			if pe, ok := providers.AsError(err); ok && pe.Retryable {
				l.logger.Warn("provider call failed (retrying)", "provider", name, "attempt", attempt+1, "err", err)
				continue
			}
			return nil, fmt.Errorf("agent: provider %s: %w", name, err)
		}

		res := &ModelResult{ItemID: itemID, Attempts: attempt + 1}
		var reasoning strings.Builder
		textIdx, thinkIdx := 0, 0
		base := func(delta string, index int) map[string]any {
			return map[string]any{
				"turn_id": cs.TurnID, "iteration": cs.Iteration, "item_id": itemID,
				"index": index, "attempt": attempt + 1, "delta": delta,
			}
		}
		consumeErr := func() error {
			for {
				ev, err := stream.Next(ctx)
				if err != nil {
					if errors.Is(err, providers.ErrStreamClosed) {
						return nil
					}
					return retryable(err)
				}
				switch ev.Kind {
				case providers.EventDelta:
					l.store.Ephemeral(ctx, cs.SessionID, event.MessageDelta, base(ev.Delta, textIdx))
					textIdx++
				case providers.EventReasoningDelta:
					reasoning.WriteString(ev.Delta)
					l.store.Ephemeral(ctx, cs.SessionID, event.AgentThinking, base(ev.Delta, thinkIdx))
					thinkIdx++
				case providers.EventMessageComplete:
					if ev.Message != nil {
						res.Message = *ev.Message
					}
					res.Usage = ev.Usage
				case providers.EventError:
					return retryable(ev.Err)
				}
			}
		}()
		_ = stream.Close()

		if consumeErr == nil {
			res.Duration = time.Since(start)
			res.Reasoning = reasoning.String()
			res.StopReason = res.Message.StopReason
			return res, nil
		}
		if re, ok := consumeErr.(errRetry); ok && ctx.Err() == nil {
			lastErr = re.err
			l.logger.Warn("provider stream failed (retrying)", "provider", name, "attempt", attempt+1, "err", re.err)
			continue
		} else if ok {
			consumeErr = re.err
		}
		return nil, fmt.Errorf("agent: stream: %w", consumeErr)
	}
	return nil, fmt.Errorf("agent: provider %s exhausted retries: %w", name, lastErr)
}

type errRetry struct{ err error }

func (e errRetry) Error() string { return e.err.Error() }

// retryable wraps retryable provider errors so callProvider retries them.
func retryable(err error) error {
	if pe, ok := providers.AsError(err); ok && pe.Retryable {
		return errRetry{pe}
	}
	return err
}

// systemPrompt assembles the system prompt: the session/user part, the
// loop's base instructions (with the offered tool names) and the
// ContextBuilder sections.
func systemPrompt(user, workspacePath string, toolNames []string, sections []string) string {
	var b strings.Builder
	if user != "" {
		b.WriteString(user)
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "You are sxh, an autonomous coding agent.\nWorkspace root: %s\n", workspacePath)
	if len(toolNames) > 0 {
		fmt.Fprintf(&b, "Available tools: %s\n", strings.Join(toolNames, ", "))
	}
	b.WriteString("Stay inside the workspace. Ask for approval before destructive operations.\n")
	for _, s := range sections {
		b.WriteString("\n")
		b.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// assistantMessage is the canonical provider form of one response: text
// first, then every tool use (HistoryToMessages produces the same).
func assistantMessage(text string, uses []providers.ToolUseBlock) providers.Message {
	msg := providers.Message{Role: providers.RoleAssistant}
	if text != "" {
		msg.Blocks = append(msg.Blocks, providers.TextBlock{Text: text})
	}
	for _, u := range uses {
		msg.Blocks = append(msg.Blocks, u)
	}
	return msg
}

// toolCallItem builds a tool_call item tied to its response.
func toolCallItem(tr TurnRequest, responseID string, use providers.ToolUseBlock) (*conversation.Item, error) {
	args := use.Input
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	return conversation.New(tr.SessionID, tr.TurnID, conversation.ToolCall, mustJSON(map[string]any{
		"call_id": use.CallID, "name": use.Name, "arguments": args, "response_id": responseID,
	}))
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}
