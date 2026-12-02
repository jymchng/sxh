// Package agent implements the agent execution loop: context assembly,
// provider streaming, tool-call orchestration with permission gating,
// checkpointing and durable lifecycle events. The loop is cancellable at
// every stage and never blocks an actor: it runs on its own goroutine
// inside a supervised worker.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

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

// New builds a loop.
func New(prov providers.Provider, provName string, registry *tools.Registry, executor *tools.Executor, store Store, arts ArtifactSink, cfg Config, logger *slog.Logger) *Loop {
	if cfg.MaxIterations <= 0 {
		cfg = DefaultConfig()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Loop{prov: prov, provName: provName, registry: registry, executor: executor, store: store, artifacts: arts, cfg: cfg, logger: logger}
}

// ErrInterrupted wraps cancellation for callers distinguishing user
// cancellation from failures.
var ErrInterrupted = errors.New("agent: interrupted")

// Run executes the full agent loop for one turn and returns the final
// assistant text.
func (l *Loop) Run(ctx context.Context, tr TurnRequest) (string, error) {
	if err := l.store.Durable(ctx, tr.SessionID, event.AgentStarted, map[string]any{
		"turn_id": tr.TurnID, "provider": l.provName, "model": tr.Model,
	}); err != nil {
		return "", err
	}
	history, err := l.store.History(ctx, tr.SessionID)
	if err != nil {
		return "", fmt.Errorf("agent: load history: %w", err)
	}
	messages := HistoryToMessages(history)
	toolDefs := ToolDefs(l.registry)

	finalText := ""
	iteration := 0
	for {
		iteration++
		if iteration > l.cfg.MaxIterations {
			err := fmt.Errorf("agent: iteration limit %d reached", l.cfg.MaxIterations)
			_ = l.store.Durable(ctx, tr.SessionID, event.AgentFailed, map[string]any{
				"turn_id": tr.TurnID, "error": err.Error(),
			})
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}

		_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageModel), map[string]any{
			"iteration": iteration,
		})
		msg, usage, err := l.callProvider(ctx, tr, messages, toolDefs)
		if err != nil {
			_ = l.store.Durable(ctx, tr.SessionID, event.AgentFailed, map[string]any{
				"turn_id": tr.TurnID, "error": err.Error(), "iteration": iteration,
			})
			return "", err
		}
		_ = usage

		// Persist the assistant message (text) when it carries one; pure
		// tool-call messages are recorded via their tool_call items.
		if len(msg.Blocks) > 0 {
			if item, err := assistantItem(tr, msg); err == nil && item != nil {
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
					return "", fmt.Errorf("agent: persist assistant message: %w", err)
				}
			}
		}

		uses := msg.ToolUses()
		if len(uses) == 0 {
			finalText = msg.Text()
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageComplete), map[string]any{
				"iteration": iteration,
			})
			break
		}

		// Execute each tool call; results feed the next model call.
		for _, use := range uses {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageTools), map[string]any{
				"iteration": iteration, "pending_call": use.CallID, "tool": use.Name,
			})
			l.store.Ephemeral(ctx, tr.SessionID, event.AgentProgress, map[string]any{
				"phase": agent.PhaseToolCall, "tool": use.Name, "call_id": use.CallID,
			})

			callItem, _ := conversation.NewToolCall(tr.SessionID, tr.TurnID, use.CallID, use.Name, use.Input)
			if callItem != nil {
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, callItem); err != nil {
					return "", fmt.Errorf("agent: persist tool call: %w", err)
				}
			}

			res, execErr := l.executor.Execute(ctx, tr.SessionID, tr.TurnID, "agent", use.Name, use.Input)
			output := res.Output
			if execErr != nil {
				output = fmt.Sprintf("tool execution aborted: %v", execErr)
				res.IsError = true
			}

			// Oversized outputs become artifacts; the model sees a bounded
			// excerpt plus a reference.
			if l.artifacts != nil && len(output) > l.cfg.MaxOutput {
				refRaw, err := l.artifacts.PutRef(ctx, tr.SessionID, []byte(output), "text/plain")
				if err == nil {
					output = fmt.Sprintf("%s\n[full output stored as artifact %s]", output[:l.cfg.MaxOutput], refRaw)
				} else {
					output = output[:l.cfg.MaxOutput] + "\n[output truncated]"
				}
			}

			resultItem, _ := conversation.NewToolResult(tr.SessionID, tr.TurnID, use.CallID, mustJSON(map[string]any{
				"output": output, "is_error": res.IsError,
			}), res.IsError)
			if resultItem != nil {
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, resultItem); err != nil {
					return "", fmt.Errorf("agent: persist tool result: %w", err)
				}
			}
			messages = append(messages,
				assistantToolMessage(use),
				providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
					providers.ToolResultBlock{CallID: use.CallID, Content: output, IsError: res.IsError},
				}},
			)
		}
	}

	if err := l.store.Durable(ctx, tr.SessionID, event.AgentCompleted, map[string]any{
		"turn_id": tr.TurnID, "iterations": iteration,
	}); err != nil {
		return "", err
	}
	return finalText, nil
}

// callProvider opens the stream, forwards text deltas as ephemeral events,
// retries retryable failures and returns the final message.
func (l *Loop) callProvider(ctx context.Context, tr TurnRequest, messages []providers.Message, toolDefs []providers.ToolDef) (providers.Message, *providers.Usage, error) {
	req := providers.Request{
		Model:    tr.Model,
		System:   l.systemPrompt(tr),
		Messages: messages,
		Tools:    toolDefs,
	}
	if tr.MaxTokens > 0 {
		req.MaxTokens = tr.MaxTokens
	}
	var lastErr error
	for attempt := 0; attempt <= l.cfg.RetryAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return providers.Message{}, nil, ctx.Err()
			case <-time.After(l.cfg.RetryBackoff):
			}
		}
		stream, err := l.prov.CreateResponse(ctx, req)
		if err != nil {
			lastErr = err
			if pe, ok := providers.AsError(err); ok && pe.Retryable {
				l.logger.Warn("provider call failed (retrying)", "provider", l.provName, "attempt", attempt+1, "err", err)
				continue
			}
			return providers.Message{}, nil, fmt.Errorf("agent: provider %s: %w", l.provName, err)
		}

		var finalMsg providers.Message
		var usage *providers.Usage
		consumeErr := func() error {
			for {
				ev, err := stream.Next(ctx)
				if err != nil {
					if errors.Is(err, providers.ErrStreamClosed) {
						return nil
					}
					if pe, ok := providers.AsError(err); ok && pe.Retryable {
						return errRetry{pe}
					}
					return err
				}
				switch ev.Kind {
				case providers.EventDelta:
					l.store.Ephemeral(ctx, tr.SessionID, event.MessageDelta, map[string]any{
						"turn_id": tr.TurnID, "delta": ev.Delta,
					})
				case providers.EventMessageComplete:
					if ev.Message != nil {
						finalMsg = *ev.Message
					}
					usage = ev.Usage
				case providers.EventError:
					return ev.Err
				}
			}
		}()
		_ = stream.Close()

		if consumeErr == nil {
			return finalMsg, usage, nil
		}
		if re, ok := consumeErr.(errRetry); ok {
			lastErr = re.err
			continue
		}
		return providers.Message{}, nil, fmt.Errorf("agent: stream: %w", consumeErr)
	}
	return providers.Message{}, nil, fmt.Errorf("agent: provider %s exhausted retries: %w", l.provName, lastErr)
}

type errRetry struct{ err error }

func (e errRetry) Error() string { return e.err.Error() }

func (l *Loop) systemPrompt(tr TurnRequest) string {
	var b strings.Builder
	if tr.SystemPrompt != "" {
		b.WriteString(tr.SystemPrompt)
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "You are sxh, an autonomous coding agent.\nWorkspace root: %s\n", tr.WorkspacePath)
	if l.registry != nil {
		fmt.Fprintf(&b, "Available tools: %s\n", strings.Join(l.registry.Names(), ", "))
	}
	b.WriteString("Stay inside the workspace. Ask for approval before destructive operations.\n")
	return b.String()
}

// HistoryToMessages maps durable conversation items onto provider messages.
// Reasoning and system items are deliberately skipped.
func HistoryToMessages(items []conversation.Item) []providers.Message {
	out := make([]providers.Message, 0, len(items))
	for _, it := range items {
		var content struct {
			Text      string          `json:"text"`
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Output    json.RawMessage `json:"output"`
			IsError   bool            `json:"is_error"`
		}
		if err := it.Decode(&content); err != nil {
			continue
		}
		switch it.Type {
		case conversation.UserMessage:
			out = append(out, providers.Message{Role: providers.RoleUser,
				Blocks: []providers.ContentBlock{providers.TextBlock{Text: content.Text}}})
		case conversation.AssistantMessage:
			out = append(out, providers.Message{Role: providers.RoleAssistant,
				Blocks: []providers.ContentBlock{providers.TextBlock{Text: content.Text}}})
		case conversation.ToolCall:
			out = append(out, providers.Message{Role: providers.RoleAssistant,
				Blocks: []providers.ContentBlock{providers.ToolUseBlock{
					CallID: content.CallID, Name: content.Name, Input: content.Arguments,
				}}})
		case conversation.ToolResult:
			out = append(out, providers.Message{Role: providers.RoleTool,
				Blocks: []providers.ContentBlock{providers.ToolResultBlock{
					CallID: content.CallID, Content: string(content.Output), IsError: content.IsError,
				}}})
		}
	}
	return out
}

// ToolDefs maps the registry onto provider tool definitions.
func ToolDefs(reg *tools.Registry) []providers.ToolDef {
	if reg == nil {
		return nil
	}
	defs := reg.List()
	out := make([]providers.ToolDef, 0, len(defs))
	for _, d := range defs {
		out = append(out, providers.ToolDef{
			Name: d.Name, Description: d.Description, InputSchema: d.InputSchema,
		})
	}
	return out
}

func assistantItem(tr TurnRequest, msg providers.Message) (*conversation.Item, error) {
	if txt := msg.Text(); txt != "" {
		return conversation.NewAssistantMessage(tr.SessionID, tr.TurnID, txt)
	}
	return nil, nil
}

func assistantToolMessage(use providers.ToolUseBlock) providers.Message {
	return providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{use}}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}
