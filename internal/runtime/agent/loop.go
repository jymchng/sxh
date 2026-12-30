package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/agent"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/permissions"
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
	// MaxIterations caps the model calls of one turn; 0 means no limit
	// (the default, as in Claude Code's interactive mode).
	MaxIterations uint64
	// MaxTurns, when set, caps the model calls of one turn as Claude
	// Code's agent maxTurns does: reaching it ends the turn normally
	// (completed, with the last assistant text), after an agent.progress
	// with phase "max_turns".
	MaxTurns uint64
	// Retry is the retry schedule of failed model requests (nil =
	// providers.DefaultRetryPolicy, Claude Code's). A provider with its
	// own policy (providers.RetryPolicyProvider, the fake) keeps it.
	Retry *providers.RetryPolicy
	// RetryAttempts and RetryBackoff, when either is set, give a fixed
	// schedule instead (unit tests; the unset one defaults to 2 retries
	// or 300 ms).
	RetryAttempts int
	RetryBackoff  time.Duration
	MaxOutput     int // truncation of model-visible tool output (bytes)

	// Hooks are optional extension points (nil = none).
	Hooks *Hooks
	// Resolve, when set, selects provider/model/system/effort before
	// every model call (see Resolver). Nil keeps the constructor provider
	// and the TurnRequest values.
	Resolve Resolver
	// Messages, when set, is the session's mapped history kept between
	// turns and previews (PERF-DMN-12): rebuilding the message list maps
	// only the items appended since the last time. Nil maps the whole
	// history every time (the same result).
	Messages *MessageCache
	// CallScope, when set, gives the context of one model call (from
	// the start of its iteration: tool filters, system prompt, notices,
	// BeforeModelCall, the call itself, AfterModelCall) and of one tool
	// call (BeforeToolCall, the execution, AfterToolCall), derived from
	// the turn's context (PERF-DMN-11: the session state hooks read is
	// worked out once per call instead of once per hook).
	CallScope func(ctx context.Context, info TurnInfo) context.Context
	// ModelName names a model for the user ("" when it has no other name
	// than its id); nil: the id.
	ModelName providers.ModelDisplayFunc
	// NoRefusalRetry ends a turn at the first refused response
	// (EnvDisableRefusalRetry).
	NoRefusalRetry bool
}

// DefaultConfig matches the documented daemon defaults.
func DefaultConfig() Config {
	return Config{MaxIterations: 0, MaxOutput: 16 << 10}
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
	// Resume continues a turn whose execution was lost (daemon restart
	// or crash, ARCH-18): the turn's committed items are its progress.
	// Before the next model call, its tool calls still without a result
	// are run again (the caller recorded an "interrupted" result for
	// every call that must not run twice); a turn whose last item is an
	// assistant message without tool calls completes with that text
	// without a model call.
	Resume bool
	// ResumePrompt, on a Resume, is the message the model gets after
	// the turn's progress when the turn had made some (Claude Code's
	// CLAUDE_CODE_RESUME_PROMPT of a respawned background worker): a
	// context item of source ContextSourceResume. A turn that had made
	// none runs its prompt again, as Claude Code resubmits it.
	ResumePrompt string
	// RunLimit, when not 0, is print mode's --max-turns as it was given
	// (1.5 and -1 are taken): a model request whose number in the turn
	// (2 or more) is above it is not made. The calls of the response
	// before ran and their results are recorded, and the turn ends with
	// ErrRunLimit (Claude Code 2.1.358: no request follows the last
	// allowed one; with 1.5 or -1 the first response is the last).
	RunLimit float64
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

// New builds a loop. MaxIterations 0 means no limit; zero retry and
// output settings take the DefaultConfig values.
func New(prov providers.Provider, provName string, registry *tools.Registry, executor *tools.Executor, store Store, arts ArtifactSink, cfg Config, logger *slog.Logger) *Loop {
	if cfg.MaxOutput <= 0 {
		cfg.MaxOutput = DefaultConfig().MaxOutput
	}
	if logger == nil {
		logger = slog.Default()
	}
	if executor != nil && cfg.Hooks != nil && len(cfg.Hooks.ToolEvents) > 0 {
		// Tool-event hooks see every live tool event before it is published.
		hooks, next := cfg.Hooks, executor.Emit
		executor.Emit = func(sessionID, eventType string, payload map[string]any) {
			hooks.toolEvent(sessionID, eventType, payload)
			if next != nil {
				next(sessionID, eventType, payload)
			}
		}
	}
	return &Loop{prov: prov, provName: provName, registry: registry, executor: executor, store: store, artifacts: arts, cfg: cfg, logger: logger}
}

// ErrInterrupted ends a turn the user interrupted: a refused tool call
// in a main conversation (Claude Code's "[Request interrupted by user
// for tool use]"). The turn is cancelled, not failed.
var ErrInterrupted = errors.New("agent: interrupted")

// maxReactiveCompactions is how often one model call is made room for
// after the provider refused it as too long (Claude Code 2.1.346: the
// request, a compaction, the request, a compaction, the request).
const maxReactiveCompactions = 2

// ErrRunLimit ends a turn at TurnRequest.RunLimit. Nothing was
// interrupted: the turn's calls ran, and no record of an interruption
// is made.
var ErrRunLimit = errors.New("agent: run turn limit")

// ErrIterationLimit ends a turn that reached Config.MaxIterations.
var ErrIterationLimit = errors.New("agent: iteration limit")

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
	ctx = withToolSlots(ctx)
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
	started := map[string]any{"turn_id": tr.TurnID, "provider": settings.ProviderName, "model": settings.Model}
	if tr.Resume {
		started["resumed"] = true
	}
	if err := l.store.Durable(ctx, tr.SessionID, event.AgentStarted, started); err != nil {
		return "", err
	}
	messages, announced, err := l.loadView(ctx, tr.SessionID)
	if err != nil {
		return "", err
	}
	if tr.Resume {
		text, done, err := l.resumeTurn(ctx, hooks, tr, settings)
		if err != nil {
			if ctx.Err() != nil {
				return "", err
			}
			return fail(err)
		}
		if done {
			if err := l.store.Durable(ctx, tr.SessionID, event.AgentCompleted, map[string]any{
				"turn_id": tr.TurnID, "iterations": 0, "resumed": true,
			}); err != nil {
				return "", err
			}
			return text, nil
		}
		if messages, announced, err = l.loadView(ctx, tr.SessionID); err != nil {
			return "", err
		}
	}

	finalText := ""
	// lastText is the turn's last non-empty assistant text: the turn's
	// result when its last response has none (Claude Code's subagent
	// result is the last assistant text of the run).
	lastText := ""
	// cuts counts the responses in a row cut at the output limit (Claude
	// Code's maxOutputTokensRecoveryCount, reset once tools ran);
	// lastNudge is the continuation sent after the previous one.
	cuts, lastNudge := 0, ""
	// askedVisible: the turn asked once for a visible answer after a
	// reply of thinking only (NoVisibleOutputText).
	askedVisible := false
	// silent counts the turn's tool steps in a row whose response had no
	// text for the user (silenceNudge).
	silent := 0
	// nudged counts the silence nudges since the last text.
	nudged := 0
	// loweredAt is the iteration whose call was made again with the
	// output limit the provider stated when it refused max_tokens.
	loweredAt := 0
	// reactiveAt is the iteration whose call was made room for after the
	// provider refused it as too long (one reactive compaction a call).
	reactiveAt := 0
	// compactedAt is the iteration that starts again after such a
	// compaction: what is told again is read back from storage.
	compactedAt := 0
	reactiveCount := 0
	refusals := 0    // responses of this turn the safeguards stopped (refusal.go)
	mediaStrips := 0 // media removals of this turn (mediastrip.go)
	for {
		iteration++
		if l.cfg.MaxIterations > 0 && uint64(iteration) > l.cfg.MaxIterations {
			return fail(fmt.Errorf("%w %d reached", ErrIterationLimit, l.cfg.MaxIterations))
		}
		if tr.RunLimit != 0 && iteration > 1 && float64(iteration) > tr.RunLimit {
			iteration--
			return "", ErrRunLimit
		}
		if l.cfg.MaxTurns > 0 && uint64(iteration) > l.cfg.MaxTurns {
			l.store.Ephemeral(ctx, tr.SessionID, event.AgentProgress, map[string]any{
				"phase": "max_turns", "turn_id": tr.TurnID, "max_turns": l.cfg.MaxTurns,
			})
			// Durable: whoever reads the turn's result says that it is
			// partial (Claude Code's turn-limit note, TurnLimitNote).
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, StageTurnLimit, map[string]any{"turns": l.cfg.MaxTurns})
			finalText = lastText
			iteration--
			break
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
		ctx := l.callScope(ctx, info)

		// Offered tools (registry narrowed by the tool filters) and the
		// system prompt.
		asm, err := l.assemble(ctx, info, settings)
		if err != nil {
			return fail(err)
		}
		allowed := asm.allowed

		req := providers.Request{
			Model:           settings.Model,
			System:          asm.system,
			Messages:        append([]providers.Message(nil), messages...),
			Tools:           toProviderDefs(asm.defs),
			MaxTokens:       l.maxTokens(tr, settings, cuts > 0),
			Effort:          settings.Effort,
			Betas:           settings.Betas,
			Speed:           settings.Speed,
			ThinkingDisplay: settings.ThinkingDisplay,
			Interactive:     !settings.Headless,
			AutoMode:        settings.AutoMode,
			Simple:          settings.Bare,
			Subagent:        settings.ChildAgent,
			Cache:           settings.Cache,
		}
		cs := &CallState{TurnInfo: info, Provider: settings.Provider, Request: &req}

		// Hooks that hold the tools (OWN-046, Claude Code's `qka`): what
		// the ended ones said goes before the request, one that stopped
		// the turn ends it, and the call is sent early while some run.
		held := hooks.held(ctx, info)
		for _, said := range held.Said {
			item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(map[string]any{
				"text": said, "source": ContextSourceFollowup,
			}))
			if err != nil {
				continue
			}
			if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, item); err != nil {
				return "", fmt.Errorf("agent: persist held hook context: %w", err)
			}
			messages = appendContinuation(messages, said)
			req.Messages = appendContinuation(req.Messages, said)
		}
		if held.Stop != "" {
			l.store.Ephemeral(ctx, tr.SessionID, event.AgentProgress, map[string]any{
				"phase": "hook_stopped", "turn_id": tr.TurnID, "hook_event": "PostToolUse", "message": held.Stop,
			})
			iteration--
			break
		}
		if held.Running != nil {
			cs.hold = &held
		}

		// Tool-round boundary: every tool result of the previous iteration
		// is stored, nothing of this call was sent yet. Hooks inject
		// (already persisted) input here: steering first, then messages.
		injected, err := hooks.roundBoundary(ctx, cs)
		if err != nil {
			return fail(fmt.Errorf("agent: tool-round boundary: %w", err))
		}
		for _, in := range injected {
			if in.Role == providers.RoleSystem {
				// A system note joins the system message before it (the
				// total tokens reminder after the tool results' notes).
				for _, b := range in.Blocks {
					if tb, ok := b.(providers.TextBlock); ok {
						messages = appendSystemText(messages, tb.Text)
						req.Messages = appendSystemText(req.Messages, tb.Text)
					}
				}
				continue
			}
			messages = append(messages, in)
			req.Messages = append(req.Messages, in)
		}

		if err := hooks.beforeModel(ctx, cs); err != nil {
			return fail(fmt.Errorf("agent: before model call: %w", err))
		}
		if req.Model != settings.Model && tr.MaxTokens <= 0 {
			// A hook moved the call to another model (a family alias
			// stepped down for the session): its own default output
			// limit goes (Claude Code 2.1.353 asks claude-opus-5 for
			// 64000 in the turns after the step down, harness runs
			// step5/first-400 and first-403).
			req.MaxTokens = providers.FallbackMaxTokens(settings.Model, req.Model, req.MaxTokens)
		}
		reloaded := compactedAt == iteration && announced[afterCompactionKey] != ""
		compactedAt = 0
		if cs.ReloadHistory {
			// The durable history changed under the turn (compaction):
			// rebuild the running list from storage. Injected input is
			// persisted by contract, so nothing is lost.
			if messages, announced, err = l.loadView(ctx, tr.SessionID); err != nil {
				return fail(err)
			}
			req.Messages = append([]providers.Message(nil), messages...)
			cs.ReloadHistory = false
			reloaded = announced[afterCompactionKey] != ""
		}
		// What changed about the session since it was last told goes in
		// a mid-conversation system message after the last message.
		notices, err := l.announce(ctx, hooks, tr, info, announced)
		if err != nil {
			return fail(fmt.Errorf("agent: notices: %w", err))
		}
		if reloaded && len(notices) > 0 {
			// Told again after a compaction: the stored notices are read back, which puts the date
			// behind the summary (dateAfterCompaction), as every later
			// request of the session will have it.
			if messages, announced, err = l.loadView(ctx, tr.SessionID); err != nil {
				return fail(err)
			}
			req.Messages = append([]providers.Message(nil), messages...)
		} else {
			for _, notice := range notices {
				messages = appendSystemText(messages, notice)
				req.Messages = appendSystemText(req.Messages, notice)
			}
		}
		if followsToolResults(req.Messages) && ccprompt.ParallelNudge(settings.Model) && !settings.Subagent {
			// Claude Code 2.1.351, claude-fable-5-1 and claude-mythos-5-1:
			// a note after tool results, in this request only (not in
			// messages, so the next request does not have it).
			req.Messages = appendApartNote(req.Messages, ccprompt.ParallelNudgeText)
		}
		if req.SystemBlocks == nil {
			// Claude Code's system blocks (docs/cc-parity/prompt-caching.md):
			// the identity line, the static part, the session's part; a
			// prompt a hook changed is cut after the identity line.
			if providers.JoinSystem(asm.blocks) == req.System {
				req.SystemBlocks = asm.blocks
			} else {
				req.SystemBlocks = providers.IdentityBlocks(req.System)
			}
		}
		req.Messages = withDynamic(req.Messages, asm.dynamic)
		cs.Dynamic = asm.dynamic

		// A model that refused images gets none (Claude Code 2.1.354).
		leftOut := false
		req.Messages, leftOut = providers.LeaveOutImages(req.Messages, req.Model)

		_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageModel), map[string]any{
			"iteration": iteration,
		})
		res, err := l.callProvider(ctx, cs, domain.NewItemID())
		if err != nil && UserInterrupted(ctx) {
			// The user stopped the turn while the model answered.
			l.recordUserStop(ctx, tr, err)
			return "", err
		}
		if errors.Is(err, errHeldResend) {
			// The held hooks added context, blocked or stopped the turn
			// while the reply came: it is dropped and the request is
			// made again with what they said (Claude Code's resend).
			// The usage of a dropped reply that ended is still recorded.
			if res != nil && res.Usage != nil {
				_ = l.store.Durable(ctx, tr.SessionID, event.UsageRecorded, usagePayload(tr, cs, iteration, res, true))
			}
			l.logger.Debug("hook_holds_tools: reply dropped, request sent again", "session", tr.SessionID, "turn", tr.TurnID)
			iteration--
			continue
		}
		if err != nil && loweredAt != iteration {
			// The provider refused max_tokens and stated its limit (Claude
			// Code's api_max_tokens_refusal): the call is made again
			// once with that limit, which later calls keep.
			if limit, ok := lowerMaxTokens(err, settings, req.MaxTokens); ok {
				loweredAt = iteration
				providers.RememberMaxTokens(req.Model, limit)
				req.MaxTokens = limit
				res, err = l.callProvider(ctx, cs, domain.NewItemID())
			}
		}
		if err != nil && ctx.Err() == nil {
			// The API refused a picture or a document: it is taken out
			// of the conversation and the call is made again (Claude
			// Code's media-strip retry, mediastrip.go).
			if mr, refused := providers.ClassifyMediaRefusal(err); refused && mediaStrips < MaxMediaStrips {
				stripped, serr := l.stripRefusedMedia(ctx, cs, tr, mr, mediaStrips == 0, !settings.Headless)
				if serr != nil {
					return fail(serr)
				}
				if stripped {
					mediaStrips++
					if messages, announced, err = l.loadView(ctx, tr.SessionID); err != nil {
						return fail(err)
					}
					iteration--
					continue
				}
			}
		}
		if err != nil {
			// The request is too long for the model: a hook may compact
			// the conversation (Claude Code's reactive compaction), and
			// the call is made again, once.
			if reactiveAt != iteration {
				reactiveCount = 0
			}
			if reactiveCount < maxReactiveCompactions && hooks.promptTooLong(ctx, cs, err) {
				reactiveAt = iteration
				reactiveCount++
				if messages, announced, err = l.loadView(ctx, tr.SessionID); err != nil {
					return fail(err)
				}
				compactedAt = iteration
				iteration--
				continue
			}
			if tl, tooLong := providers.PromptTooLong(err); tooLong {
				// Claude Code 2.1.346 says why the refusal stands.
				switch {
				case cs.TooLongFailure != "":
					err = providers.WithErrorText(err, cs.TooLongFailure)
				case reactiveAt == iteration && reactiveCount > 0:
					err = providers.WithErrorText(err, TooLongAfterCompactionText(tl))
				case cs.TooLongSingleExchange:
					err = providers.WithErrorText(err, TooLongSingleExchangeError(tl, cs.ConversationTokens))
				}
			}
			return fail(err)
		}
		// AfterModelCall hooks run first so they may adjust the response
		// (and its Usage) before anything is recorded. Pricing/ledger
		// code enriches usage.recorded transactionally through an event
		// commit hook (application.EventService.RegisterCommitHook).
		hooks.afterModel(ctx, cs, res)
		if leftOut {
			res.Message.ImagesLeftOutFor = req.Model
		}
		if res.Usage != nil && !res.Usage.IsZero() {
			_ = l.store.Durable(ctx, tr.SessionID, event.UsageRecorded, usagePayload(tr, cs, iteration, res, false))
		}

		text := res.Message.Text()
		uses := l.resolveAliases(res.Message.ToolUses(), allowed)
		cut := res.StopReason == providers.StopMaxTokens
		if cut {
			// The response stopped at the output limit: its tool calls
			// did not run and are not kept (the last one is cut; Claude
			// Code keeps nothing of a call cut at the limit).
			uses = nil
		}
		// tool.started: calls the provider did not announce while streaming
		// (EventToolUseStart) are announced now that the response is
		// complete, before anything about them is persisted or executed.
		for i, use := range uses {
			if res.announced[use.CallID] {
				continue
			}
			l.store.Ephemeral(ctx, tr.SessionID, event.ToolStarted, map[string]any{
				"turn_id": tr.TurnID, "iteration": iteration, "item_id": res.ItemID,
				"call_id": use.CallID, "name": use.Name, "index": i, "attempt": res.Attempts, "streamed": false,
			})
		}
		if text != "" {
			item, err := assistantItem(tr, text, res.Message)
			if err == nil {
				item.ID = res.ItemID
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
					return "", fmt.Errorf("agent: persist assistant message: %w", err)
				}
			}
		}
		if text != "" || len(uses) > 0 {
			m := assistantMessage(text, uses)
			m.Thinking, m.ImagesLeftOutFor = res.Message.Thinking, res.Message.ImagesLeftOutFor
			messages = append(messages, m)
		}
		if text != "" {
			lastText = text
		}

		if res.StopReason == providers.StopRefusal {
			// The model's safeguards stopped the response (refusal.go).
			refusals++
			results, structured, err := l.refusedCalls(ctx, hooks, tr, info, res, uses, allowed)
			if err != nil {
				return "", err
			}
			if refusals > 1 || structured || l.cfg.NoRefusalRetry {
				return fail(fmt.Errorf("agent: %w", providers.NewRefusalError(cs.ProviderName, req.Model, res.Message, providers.RefusalInfo{
					Structured: structured, Replied: refusalReplied(iteration, refusals),
				})))
			}
			if err := l.noteRefusal(ctx, tr, cs.ProviderName, req.Model, res); err != nil {
				return "", err
			}
			if len(results) > 0 {
				messages = append(messages, providers.Message{Role: providers.RoleTool, Blocks: results})
			}
			messages = appendContinuation(messages, RefusalNudgeText)
			continue
		}
		if cut {
			cuts++
			if cuts <= OutputLimitAttempts {
				nudge := outputLimitNudge(res.Message, res.Reasoning, settings.ChildAgent, cuts, lastNudge)
				lastNudge = nudge
				nudge = OutputLimitReminder(nudge)
				item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(map[string]any{
					"text": nudge, "source": ContextSourceOutputLimit,
				}))
				if err != nil {
					return fail(err)
				}
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
					return "", fmt.Errorf("agent: persist output-limit continuation: %w", err)
				}
				l.store.Ephemeral(ctx, tr.SessionID, event.AgentProgress, map[string]any{
					"phase": agent.PhaseOutputLimit, "turn_id": tr.TurnID, "attempt": cuts, "limit": OutputLimitAttempts,
				})
				messages = appendContinuation(messages, nudge)
				continue
			}
			// The continuations are spent: the turn ends with Claude
			// Code's error, which is also its result (the last assistant
			// message of the run).
			msg := OutputLimitError(req.MaxTokens)
			if item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.System, mustJSON(map[string]any{
				"text": msg, "level": "error", "kind": "api_error", "error": "max_output_tokens",
			})); err == nil {
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
					return "", fmt.Errorf("agent: persist output-limit error: %w", err)
				}
			}
			finalText = msg
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageComplete), map[string]any{
				"iteration": iteration,
			})
			break
		}

		if len(uses) == 0 && strings.TrimSpace(text) == "" && !askedVisible && res.StopReason != providers.StopRefusal {
			// A reply with nothing to show, of thinking only (Claude Code
			// 2.1.353, parity probe r3think, D352-16) or of an empty
			// text (2.1.358, live: auto-empty-main and auto-agent-ends,
			// the main conversation and a subagent alike): it is left out
			// and asked again, once in a turn.
			askedVisible = true
			item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(map[string]any{
				"text": NoVisibleOutputText, "source": ContextSourceReminder,
			}))
			if err == nil {
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
					return "", fmt.Errorf("agent: persist reminder: %w", err)
				}
				messages = appendToLastUser(messages, NoVisibleOutputText)
				continue
			}
		}
		if len(uses) == 0 {
			if more := hooks.beforeFinish(ctx, info); more != "" {
				// A hook keeps the turn going (structured output not
				// given yet): its text is the next user message.
				item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(map[string]any{
					"text": more, "source": ContextSourceReminder,
				}))
				if err == nil {
					if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
						return "", fmt.Errorf("agent: persist reminder: %w", err)
					}
					messages = append(messages, providers.Message{Role: providers.RoleUser,
						Blocks: []providers.ContentBlock{providers.TextBlock{Text: more}}})
					continue
				}
			}
			finalText = text
			if finalText == "" {
				finalText = lastText
			}
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageComplete), map[string]any{
				"iteration": iteration,
			})
			break
		}

		// Tools run: the next cut starts a new series (Claude Code resets
		// its recovery count on the next turn of its loop).
		cuts, lastNudge = 0, ""
		// The tool calls of the response are persisted before any of
		// them that takes time runs. A call whose result is there at
		// once (immediateCalls: a tool that does not exist, a leading
		// call that is refused for its input or that does nothing but
		// answer) is persisted with the calls before it, then its
		// result, then the calls after it: Claude Code 2.1.358 writes
		// such a result before the next call of the response, and sends
		// it first in the next request (parity scenario oddorder and
		// oddcli2/chapters-*).
		calls := uses // the response's order
		persisted := 0
		persistCalls := func(n int) error {
			for ; persisted < n && persisted < len(calls); persisted++ {
				msg := res.Message
				if text != "" || persisted > 0 {
					// The response's thinking is stored once, with its
					// first item (thinkingContent).
					msg.Thinking = nil
				}
				use := calls[persisted]
				item, err := toolCallItem(tr, res.ItemID, use, msg, use.Name != "Bash" || l.inputOK(use))
				if err != nil {
					continue
				}
				if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
					return fmt.Errorf("agent: persist tool call: %w", err)
				}
			}
			return nil
		}
		immediate := l.immediateCalls(ctx, hooks, info, calls, allowed)
		if len(immediate) == 0 {
			if err := persistCalls(len(calls)); err != nil {
				return "", err
			}
		}

		results := make([]providers.ContentBlock, 0, len(uses))
		var followups, notes, approvalNotes []string
		// The tools count tokens with the provider and model of this
		// call (Read sizes a large file with count_tokens).
		toolCtx := tools.WithTokenCounter(ctx, tokenCounter(cs.Provider, cs.Request.Model))
		toolCtx = tools.WithReadRoom(toolCtx, hooks.readRoom(ctx, cs))
		toolCtx = tools.WithResponse(toolCtx, &tools.ResponseFlags{Calls: len(uses)})
		toolCtx = tools.WithToolPool(toolCtx, asm.pool)
		var batch []ToolBatchCall
		rejected, deferred, cutForMessage := false, false, false
		refused := false  // the user said No to a call (not: stopped the turn)
		hookStop := ""    // a PostToolUse hook's continue: false
		endsTurn := false // a call ended the run (DataEndsTurn)
		var failsTurn *StructuredOutputError
		// Calls that stand next to each other and are all
		// concurrency-safe (the tool's definition says so, or the tool
		// says so for this input: a Bash call whose command is
		// read-only) run at the same time; their results are
		// recorded in the order they finish, as Claude Code 2.1.351 does
		// (parity harness parallel.stream-json: the stream's tool_result
		// messages and the next request's tool_result blocks come in
		// completion order; the calls stay in the response's order).
		type toolOutcome struct {
			out tools.Result
			err error
		}
		uses = append([]providers.ToolUseBlock(nil), uses...) // reordered below
		if len(immediate) > 0 {
			// The calls answered at once come first, in their order.
			sort.SliceStable(uses, func(a, b int) bool {
				_, ia := immediate[uses[a].CallID]
				_, ib := immediate[uses[b].CallID]
				return ia && !ib
			})
		}
		started := map[int]chan toolOutcome{}
		finished := map[int]chan chan toolOutcome{} // a run's calls as they finish
		startRun := func(from int) {
			to := from
			for to < len(uses) && l.concurrencySafe(allowed, uses[to]) {
				to++
				if waitCall(uses[to-1]) {
					break // the calls after a wait start when it ends (waitcall.go)
				}
			}
			if to-from < 2 {
				return
			}
			done := make(chan chan toolOutcome, to-from)
			for k := from; k < to; k++ {
				ch := make(chan toolOutcome, 1)
				started[k] = ch
				finished[k] = done
				go func(use providers.ToolUseBlock) {
					out, err := l.runTool(toolCtx, hooks, info, use, allowed)
					ch <- toolOutcome{out, err}
					done <- ch
				}(uses[k])
			}
		}
		// nextFinished puts the run's next call to finish at position i.
		nextFinished := func(i int) {
			done := finished[i]
			if done == nil {
				return
			}
			ch := <-done
			for j := i; j < len(uses); j++ {
				if started[j] == ch {
					uses[i], uses[j] = uses[j], uses[i]
					started[i], started[j] = started[j], started[i]
					return
				}
			}
		}
		paused := false // an AskUserQuestion of this response was answered
		for i, use := range uses {
			if persisted < len(calls) {
				through := len(calls)
				if at, ok := immediate[use.CallID]; ok {
					through = at + 1
				}
				if err := persistCalls(through); err != nil {
					return "", err
				}
			}
			if rejected || paused {
				// The calls after a refusal in the same response do not
				// run. Claude Code 2.1.353 (D353-29, live): after the
				// user's "No" they are skipped, and only the user can
				// tell Claude to go on; after the user's stop (Esc) they
				// are refused like the call that was stopped. The calls
				// after an answered AskUserQuestion do not run either
				// (2.1.345): the model decides again with the answer.
				var out tools.Result
				switch {
				case !rejected:
					out = tools.Result{Output: SkippedSiblingText, IsError: true, NotRun: true, Data: map[string]any{DataSkipped: true}}
				case refused:
					out = skippedResult(SkippedAfterRefusalText)
				case UserInterrupted(ctx):
					out = tools.Result{Output: tools.UserRejected, IsError: true, NotRun: true, Data: map[string]any{"interrupted": true}}
				default:
					out = skippedResult(skippedText(ctx)) // the task was stopped
				}
				resultItem, _ := toolResultItem(tr, use.CallID, out.Output, out, nil)
				if resultItem != nil {
					if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, resultItem); err != nil {
						return "", fmt.Errorf("agent: persist tool result: %w", err)
					}
				}
				results = append(results, providers.ToolResultBlock{CallID: use.CallID, Content: out.Output, IsError: true})
				continue
			}
			// A call already started beside others (startRun) is not
			// "before it ran": its outcome is collected below and says
			// that it was cut while running.
			if _, running := started[i]; !running && ctx.Err() != nil {
				if !UserInterrupted(ctx) && !taskStopped(ctx) {
					_ = persistCalls(len(calls)) // a result needs its call
					l.abandonCalls(ctx, tr, uses[i:], "turn cancelled before the tool ran")
					return "", ctx.Err()
				}
				// The user stopped the turn before the call ran: refused,
				// as Claude Code records it. A subagent whose task Claude
				// stopped: skipped (D352-28).
				out := tools.Result{Output: tools.UserRejected, IsError: true, NotRun: true, Data: map[string]any{"interrupted": true}}
				if !UserInterrupted(ctx) {
					out = skippedResult(skippedText(ctx))
				}
				resultItem, _ := toolResultItem(tr, use.CallID, out.Output, out, nil)
				if resultItem != nil {
					if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, resultItem); err != nil {
						return "", fmt.Errorf("agent: persist tool result: %w", err)
					}
				}
				results = append(results, providers.ToolResultBlock{CallID: use.CallID, Content: out.Output, IsError: true})
				rejected = true
				continue
			}
			if _, running := started[i]; !running {
				startRun(i)
			}
			nextFinished(i)
			use = uses[i]
			_ = l.store.Checkpoint(ctx, tr.SessionID, tr.TurnID, string(agent.StageTools), map[string]any{
				"iteration": iteration, "pending_call": use.CallID, "tool": use.Name,
			})
			l.store.Ephemeral(ctx, tr.SessionID, event.AgentProgress, shellProgress(use, map[string]any{
				"phase": agent.PhaseToolCall, "tool": use.Name, "call_id": use.CallID, "turn_id": tr.TurnID,
				"summary": ToolUseSummary(use.Name, use.Input),
			}))
			var out tools.Result
			var err error
			if ch, running := started[i]; running {
				r := <-ch
				out, err = r.out, r.err
			} else {
				out, err = l.runTool(toolCtx, hooks, info, use, allowed)
			}
			if err != nil && (UserInterrupted(ctx) || taskStopped(ctx)) {
				err = nil // recorded as refused (or stopped) below
				out = tools.Result{Output: "tool execution aborted", IsError: true}
			}
			if err != nil {
				_ = persistCalls(len(calls)) // a result needs its call
				l.abandonCalls(ctx, tr, uses[i:], "turn aborted: "+err.Error())
				return fail(fmt.Errorf("agent: before tool call: %w", err))
			}
			if d, _ := out.Data[DataHookDeferred].(string); d != "" && !UserInterrupted(ctx) {
				if !deferred {
					// A PreToolUse hook deferred the call (print mode):
					// the turn ends, once the response's other calls
					// ran, with this call still without a result, to be
					// resumed later (Claude Code's hook_deferred_tool).
					l.store.Ephemeral(keepCtx(ctx), tr.SessionID, event.AgentProgress, map[string]any{
						"phase": "hook_deferred", "turn_id": tr.TurnID, "tool": use.Name, "call_id": use.CallID,
						"message": d + " hook deferred " + use.Name, "reason": "Resume with -p --resume to continue.",
					})
					deferred = true
					continue
				}
				// Another deferred call of the same response: Claude
				// Code 2.1.349 (D349-31) tells Claude to make it again.
				out = tools.Result{Output: DeferredSiblingText, IsError: true, NotRun: true}
			}
			// The call ran (or was denied): its result is recorded even when
			// the turn is being cancelled, e.g. an approval answered "No, and
			// tell sxh what to do differently" denies the call and cancels
			// the turn. A tool_use without a tool_result makes every later
			// turn of the session fail at the provider.
			keep := context.WithoutCancel(ctx)
			if stopped, _ := out.Data[tools.DataUserStopped].(bool); stopped {
				// The user stopped a script at one of its inner calls'
				// prompts: the turn is interrupted as after a refusal.
				rejected, refused = true, true
				if out.Data == nil {
					out.Data = map[string]any{}
				}
				out.Data["interrupted"] = true
			}
			expiredApproval(&out)
			if out.IsError && out.Output == tools.UserRejected {
				// The user's refusal interrupts the turn (Claude Code):
				// clients show the call as interrupted.
				if out.Data == nil {
					out.Data = map[string]any{}
				}
				out.Data["interrupted"] = true
				refused = true
			} else if saysMessageStop(ctx, out) {
				// Its result stands, and the message follows it without
				// "[Request interrupted …]" (Claude Code 2.1.354, live).
				rejected, cutForMessage = true, true
			} else if UserInterrupted(ctx) {
				// The user stopped the turn while the call ran: Claude
				// Code records the refusal, from 2.1.352 with a
				// correction that says the call had started (D352-14),
				// then "[Request interrupted by user for tool use]"
				// (live, captures cc-2.1.351/r3-tui and
				// cc-2.1.353/tool-call-markers). A call that was still
				// waiting (for its approval, for its turn) keeps the
				// refusal alone.
				text := userStoppedRunningText(ctx)
				if out.NotRun {
					text = tools.UserRejected
				}
				out = tools.Result{Output: text, IsError: true, NotRun: out.NotRun, Data: map[string]any{"interrupted": true}}
				rejected = true
			} else if ctx.Err() != nil {
				// The turn was ended while the call ran, by Claude's stop
				// of this subagent, by a message sent now or by the
				// system: the result says who ended it (stopcause.go),
				// and clients show the call as interrupted instead of an
				// error ("context canceled").
				stoppedOutput(ctx, use.Name, &out)
				if taskStopped(ctx) {
					rejected = true
				}
			}
			output, artifact := l.boundOutput(keep, tr.SessionID, out.Output)
			resultItem, _ := toolResultItem(tr, use.CallID, output, out, artifact)
			if resultItem != nil {
				if err := l.store.CommitMessage(keep, tr.SessionID, tr.TurnID, resultItem); err != nil {
					_ = persistCalls(len(calls)) // a result needs its call
					l.abandonCalls(ctx, tr, uses[i+1:], "turn aborted: could not record an earlier result")
					return "", fmt.Errorf("agent: persist tool result: %w", err)
				}
			}
			results = append(results, providers.ToolResultBlock{CallID: use.CallID, Content: output, IsError: out.IsError, Parts: resultParts(out.Parts)})
			batch = append(batch, ToolBatchCall{Name: use.Name, CallID: use.CallID, Input: use.Input, Output: output, IsError: out.IsError})
			rejected = rejected || out.Output == tools.UserRejected
			paused = paused || (pausesTurn(use.Name) && !out.IsError)
			if r, _ := out.Data[DataHookStopped].(string); r != "" && hookStop == "" {
				hookStop = r
			}
			if e, _ := out.Data[DataEndsTurn].(bool); e && !out.IsError {
				endsTurn = true
			}
			if e, _ := out.Data[DataFailsTurn].(*StructuredOutputError); e != nil {
				failsTurn = e
			}
			if n, _ := out.Data[tools.DataApprovalNote].(string); n != "" {
				approvalNotes = append(approvalNotes, n)
			}
			if out.Followup != "" {
				followups = append(followups, out.Followup)
			}
			if out.SystemNote != "" {
				notes = append(notes, out.SystemNote)
			}
		}
		if deferred {
			break
		}
		var batchStop *ToolBatchOutcome
		if !rejected && ctx.Err() == nil && len(batch) > 0 {
			// Claude Code's PostToolBatch point: every call of the
			// response resolved, before the next model request.
			if o := hooks.afterBatch(ctx, info, batch); o.Stop || len(o.Context) > 0 {
				followups = append(followups, o.Context...)
				if o.Stop {
					batchStop = &o
					followups = append(followups, o.Message)
				}
			}
		}
		// The note a person gave with their "Yes" follows the results in
		// the same message, the user's words (Claude Code 2.1.351, live:
		// a text block after the tool_result, shown as their prompt).
		for _, n := range approvalNotes {
			item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(map[string]any{
				"text": n, "source": ContextSourceApprovalNote,
			}))
			if err != nil {
				continue
			}
			if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, item); err != nil {
				return "", fmt.Errorf("agent: persist approval note: %w", err)
			}
			results = append(results, providers.TextBlock{Text: n})
		}
		for _, f := range followups {
			item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(map[string]any{
				"text": f, "source": ContextSourceFollowup,
			}))
			if err != nil {
				continue
			}
			if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, item); err != nil {
				return "", fmt.Errorf("agent: persist tool followup: %w", err)
			}
			results = append(results, providers.TextBlock{Text: f})
		}
		messages = append(messages, providers.Message{Role: providers.RoleTool, Blocks: results})
		// The results' system notes follow them in a mid-conversation
		// system message (Claude Code's attachment after a tool result).
		// Claude Code's silence nudge follows them, after the fifth
		// tool step in a row without a word to the user.
		if strings.TrimSpace(text) == "" {
			silent++
		} else {
			silent, nudged = 0, 0
		}
		if silent >= SilenceNudgeSteps && nudged < SilenceNudgeMost && silenceNudge(settings) {
			silent = 0
			nudged++
			notes = append(notes, SilenceNudgeText)
		}
		for _, n := range notes {
			if err := l.commitSystemNote(context.WithoutCancel(ctx), tr, n); err != nil {
				return "", err
			}
			messages = appendSystemText(messages, n)
		}
		if rejected {
			if cutForMessage {
				return "", ErrInterrupted
			}
			// The user refused a call: Claude Code ends the turn and
			// records the interruption.
			record := map[string]any{"text": tools.InterruptedForToolUse, "source": ContextSourceInterrupt}
			if UserInterrupted(ctx) && !refused && !SentNow(ctx) {
				record[InterruptStopField] = true // the user's stop, not a "No" or a message sent now
			}
			item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(record))
			if err == nil {
				if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, item); err != nil {
					return "", fmt.Errorf("agent: persist interruption: %w", err)
				}
			}
			// The turn ends interrupted, as Claude Code's does.
			return "", ErrInterrupted
		}
		stopEvent := "PostToolBatch"
		if hookStop != "" && batchStop == nil {
			batchStop, stopEvent = &ToolBatchOutcome{Stop: true, Message: hookStop}, "PostToolUse"
		}
		if failsTurn != nil && !endsTurn {
			return fail(failsTurn)
		}
		if endsTurn && batchStop == nil {
			// A call ended the run (SubagentHandback): no further model
			// request.
			break
		}
		if batchStop != nil {
			// A PostToolBatch hook stopped the loop: the turn ends here
			// (Claude Code's hook_stopped; Stop hooks still run).
			l.store.Ephemeral(ctx, tr.SessionID, event.AgentProgress, map[string]any{
				"phase": "hook_stopped", "turn_id": tr.TurnID, "hook_event": stopEvent, "message": batchStop.Message,
			})
			break
		}
	}

	if err := l.store.Durable(ctx, tr.SessionID, event.AgentCompleted, map[string]any{
		"turn_id": tr.TurnID, "iterations": iteration,
	}); err != nil {
		return "", err
	}
	return finalText, nil
}

// usagePayload is the payload of usage.recorded for a response;
// dropped marks the reply of an early request dropped because held
// hooks spoke (OWN-046).
func usagePayload(tr TurnRequest, cs *CallState, iteration int, res *ModelResult, dropped bool) map[string]any {
	payload := map[string]any{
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
	}
	if res.Usage.CacheWrite1hTokens > 0 {
		payload["cache_write_1h_tokens"] = res.Usage.CacheWrite1hTokens
	}
	if dropped {
		payload["dropped"] = true
	} else if n := len(res.Message.ToolUses()); n > 0 && res.StopReason != providers.StopMaxTokens {
		// The tool calls whose items follow (feature usage_tool_calls):
		// a client that writes the response as it streams knows when
		// its last block is out. None for a response cut at the output
		// limit: its calls are not kept.
		payload["tool_calls"] = n
	}
	return payload
}

// runTool authorises (filters + BeforeToolCall hooks) and executes one
// tool call. The error is reserved for hook failures that abort the turn.
func (l *Loop) runTool(ctx context.Context, hooks *Hooks, info TurnInfo, use providers.ToolUseBlock, allowed map[string]tools.Definition) (tools.Result, error) {
	res, _, err := l.runToolChanged(ctx, hooks, info, use, allowed)
	return res, err
}

// runToolChanged is runTool that also reports whether a PreToolUse hook
// changed the call's input (Code Mode's auto mode refuses such code).
func (l *Loop) runToolChanged(ctx context.Context, hooks *Hooks, info TurnInfo, use providers.ToolUseBlock, allowed map[string]tools.Definition) (tools.Result, bool, error) {
	changed := false
	ctx = l.callScope(ctx, info)
	if tools.ParentCall(ctx) == "" {
		// One of the turn's slots for as long as the call runs
		// (toolslots.go); an inner call runs in its script's slot.
		defer takeToolSlot(ctx)()
	}
	def, ok := allowed[use.Name]
	if !ok {
		def, ok = hooks.lateTool(ctx, info, use.Name, use.Input)
	}
	call := &ToolCallInfo{TurnInfo: info, CallID: use.CallID, Name: use.Name, Input: use.Input, Definition: def}
	var res tools.Result
	switch {
	case !ok:
		res = tools.Result{Output: withCaseHint(hooks.unavailableText(ctx, info, use.Name, use.Input), use.Name, allowed, hooks.noCaseHint()), IsError: true, NotRun: true,
			Data: hooks.unavailableData(ctx, info, use.Name, use.Input)}
	default:
		// mods: the call runs beneath the hooks modules' tool.call hooks.
		var err error
		res, err = tools.WrapModsCall(ctx, tools.Call{SessionID: info.SessionID, TurnID: info.TurnID, CallID: use.CallID,
			RequestedBy: "agent", Name: use.Name, Input: call.Input}, func(ctx context.Context, input json.RawMessage) (tools.Result, error) {
			call.Input = input
			pre, err := hooks.beforeTool(ctx, call)
			if err != nil {
				return tools.Result{}, err
			}
			if pre != nil {
				return *pre, nil
			}
			if !jsonEqual(call.Input, use.Input) {
				changed = true
				if f := tools.ResponseFrom(ctx); f != nil {
					f.HookChanged.Store(true)
				}
				ctx = tools.WithHookChanged(ctx)
			}
			// A tool that runs other calls (a REPL script) makes them
			// through this path (nested.go).
			ctx = tools.WithNestedRunner(ctx, l.nestedRunner(hooks, info, use.CallID))
			res, execErr := l.executor.ExecuteCall(tools.WithHookDecision(ctx, call.HookDecision), tools.Call{
				SessionID: info.SessionID, TurnID: info.TurnID, CallID: use.CallID,
				RequestedBy: "agent", Name: use.Name, Input: call.Input,
				MessageID: fmt.Sprintf("%s:%d", info.TurnID, info.Iteration),
				Model:     info.Model,
			})
			if execErr != nil {
				res.Output = fmt.Sprintf("tool execution aborted: %v", execErr)
				res.IsError = true
			}
			return res, nil
		})
		if err != nil {
			return tools.Result{}, changed, err
		}
		if end, _ := res.Data[tools.DataModsEndTurn].(bool); end {
			call.EndTurn = true
		}
	}
	hooks.afterTool(ctx, call, &res)
	// A failed call always has a text, whatever the tool (an MCP tool,
	// a hook's denial, ...): Claude Code's "Command failed with no
	// output". The model, the stored item and the clients read the same
	// text, and no provider is sent an empty error result.
	if res.IsError && strings.TrimSpace(res.Output) == "" && !hasMedia(res.Parts) {
		res.Output = providers.EmptyErrorResultText
	}
	return res, changed, nil
}

// callScope is Config.CallScope (ctx itself when there is none).
func (l *Loop) callScope(ctx context.Context, info TurnInfo) context.Context {
	if l.cfg.CallScope == nil {
		return ctx
	}
	return l.cfg.CallScope(ctx, info)
}

// jsonEqual compares two JSON inputs by value.
func jsonEqual(a, b json.RawMessage) bool {
	if string(a) == string(b) {
		return true
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return string(mustJSON(x)) == string(mustJSON(y))
}

// hasMedia reports whether a result carries an image or a document.
func hasMedia(parts []tools.Part) bool {
	for _, p := range parts {
		if p.Type != tools.PartText {
			return true
		}
	}
	return false
}

// boundOutput keeps model-visible tool output bounded: oversized outputs
// become artifacts and the model sees an excerpt plus a reference. The
// artifact reference (nil when the output was not stored) is returned so
// the tool_result item can carry it for artifact.get.
func (l *Loop) boundOutput(ctx context.Context, sessionID, output string) (string, json.RawMessage) {
	if len(output) <= l.cfg.MaxOutput {
		return output, nil
	}
	cut := l.cfg.MaxOutput
	for cut > 0 && cut > l.cfg.MaxOutput-utf8.UTFMax && !utf8.RuneStart(output[cut]) {
		cut-- // do not cut inside a UTF-8 sequence
	}
	head := output[:cut]
	if l.artifacts != nil {
		if refRaw, err := l.artifacts.PutRef(ctx, sessionID, []byte(output), "text/plain"); err == nil {
			var ref struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(refRaw, &ref)
			return fmt.Sprintf("%s\n[output truncated: %d of %d bytes shown; full output stored as artifact %s]", head, len(head), len(output), ref.ID), refRaw
		}
	}
	return head + "\n[output truncated]", nil
}

// cronRowData is what a client draws the row of a CronCreate or CronList
// call from (docs/protocol/turns.md, tool_result `data`): the new job's
// {id, human_schedule, recurring, durable, next_run_at}, or {jobs}.
func cronRowData(data map[string]any) map[string]any {
	if jobs, ok := data["jobs"]; ok && jobs != nil {
		return map[string]any{"jobs": jobs}
	}
	if _, ok := data["human_schedule"]; !ok {
		return nil
	}
	out := map[string]any{}
	for _, k := range []string{"id", "human_schedule", "recurring", "durable", "next_run_at"} {
		if v, ok := data[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

// toolResultItem builds the durable tool_result item. Content:
// {call_id, output, is_error, exit_code?, truncated?, artifact?,
// interrupted?, ends_with_final_response?, plan_submitted?, edit?, web?, auto_mode?} where
// output is the model-visible text as a JSON string (rows written before
// this shape hold {"output": text, "is_error": bool} there; readers accept
// both, see resultText).
func toolResultItem(tr TurnRequest, callID, output string, res tools.Result, artifact json.RawMessage) (*conversation.Item, error) {
	content := map[string]any{"call_id": callID, "output": output, "is_error": res.IsError}
	if code, ok := ExitCode(res); ok {
		content["exit_code"] = code
	}
	if len(output) != len(res.Output) {
		content["truncated"] = true
		content["full_size"] = len(res.Output)
	}
	if len(artifact) > 0 && json.Valid(artifact) {
		content["artifact"] = artifact
	}
	if v, _ := res.Data["interrupted"].(bool); v {
		content["interrupted"] = true
	}
	if v, _ := res.Data["ends_with_final_response"].(bool); v {
		// A synchronous subagent's Monitor, stopped at its final response
		// (docs/protocol/processes.md; Claude Code's endsWithFinalResponse).
		content["ends_with_final_response"] = true
	}
	if v, _ := res.Data["awaiting_leader_approval"].(bool); v {
		// A teammate's ExitPlanMode sent its plan to the team lead
		// (docs/protocol/agents.md, "Teammate plan approval").
		content["plan_submitted"] = map[string]any{"request_id": res.Data["request_id"], "plan_path": res.Data["plan_path"]}
	}
	if v, _ := res.Data[tools.DataRefused].(string); v != "" && res.IsError {
		// Refused before it ran (docs/protocol/turns.md, `refused`).
		content[tools.DataRefused] = v
	} else if by, _ := res.Data["blocked_by"].(string); by == "hook" && res.IsError {
		content[tools.DataRefused] = tools.RefusedByHook
	}
	if v, _ := res.Data[DataRefusedResponse].(bool); v {
		content[DataRefusedResponse] = true // refusal.go
	}
	if edit, ok := res.Data["edit"]; ok && edit != nil {
		content["edit"] = edit
	}
	if cm, ok := res.Data["code_mode"]; ok && cm != nil {
		// A REPL script's view for clients: its code, error label,
		// cancellation, tools (docs/protocol/code-mode.md).
		content["code_mode"] = cm
	}
	// Read and NotebookEdit describe what they did for clients
	// ("Read 12 lines", "Read image (3KB)", "Updated cell <id>"), Skill
	// how many tools the skill allows.
	// Workflow says which size guideline the run started under, and
	// whether nothing set it ("· medium size (/config)" on its row).
	// search and file_change: what Grep and Glob counted, and what an
	// Edit or Write found (docs/protocol/turns.md).
	// mcp_error_source, structured_content, resource_links, mcp_meta:
	// what an MCP tool's result held beside its blocks (feature
	// tool_result_mcp).
	for _, k := range []string{"read", "notebook", "skill_tools", "skill_command", "size_guideline", "size_default", "search", "file_change",
		"mcp_error_source", "structured_content", "resource_links", "mcp_meta"} {
		if v, ok := res.Data[k]; ok && v != nil {
			content[k] = v
		}
	}
	if d := cronRowData(res.Data); d != nil {
		content["data"] = d
	}
	if len(res.Parts) > 0 {
		content["parts"] = res.Parts
	}
	if by, _ := res.Data[tools.DataAllowedBy].(string); by != "" {
		// Why the policy let the call run without a rule (feature
		// tool_allowed_by): "read_only" for a read-only command.
		content[tools.DataAllowedBy] = by
		if rule, _ := res.Data[tools.DataAllowedRule].(string); rule != "" {
			content[tools.DataAllowedRule] = rule
		}
	}
	if issues, _ := res.Data[tools.DataInputIssues].(string); issues != "" {
		// The validator's issue list of an input the schema refused
		// (feature tool_input_issues).
		content[tools.DataInputIssues] = issues
	}
	if changed, _ := res.Data[tools.DataInputChanged].(bool); changed {
		content[tools.DataInputChanged] = true
	}
	if r, ok := res.Data[tools.DataToolUseResult]; ok && r != nil {
		// The result's fields as an object (feature tool_use_result).
		content[tools.DataToolUseResult] = r
	}
	if am, ok := res.Data[tools.DataAutoMode]; ok && am != nil {
		// The auto mode classifier decided this call: {decision, reason?}
		// (docs/protocol/permissions.md, Auto mode).
		content[tools.DataAutoMode] = am
	}
	if w, ok := res.Data["web"]; ok && w != nil {
		content["web"] = w // WebFetch / WebSearch summary (internal/web)
	}
	for _, k := range shellResultKeys {
		if v, ok := res.Data[k]; ok && v != nil {
			content[k] = v
		}
	}
	// The totals of a finished subagent, for clients that print Claude
	// Code's Agent tool_use_result (docs/protocol/turns.md).
	for _, k := range agentResultKeys {
		if v, ok := res.Data[k]; ok && v != nil {
			content[k] = v
		}
	}
	return conversation.New(tr.SessionID, tr.TurnID, conversation.ToolResult, mustJSON(content))
}

// resultParts maps a tool result's content blocks onto the provider's.
func resultParts(parts []tools.Part) []providers.ResultPart {
	if len(parts) == 0 {
		return nil
	}
	out := make([]providers.ResultPart, len(parts))
	for i, p := range parts {
		out[i] = providers.ResultPart{Type: p.Type, Text: p.Text, MediaType: p.MediaType, Data: p.Data}
	}
	return out
}

// shellResultKeys are the Bash result data a client renders
// (docs/protocol/shell.md, "Client rendering of shell calls"): copied into
// the tool_result item so every client, live or replaying, sees them.
var shellResultKeys = []string{
	"cwd", "cwd_reset", "timed_out", "timeout_ms", "timeout_clamped", "return_code_interpretation",
	"sandboxed", "sandbox_blocked_hosts", "sandbox_note", "output_bytes", "output_file",
	"bashEditDiff", // setting bashEditDiffEnabled (application/bash_edit_diff.go)
}

// agentResultKeys are the Agent result data a client prints (Claude
// Code's totalTokens, totalToolUseCount, totalDurationMs, resolvedModel,
// toolsUsed, modelsUsed and toolStats; the web-fetch agent's web_fetch
// {pages, not_fetched, bytes}): copied into the tool_result item.
var agentResultKeys = []string{
	"total_tokens", "total_tool_use_count", "total_duration_ms", "resolved_model",
	"tools_used", "models_used", "tool_stats", "web_fetch",
}

// ExitCode extracts a process exit code a tool reported in its Data.
func ExitCode(res tools.Result) (int, bool) {
	switch v := res.Data["exit_code"].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	}
	return 0, false
}

// loadMessages rebuilds the provider message list from the durable
// conversation: stored items, then the history views (rewind, compaction),
// then the item mappers.
func (l *Loop) loadMessages(ctx context.Context, sessionID string) ([]providers.Message, error) {
	msgs, _, err := l.loadView(ctx, sessionID)
	return msgs, err
}

// loadView is loadMessages with the state of the last announcement of
// each notice kind in the view (Announced).
func (l *Loop) loadView(ctx context.Context, sessionID string) ([]providers.Message, map[string]string, error) {
	history, err := l.store.History(ctx, sessionID)
	if err != nil {
		return nil, nil, fmt.Errorf("agent: load history: %w", err)
	}
	if history, err = l.cfg.Hooks.viewHistory(ctx, sessionID, history); err != nil {
		return nil, nil, fmt.Errorf("agent: history view: %w", err)
	}
	msgs, announced := l.cfg.Messages.Map(history, l.cfg.Hooks.mappers())
	return msgs, announced, nil
}

// announce asks every Notice what to tell the model, stores each
// announcement as an api_system item and returns their texts joined as
// Claude Code joins the attachments of one system message (a blank
// line apart). announced is updated.
func (l *Loop) announce(ctx context.Context, hooks *Hooks, tr TurnRequest, info TurnInfo, announced map[string]string) ([]string, error) {
	if hooks == nil || len(hooks.Notices) == 0 {
		return nil, nil
	}
	post := announced[afterCompactionKey] != ""
	notices := gateNotices(ctx, hooks, info, post)
	sort.SliceStable(notices, func(i, j int) bool { return noticeRank(notices[i].Order, post) < noticeRank(notices[j].Order, post) })
	var texts []string
	for _, n := range notices {
		if n.Build == nil {
			continue
		}
		text, state, err := n.Build(ctx, info, announced[n.Kind])
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		for _, f := range hooks.NoticeFilters {
			if text = f(ctx, info, n.Kind, text); strings.TrimSpace(text) == "" {
				break
			}
		}
		if strings.TrimSpace(text) == "" {
			announced[n.Kind] = state // left out, still announced
			continue
		}
		item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.APISystem, mustJSON(map[string]any{
			"kind": n.Kind, "text": text, "state": state,
		}))
		if err != nil {
			return nil, err
		}
		if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
			return nil, fmt.Errorf("persist %s notice: %w", n.Kind, err)
		}
		announced[n.Kind] = state
		texts = append(texts, text)
	}
	if len(texts) > 0 {
		delete(announced, afterCompactionKey)
	}
	return texts, nil
}

// gateNotices returns a copy of the notices the NoticeGates let through,
// with the orders they gave.
func gateNotices(ctx context.Context, hooks *Hooks, info TurnInfo, post bool) []Notice {
	notices := append([]Notice(nil), hooks.Notices...)
	for _, g := range hooks.NoticeGates {
		choose := g(ctx, info, post)
		if choose == nil {
			continue
		}
		kept := notices[:0]
		for _, n := range notices {
			order, send := choose(n.Kind, n.Order)
			if !send {
				continue
			}
			n.Order = order
			kept = append(kept, n)
		}
		notices = kept
	}
	return notices
}

// noticeRank places a notice in the system message. After a compaction
// Claude Code 2.1.337 folds its attachments in another order (capture
// 125-after-compaction): the plan file, the invoked skills, the unloaded
// and deferred tools, the agent types, the skills, the MCP instructions,
// then the environment, the model, and the SessionStart hook's context.
func noticeRank(order int, afterCompaction bool) int {
	if afterCompaction {
		switch order {
		case NoticeOrderSkills:
			return NoticeOrderMCPInstructions*10 - 5
		case NoticeOrderEnvironment:
			return NoticeOrderMCPInstructions*10 + 1
		case NoticeOrderModel:
			return NoticeOrderMCPInstructions*10 + 2
		case NoticeOrderOutputStyle:
			return NoticeOrderMCPInstructions*10 + 3
		case NoticeOrderLanguage:
			return NoticeOrderMCPInstructions*10 + 4
		case NoticeOrderHookStart:
			return NoticeOrderNestedMemory*10 + 1
		}
	}
	return order * 10
}

// announcedSinceCompaction is Announced over the announcements made
// after the view's latest compaction: as in Claude Code, everything is
// announced again after a compaction, also when messages from before it
// are kept (their announcements do not count). Without one since, the
// states carry afterCompactionKey.
func announcedSinceCompaction(items []conversation.Item) map[string]string {
	var comp int64 = -1
	for _, it := range items {
		if it.Type == conversation.Compaction && it.Seq > comp {
			comp = it.Seq
		}
	}
	if comp < 0 {
		return Announced(items)
	}
	after := make([]conversation.Item, 0, len(items))
	for _, it := range items {
		if it.Type == conversation.APISystem && it.Seq > comp {
			after = append(after, it)
		}
	}
	out := Announced(after)
	if len(out) == 0 {
		out[afterCompactionKey] = "1"
	}
	return out
}

// afterCompactionKey marks, in the announced states, a view that starts
// with a compaction and has no announcement after it yet.
const afterCompactionKey = "\x00after_compaction"

// SystemNoticeSeparator joins the announcements of one mid-conversation
// system message.
const SystemNoticeSeparator = providers.SystemSeparator

// Announced returns the state of the last api_system item of each kind
// among items.
func Announced(items []conversation.Item) map[string]string {
	out := map[string]string{}
	for _, it := range items {
		if it.Type != conversation.APISystem {
			continue
		}
		var c struct {
			Kind  string `json:"kind"`
			State string `json:"state"`
		}
		if it.Decode(&c) == nil && c.Kind != "" {
			out[c.Kind] = c.State
		}
	}
	return out
}

// tokenCounter counts tokens with prov for model (tools.TokenCounter):
// nil when prov cannot count.
func tokenCounter(prov providers.Provider, model string) tools.TokenCounter {
	if _, ok := prov.(providers.TokenCounter); !ok {
		return nil
	}
	return func(ctx context.Context, text string) (int, bool) {
		return providers.CountTokens(ctx, prov, model, text)
	}
}

// SilenceNudgeText is Claude Code 2.1.341's mid-conversation system
// message after SilenceNudgeSteps tool steps in a row whose responses
// had no text for the user (live; white space is no text).
const SilenceNudgeText = "The user hasn't heard from you in a while. As you continue, keep them updated when there's something to tell — a finding, a change of plan."

// SilenceNudgeSteps is how many silent tool steps in a row bring the
// silence nudge. The count starts again after it, after a response with
// text, and at each turn (a message the user sends while the turn runs
// does not reset it).
const SilenceNudgeSteps = 5

// SilenceNudgeMost is how many nudges follow each other without a text
// for the user; a text and a new turn start over (2.1.354, live,
// zquiet).
const SilenceNudgeMost = 3

// silenceNudge reports whether the turn's model call gets the silence
// nudge: the main conversation (not a subagent or a teammate) of a model
// Claude Code gives it to (ccprompt.SilenceNudge).
func silenceNudge(settings ModelSettings) bool {
	return !settings.ChildAgent && !settings.Teammate && ccprompt.SilenceNudge(settings.Model)
}

// commitSystemNote stores a tool result's system note as an api_system
// item (no notice kind: it is not a state that is announced again).
func (l *Loop) commitSystemNote(ctx context.Context, tr TurnRequest, text string) error {
	item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.APISystem, mustJSON(map[string]any{"text": text}))
	if err != nil {
		return nil
	}
	if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
		return fmt.Errorf("agent: persist tool system note: %w", err)
	}
	return nil
}

// followsToolResults reports whether the request's last message, the
// trailing system message aside, holds tool results.
func followsToolResults(msgs []providers.Message) bool {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == providers.RoleSystem {
			continue
		}
		return msgs[i].Role == providers.RoleTool
	}
	return false
}

// appendApartNote adds a note of this request only to the trailing
// system message (providers.TextBlock.Apart), or appends a system
// message with it. msgs is not modified.
func appendApartNote(msgs []providers.Message, text string) []providers.Message {
	note := providers.TextBlock{Text: text, Apart: true}
	out := append([]providers.Message(nil), msgs...)
	if n := len(out) - 1; n >= 0 && out[n].Role == providers.RoleSystem {
		out[n] = providers.Message{Role: providers.RoleSystem, Blocks: append(append([]providers.ContentBlock(nil), out[n].Blocks...), note)}
		return out
	}
	return append(out, providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{note}})
}

// appendSystemText adds text to a trailing system message, or appends a
// system message (Claude Code folds the attachments that follow one
// message into one system message). msgs is not modified.
func appendSystemText(msgs []providers.Message, text string) []providers.Message {
	if n := len(msgs) - 1; n >= 0 && msgs[n].Role == providers.RoleSystem {
		// One text block per announcement: Text joins them with
		// SystemNoticeSeparator; a model without mid-conversation system
		// messages gets each as its own <system-reminder>
		// (providers.LegacyReminders).
		out := append([]providers.Message(nil), msgs...)
		out[n] = providers.Message{Role: providers.RoleSystem, Blocks: append(append([]providers.ContentBlock(nil), msgs[n].Blocks...),
			providers.TextBlock{Text: text})}
		return out
	}
	return append(append([]providers.Message(nil), msgs...),
		providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}})
}

// assembly is the per-call request material that does not depend on the
// conversation: offered tools and the system prompt.
type assembly struct {
	defs    []tools.Definition
	allowed map[string]tools.Definition
	// pool is the set before the final filters (Code Mode's scripts
	// call these tools: the model is offered REPL alone).
	pool   []tools.Definition
	system string
	parts  []SystemPart
	blocks []providers.SystemBlock
	// sections are the system prompt's pieces /context counts one by
	// one (countSections).
	sections []string
	// dynamic are the text blocks put at the start of the first user
	// message: the user context (Hooks.UserContext), then the text moved
	// out of the system prompt (ModelSettings.ExcludeDynamic).
	dynamic []string
}

// replacesPrompt reports settings whose System stands in place of the
// default prompt. An empty one does too: `--system-prompt ""` leaves
// the identity line alone (Claude Code 2.1.358, live, parity run
// oddcli/sysprompt-empty: one system block, "You are a Claude agent,
// built on Anthropic's Claude Agent SDK.").
func replacesPrompt(settings ModelSettings) bool { return settings.SystemReplace }

func (l *Loop) assemble(ctx context.Context, info TurnInfo, settings ModelSettings) (*assembly, error) {
	hooks := l.cfg.Hooks
	var defs []tools.Definition
	if l.registry != nil {
		defs = l.registry.List()
	}
	defs, pool := hooks.filterToolsPool(ctx, info, defs)
	asm := &assembly{defs: defs, pool: pool, allowed: make(map[string]tools.Definition, len(defs))}
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		asm.allowed[d.Name] = d
		names = append(names, d.Name)
	}
	replace := replacesPrompt(settings)
	var dyn *dynamicCollector
	sctx := ctx
	// A bare prompt has no section to move out.
	bare := settings.Bare && !replace && !settings.Subagent
	moved := settings.ExcludeDynamic && settings.Headless && !replace && !bare
	if moved {
		sctx, dyn = withDynamicCollector(ctx)
	}
	sections, err := hooks.contextSections(sctx, info)
	if err != nil {
		return nil, fmt.Errorf("agent: context builder: %w", err)
	}
	if asm.dynamic, err = hooks.userContext(ctx, info); err != nil {
		return nil, fmt.Errorf("agent: user context: %w", err)
	}
	if dyn != nil {
		// The workspace root is not in the system prompt: it goes in the
		// environment notice (a mid-conversation system message).
		asm.dynamic = append(asm.dynamic, dyn.reminders()...)
	}
	if n := len(asm.dynamic); n > 0 {
		// Claude Code ends its user context with a newline.
		asm.dynamic[n-1] += "\n"
	}
	if settings.Bare && settings.ExcludeDynamic {
		settings.BarePlace = ""
	}
	spec := promptSpec{
		identity: hooks.identity(ctx, info), user: settings.System, replace: replace,
		subagent: settings.Subagent, teammate: settings.Teammate, bare: settings.Bare, place: settings.BarePlace, static: hooks.static(), appendix: settings.SystemAppend,
		main: ccprompt.Main{
			Interactive: !settings.Headless, OutputStyle: settings.OutputStyle,
			SystemTurns: providers.DescribesSystemTurns(ctx, settings.Provider, settings.Model),
			Skills:      slices.Contains(names, "Skill"),
			Model:       settings.Model,
			Legacy:      providers.LegacyClaude(settings.Model, netx.LookupFor(ctx)),
			NoDynamic:   moved,
			Fork:        strings.Contains(asm.allowed["Agent"].Description, `subagent_type: "fork"`),
			// Deferred behind ToolSearch (whether or not it is loaded).
			EndConversation: slices.Contains(names, "ToolSearch") && registered(l.registry, "EndConversation"),
		},
	}
	if settings.Subagent || settings.Headless || settings.Teammate {
		if spec.identity == CodingIdentity && (settings.Headless || !settings.Workflow) {
			spec.identity = ccprompt.IdentityAgent
			if spec.appendix != "" && !settings.Subagent && !settings.Teammate {
				spec.identity = ccprompt.IdentityAgentAppend
			}
		}
	}
	asm.system, asm.parts, asm.blocks = systemPrompt(spec, sections)
	asm.sections = countSections(spec, sections)
	return asm, nil
}

// Preview is the request the loop would send for the session's next model
// call, assembled without calling the model or running the
// AtToolRoundBoundary/BeforeModelCall hooks. Context accounting and side
// queries are built on it.
type Preview struct {
	ProviderName string
	Provider     providers.Provider
	Model        string
	Effort       string
	// System is the full system prompt; SystemParts attributes its pieces
	// ("system" plus the Section kinds). Their texts add up to System.
	System      string
	SystemParts []SystemPart
	// SystemSections are the pieces of the system prompt Claude Code's
	// /context counts one by one (the static part and each section;
	// nil for a bare, replaced or subagent prompt).
	SystemSections []string
	// SystemBlocks and Cache are the system blocks and the prompt cache
	// use of the conversation's requests: a request that forks the
	// conversation (compaction, a side question) sends them to share its
	// cached prefix.
	SystemBlocks []providers.SystemBlock
	Cache        providers.PromptCache
	Tools        []providers.ToolDef
	Messages     []providers.Message
	// UserContext are the user-context blocks among Messages (instruction
	// files and what was moved out of the system prompt), as sent.
	UserContext []string
	// Items is the viewed history the messages were mapped from.
	Items []conversation.Item
}

// Preview assembles the next request of tr's session (see Preview).
func (l *Loop) Preview(ctx context.Context, tr TurnRequest) (*Preview, error) {
	settings, err := l.resolve(ctx, tr)
	if err != nil {
		return nil, err
	}
	info := TurnInfo{
		SessionID: tr.SessionID, TurnID: tr.TurnID, WorkspacePath: tr.WorkspacePath,
		ProviderName: settings.ProviderName, Model: settings.Model,
	}
	asm, err := l.assemble(ctx, info, settings)
	if err != nil {
		return nil, err
	}
	history, err := l.store.History(ctx, tr.SessionID)
	if err != nil {
		return nil, fmt.Errorf("agent: load history: %w", err)
	}
	if history, err = l.cfg.Hooks.viewHistory(ctx, tr.SessionID, history); err != nil {
		return nil, fmt.Errorf("agent: history view: %w", err)
	}
	msgs, _ := l.cfg.Messages.Map(history, l.cfg.Hooks.mappers())
	return &Preview{
		ProviderName: settings.ProviderName, Provider: settings.Provider, Model: settings.Model, Effort: settings.Effort,
		System: asm.system, SystemParts: asm.parts, SystemSections: asm.sections, Tools: toProviderDefs(asm.defs),
		SystemBlocks: asm.blocks, Cache: settings.Cache,
		Messages: withDynamic(msgs, asm.dynamic), Items: history, UserContext: asm.dynamic,
	}, nil
}

// withDynamic puts the user context and the text moved out of the
// system prompt (ModelSettings.ExcludeDynamic) at the start of the first
// user message, one text block each. The message list is copied, never
// changed in place.
func withDynamic(msgs []providers.Message, dynamic []string) []providers.Message {
	if out, ok := afterCompaction(msgs, dynamic); ok {
		return out
	}
	if len(dynamic) == 0 {
		return msgs
	}
	for i, m := range msgs {
		if m.Role != providers.RoleUser {
			continue
		}
		out := append([]providers.Message(nil), msgs...)
		blocks := make([]providers.ContentBlock, 0, len(dynamic)+len(m.Blocks))
		rest := m.Blocks
		// The auto mode rules reminder stays first, before the user
		// context (Claude Code 2.1.353, D353-97); its closing line end
		// is there only when the prompt's text follows it directly.
		for len(rest) > 0 {
			tb, ok := rest[0].(providers.TextBlock)
			if !ok || !leadsContext(tb.Text) {
				break
			}
			blocks, rest = append(blocks, tb), rest[1:]
		}
		if n := len(blocks) - 1; n >= 0 {
			tb := blocks[n].(providers.TextBlock)
			tb.Text = strings.TrimSuffix(tb.Text, "\n")
			blocks[n] = tb
		}
		for _, d := range dynamic {
			blocks = append(blocks, providers.TextBlock{Text: d})
		}
		m.Blocks = append(blocks, rest...)
		out[i] = m
		return out
	}
	return msgs
}

// Texts of a view that starts with a compaction (internal/history:
// SummaryText, FileNote).
const (
	compactionSummaryHead = "This session is being continued from a previous conversation that ran out of context."
	compactionResumes     = "Continue the conversation from where it left off without asking the user any further questions."
	compactionNoteHead    = "<system-reminder>\nNote: the file \""
)

// afterCompaction places the file notes and the user context of a view
// that starts with a compaction summary where Claude Code 2.1.358 has
// them (live, the transcripts and requests of auto-compact-auto and
// auto-compact-kept, nine shapes; knowledge/12-compaction.md):
//
//   - a compaction in the middle of a turn issues the notes, the
//     instructions and the date again itself, ahead of its summary: the
//     notes, the user context, the summary, in one message;
//   - a /compact writes the summary, the messages it kept and the notes;
//     the instructions come with the next prompt. Notes and instructions
//     are attachments, which Claude Code sends ahead of the texts of
//     their user message: so they open the user message that follows the
//     kept messages (the command's record and the prompt after them),
//     and, when nothing was kept or no prompt has come yet, the
//     summary's message, ahead of the summary.
//
// ok is false when msgs does not start with a summary.
func afterCompaction(msgs []providers.Message, dynamic []string) ([]providers.Message, bool) {
	first := -1
	for i, m := range msgs {
		if m.Role == providers.RoleUser {
			first = i
			break
		}
	}
	if first < 0 {
		return nil, false
	}
	var lead, notes, rest []providers.ContentBlock
	summary, notesFirst := "", false
	for _, b := range msgs[first].Blocks {
		tb, isText := b.(providers.TextBlock)
		switch {
		case isText && summary == "" && len(rest) == 0 && len(notes) == 0 && leadsContext(tb.Text):
			lead = append(lead, b)
		case isText && strings.HasPrefix(tb.Text, compactionNoteHead):
			notesFirst = notesFirst || summary == ""
			notes = append(notes, b)
		case isText && summary == "" && strings.HasPrefix(tb.Text, compactionSummaryHead):
			summary = tb.Text
			rest = append(rest, b)
		default:
			rest = append(rest, b)
		}
	}
	if summary == "" || len(notes) == 0 && len(dynamic) == 0 {
		return nil, false
	}
	ctxBlocks := make([]providers.ContentBlock, 0, len(notes)+len(dynamic))
	ctxBlocks = append(ctxBlocks, notes...)
	for _, d := range dynamic {
		ctxBlocks = append(ctxBlocks, providers.TextBlock{Text: d})
	}
	join := func(parts ...[]providers.ContentBlock) []providers.ContentBlock {
		var out []providers.ContentBlock
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	out := append([]providers.Message(nil), msgs...)
	target := first
	if !notesFirst && !strings.Contains(summary, compactionResumes) {
		// A /compact: the user message after the messages it kept.
		kept := false
		for j := first + 1; j < len(msgs); j++ {
			switch msgs[j].Role {
			case providers.RoleAssistant, providers.RoleTool:
				kept = true
				continue
			case providers.RoleUser:
				if kept {
					target = j
				}
			default:
				continue
			}
			break
		}
	}
	if target == first {
		m := msgs[first]
		m.Blocks = join(lead, ctxBlocks, rest)
		out[first] = m
		return out, true
	}
	m := msgs[first]
	m.Blocks = join(lead, rest)
	out[first] = m
	t := msgs[target]
	var tlead []providers.ContentBlock
	trest := t.Blocks
	for len(trest) > 0 {
		tb, ok := trest[0].(providers.TextBlock)
		if !ok || !leadsContext(tb.Text) {
			break
		}
		tlead, trest = append(tlead, tb), trest[1:]
	}
	t.Blocks = join(tlead, ctxBlocks, trest)
	out[target] = t
	return out, true
}

// leadsContext reports a reminder of the prompt that stands before the
// user context: the auto mode rules, the note on an unknown slash
// command (2.1.354, live, xslash) and the user's words copied to a
// subagent (forwarded-words).
func leadsContext(text string) bool {
	return strings.HasPrefix(text, ccprompt.AutoModeRulesOpen) || strings.HasPrefix(text, ccprompt.ForwardedWordsOpen) || strings.HasPrefix(text, "<system-reminder>\n"+ccprompt.UnknownCommandHead)
}

// abandonCalls records error results for persisted tool calls that will
// never run, so the stored history stays well-formed (every tool_use has
// a tool_result) for the next turn. Best effort; runs uncancelled.
func (l *Loop) abandonCalls(ctx context.Context, tr TurnRequest, uses []providers.ToolUseBlock, reason string) {
	bg := context.WithoutCancel(ctx)
	text := "tool call not executed: " + reason
	if ctx.Err() != nil {
		// The turn was ended before these calls ran: Claude Code's
		// marker for who ended it (stopcause.go).
		text = skippedText(ctx)
		if UserInterrupted(ctx) {
			text = tools.UserRejected
		}
	}
	for _, use := range uses {
		item, err := conversation.NewToolResult(tr.SessionID, tr.TurnID, use.CallID, mustJSON(map[string]any{
			"output": text, "is_error": true,
		}), true)
		if err != nil {
			continue
		}
		if err := l.store.CommitMessage(bg, tr.SessionID, tr.TurnID, item); err != nil {
			l.logger.Warn("agent: record abandoned tool call", "call_id", use.CallID, "err", err)
		}
	}
}

// stoppedReply is the failure of a model call cancelled while the model
// wrote: text is what it had written.
type stoppedReply struct {
	itemID string // the item the text streamed as
	text   string
	err    error
}

func (e *stoppedReply) Error() string { return e.err.Error() }
func (e *stoppedReply) Unwrap() error { return e.err }

// recordUserStop records a model call the user stopped, as Claude Code
// 2.1.351 does (live, captures cc-2.1.351/r3-tui): the text the model had
// written stays as its message, then the user message "[Request
// interrupted by user]" follows, which the next prompt joins. A turn
// whose prompt got nothing is taken out of the conversation by the
// daemon when the client puts the prompt back (cancel_restore.go), the
// record with it.
func (l *Loop) recordUserStop(ctx context.Context, tr TurnRequest, err error) {
	keep := context.WithoutCancel(ctx)
	var sr *stoppedReply
	if errors.As(err, &sr) && strings.TrimSpace(sr.text) != "" {
		msg := providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: sr.text}}}
		if item, ierr := assistantItem(tr, sr.text, msg); ierr == nil {
			item.ID = sr.itemID
			if cerr := l.store.CommitMessage(keep, tr.SessionID, tr.TurnID, item); cerr != nil {
				l.logger.Warn("agent: record the stopped reply", "session", tr.SessionID, "err", cerr)
			}
		}
	}
	record := map[string]any{"text": tools.InterruptedByUser, "source": ContextSourceInterrupt}
	if !SentNow(ctx) {
		// The user's stop; a cut to deliver a message sent now is
		// followed by no stop reminder (Claude Code 2.1.353, live p7n).
		record[InterruptStopField] = true
	}
	item, ierr := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(record))
	if ierr == nil {
		if cerr := l.store.CommitMessage(keep, tr.SessionID, tr.TurnID, item); cerr != nil {
			l.logger.Warn("agent: record the interruption", "session", tr.SessionID, "err", cerr)
		}
	}
}

// callProvider opens the stream, forwards text and reasoning deltas as
// ephemeral events correlated by itemID, retries retryable failures and
// returns the completed response.
func (l *Loop) callProvider(ctx context.Context, cs *CallState, itemID string) (*ModelResult, error) {
	prov, name := cs.Provider, cs.ProviderName
	policy := l.retryPolicy(prov)
	var lastErr error
	// The tries of this call share a retry group (the Anthropic
	// adapter's anthropic-retry-group-id header, when it is on).
	ctx = providers.WithRetryGroup(ctx)
	// A failed apiKeyHelper is told to the session's clients
	// (provider.key_helper_failed): Claude Code prints "apiKeyHelper
	// failed: …" and goes on with the environment's key.
	ctx = providers.WithKeyHelperFailure(ctx, func(msg string) {
		l.store.Ephemeral(context.WithoutCancel(ctx), cs.SessionID, event.KeyHelperFailed,
			map[string]any{"turn_id": cs.TurnID, "iteration": cs.Iteration, "message": msg})
	})
	// The model a failure names (Claude Code's 404 message), and the
	// overloaded answers so far: an Opus, Fable or Mythos model without
	// a fallback gives up after Repeated529Limit of them, as Claude
	// Code's does ("Repeated 529 Overloaded errors").
	model := ""
	if cs.Request != nil {
		model = cs.Request.Model
	}
	// A step down (WithFallback.StepDown) is no fallback for overloads:
	// Claude Code 2.1.353 gives up on claude-opus-5-5 after three 529s
	// whether or not its alias could step down (probe ms2/http529).
	fw, hasFallback := prov.(*providers.WithFallback)
	hasFallback = hasFallback && !fw.StepDown
	overloads := 0
	// Claude Code 2.1.353's non-streaming fallback
	// (providers.Error.NonStreamingFallback): a stream that fails after
	// it was accepted is sent again at once without streaming; an
	// overloaded stream only after its third overload in a row
	// (streamOverloads). The request without streaming is sent at most
	// twice (nonStreamLeft: one retry), then its failure is the call's.
	nonStream, skipWait := false, false
	streamOverloads, nonStreamLeft := 0, 0
	hold := newHoldGate(cs.hold)
	giveUp := func(err error) bool {
		if pe, ok := providers.AsError(err); ok && pe.Model == "" {
			pe.Model = model
		}
		if hasFallback || !providers.IsOverloaded529(err) {
			return false
		}
		overloads++
		return overloads >= providers.Repeated529Limit && providers.GivesUpOnRepeated529(model)
	}
	for attempt := 0; attempt <= policy.MaxRetries || nonStreamLeft > 0; attempt++ {
		if nonStream {
			nonStreamLeft--
		}
		if attempt > 0 && skipWait {
			skipWait = false
		} else if attempt > 0 {
			n := attempt
			if nonStream {
				n = 1 // its one retry waits as a first retry does
			}
			delay, ok := policy.Delay(n, lastErr)
			if !ok {
				return nil, fmt.Errorf("agent: provider %s asked to wait longer than %s before retrying: %w", name, policy.MaxRetryAfter, lastErr)
			}
			retrying := map[string]any{
				"turn_id": cs.TurnID, "iteration": cs.Iteration, "attempt": attempt + 1,
				"max_attempts": policy.MaxRetries + 1, "delay_ms": delay.Milliseconds(),
			}
			if nonStream {
				// The one retry of the request without streaming (Claude
				// Code 2.1.353: api_retry attempt 1, max_retries 1).
				retrying["attempt"], retrying["max_attempts"] = 2, 2
			}
			if pe, ok := providers.AsError(lastErr); ok {
				retrying["kind"], retrying["error"] = string(pe.Kind), pe.Msg
				if pe.StatusCode != 0 {
					retrying["status"] = pe.StatusCode
				}
			} else if lastErr != nil {
				retrying["kind"], retrying["error"] = string(providers.ErrUnknown), lastErr.Error()
			}
			l.store.Ephemeral(ctx, cs.SessionID, event.ProviderRetrying, retrying)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		start := time.Now()
		sctx, cancelStream := context.WithCancel(ctx)
		call := *cs.Request
		call.NonStreaming = nonStream
		// fellBack: the fallback model had taken over before this
		// attempt.
		fellBack := hasFallback && fw.State.Active()
		stream, err := prov.CreateResponse(sctx, call)
		if err != nil {
			cancelStream()
			if hold.waiting() {
				// Claude Code waits for the hooks before it reports a
				// failed early request, and sends it again when they
				// spoke.
				if hold.wait(ctx) {
					return nil, errHeldResend
				}
			}
			lastErr = err
			if nonStream && hasFallback && fw.SwitchNow(err) {
				// With a fallback model, an overloaded or server error of
				// the request without streaming moves the call to it at
				// once, streaming (Claude Code 2.1.353, probe
				// ms3/fb-api).
				nonStream, nonStreamLeft, skipWait = false, 0, true
				continue
			}
			if nonStream {
				// The request without streaming failed: retried once if
				// the failure may pass, else it is the call's.
				if pe, ok := providers.AsError(err); ok && pe.Retryable && nonStreamLeft > 0 {
					l.logger.Warn("provider call without streaming failed (retrying)", "provider", name, "err", err)
					continue
				}
				if pe, ok := providers.AsError(err); ok && pe.Model == "" {
					pe.Model = model
				}
				return nil, fmt.Errorf("agent: provider %s: %w", name, err)
			}
			if giveUp(err) {
				return nil, fmt.Errorf("agent: provider %s: %w", name, &providers.Repeated529Error{Err: err})
			}
			if pe, ok := providers.AsError(err); ok && pe.Retryable {
				l.logger.Warn("provider call failed (retrying)", "provider", name, "attempt", attempt+1, "err", err)
				continue
			}
			return nil, fmt.Errorf("agent: provider %s: %w", name, err)
		}

		res := &ModelResult{ItemID: itemID, Attempts: attempt + 1}
		var reasoning, written strings.Builder
		textIdx, thinkIdx, toolIdx := 0, 0, 0
		base := func(kind, delta string, index int) map[string]any {
			return map[string]any{
				"turn_id": cs.TurnID, "iteration": cs.Iteration, "item_id": itemID,
				"kind": kind, "index": index, "attempt": attempt + 1, "delta": delta,
			}
		}
		// usage.estimated: the output streamed so far, as characters / 4,
		// at most every estimateEvery (and once more when the stream ends
		// without a usage report).
		streamed, reported, lastEstimate := 0, 0, time.Time{}
		estimate := func(force bool) {
			tokens := (streamed + 3) / 4
			if tokens == reported || (!force && time.Since(lastEstimate) < estimateEvery) {
				return
			}
			reported, lastEstimate = tokens, time.Now()
			est := map[string]any{
				"turn_id": cs.TurnID, "iteration": cs.Iteration, "item_id": itemID,
				"attempt": attempt + 1, "output_tokens": tokens, "approximate": true,
			}
			hold.publish(func() { l.store.Ephemeral(ctx, cs.SessionID, event.UsageEstimated, est) })
		}
		next := hold.pump(sctx, stream)
		responding := false
		consumeErr := func() error {
			for {
				ev, err := next(ctx)
				if errors.Is(err, errHeldResend) {
					return err
				}
				if err != nil {
					if errors.Is(err, providers.ErrStreamClosed) {
						return nil
					}
					return retryable(err)
				}
				if !responding && ev.Kind != providers.EventError {
					responding = true
					for _, f := range l.cfg.Hooks.respondingHooks() {
						f(ctx, cs)
					}
				}
				switch ev.Kind {
				case providers.EventDelta:
					d := base("text", ev.Delta, textIdx)
					hold.publishDelta(event.MessageDelta, d, func() { l.store.Ephemeral(ctx, cs.SessionID, event.MessageDelta, d) })
					written.WriteString(ev.Delta)
					textIdx++
					streamed += utf8.RuneCountInString(ev.Delta)
					estimate(false)
				case providers.EventReasoningDelta:
					reasoning.WriteString(ev.Delta)
					d := base("thinking", ev.Delta, thinkIdx)
					hold.publishDelta(event.AgentThinking, d, func() { l.store.Ephemeral(ctx, cs.SessionID, event.AgentThinking, d) })
					thinkIdx++
					streamed += utf8.RuneCountInString(ev.Delta)
					estimate(false)
				case providers.EventToolUseStart:
					if ev.CallID == "" || res.announced[ev.CallID] {
						continue
					}
					if res.announced == nil {
						res.announced = map[string]bool{}
					}
					res.announced[ev.CallID] = true
					started := map[string]any{
						"turn_id": cs.TurnID, "iteration": cs.Iteration, "item_id": itemID,
						"call_id": ev.CallID, "name": l.aliasTarget(ev.ToolName), "index": toolIdx, "attempt": attempt + 1, "streamed": true,
					}
					hold.publish(func() { l.store.Ephemeral(ctx, cs.SessionID, event.ToolStarted, started) })
					toolIdx++
				case providers.EventMessageStart:
					// message.started (feature message_started): the
					// response's id and first usage, which Claude Code's
					// stream-json message_start carries.
					started := map[string]any{
						"turn_id": cs.TurnID, "iteration": cs.Iteration, "item_id": itemID, "attempt": attempt + 1,
					}
					if ev.Message != nil && ev.Message.ID != "" {
						started["message_id"] = ev.Message.ID
					}
					if u := ev.Usage; u != nil {
						started["usage"] = map[string]int64{"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
							"cache_read_input_tokens": u.CacheReadTokens, "cache_creation_input_tokens": u.CacheWriteTokens}
					}
					hold.publish(func() { l.store.Ephemeral(ctx, cs.SessionID, event.MessageStarted, started) })
				case providers.EventMessageComplete:
					if ev.Message != nil {
						res.Message = *ev.Message
						// Tool-call input is output too; providers
						// report it with the complete message.
						for _, blk := range ev.Message.Blocks {
							if use, ok := blk.(providers.ToolUseBlock); ok {
								streamed += utf8.RuneCount(use.Input)
							}
						}
					}
					res.Usage = ev.Usage
					estimate(true)
				case providers.EventError:
					if hold.waiting() && hold.wait(ctx) {
						return errHeldResend
					}
					return retryable(ev.Err)
				}
			}
		}()
		if consumeErr == nil && hold.waiting() && hold.wait(ctx) {
			// The reply came before the held hooks ended, and they
			// spoke: it is dropped.
			consumeErr = errHeldResend
		}
		cancelStream()
		hold.stop()
		_ = stream.Close()

		if errors.Is(consumeErr, errHeldResend) {
			// What a complete dropped reply used is still recorded (Claude
			// Code counts it when the response ends).
			if res.Usage != nil && res.Usage.IsZero() {
				res.Usage = nil
			}
			res.Duration = time.Since(start)
			res.StopReason = res.Message.StopReason
			return res, errHeldResend
		}
		if consumeErr == nil {
			res.Duration = time.Since(start)
			res.Reasoning = reasoning.String()
			res.StopReason = res.Message.StopReason
			return res, nil
		}
		failed := consumeErr
		if re, ok := consumeErr.(errRetry); ok {
			failed = re.err
		}
		if pe, ok := providers.AsError(failed); ok && pe.NonStreamingFallback && !nonStream && ctx.Err() == nil {
			// The stream failed after it was accepted: Claude Code
			// 2.1.353 sends the request again without streaming at once
			// (no api_retry line), an overloaded stream after its third
			// overload in a row (probes ms/api-once, ms/ovl-always).
			overloaded := pe.Kind == providers.ErrOverloaded
			if overloaded {
				streamOverloads++
			}
			if hasFallback && !fellBack && fw.State.Active() {
				// This failure moved the call to the fallback model: it
				// goes there at once, streaming (Claude Code 2.1.353,
				// probe ms3/fb-ovl: the third overload, then the
				// fallback's stream).
				lastErr, skipWait = pe, true
				continue
			}
			if !overloaded || streamOverloads >= providers.Repeated529Limit {
				l.logger.Warn("provider stream failed (sending again without streaming)", "provider", name, "attempt", attempt+1, "err", pe)
				lastErr, nonStream, skipWait, nonStreamLeft = pe, true, true, 2
				continue
			}
		}
		if re, ok := consumeErr.(errRetry); ok && ctx.Err() == nil {
			lastErr = re.err
			if giveUp(re.err) {
				return nil, fmt.Errorf("agent: stream: %w", &providers.Repeated529Error{Err: re.err})
			}
			l.logger.Warn("provider stream failed (retrying)", "provider", name, "attempt", attempt+1, "err", re.err)
			continue
		} else if ok {
			consumeErr = re.err
		}
		giveUp(consumeErr) // names the model in the failure
		if ctx.Err() != nil && written.Len() > 0 {
			// Stopped while the model wrote: what it wrote is kept.
			return nil, &stoppedReply{itemID: itemID, text: written.String(), err: fmt.Errorf("agent: stream: %w", consumeErr)}
		}
		return nil, fmt.Errorf("agent: stream: %w", consumeErr)
	}
	return nil, fmt.Errorf("agent: provider %s exhausted retries: %w", name, lastErr)
}

// retryPolicy is the schedule of the provider's retries: the fixed one
// of RetryAttempts/RetryBackoff when set, else the provider's own, else
// Config.Retry, else Claude Code's default.
func (l *Loop) retryPolicy(prov providers.Provider) providers.RetryPolicy {
	if n, d := l.cfg.RetryAttempts, l.cfg.RetryBackoff; n > 0 || d > 0 {
		if n <= 0 {
			n = 2
		}
		if d <= 0 {
			d = 300 * time.Millisecond
		}
		return providers.FixedRetryPolicy(n, d)
	}
	if p, ok := providers.PolicyOf(prov); ok {
		return p
	}
	if l.cfg.Retry != nil {
		return *l.cfg.Retry
	}
	return providers.DefaultRetryPolicy()
}

// estimateEvery is the least time between two usage.estimated events of
// one model call.
const estimateEvery = 250 * time.Millisecond

type errRetry struct{ err error }

func (e errRetry) Error() string { return e.err.Error() }

// retryable wraps retryable provider errors so callProvider retries them.
func retryable(err error) error {
	if pe, ok := providers.AsError(err); ok && pe.Retryable {
		return errRetry{pe}
	}
	return err
}

// CodingIdentity is the identity line of an interactive main
// conversation (ccprompt.IdentityInteractive); an Identity hook may
// replace it.
const CodingIdentity = ccprompt.IdentityInteractive

// promptSpec is what decides the system prompt of a call besides the
// context sections.
type promptSpec struct {
	identity string
	user     string // settings.System
	replace  bool
	subagent bool
	// teammate: an agent team's member. Claude Code 2.1.351 joins the
	// parts of its default prompt (the static part and each session
	// section) with one newline where the main conversation has a blank
	// line (parity harness teams.tui mate#1).
	teammate bool
	bare     bool   // settings.Bare
	place    string // settings.BarePlace
	main     ccprompt.Main
	static   []string // Hooks.Static paragraphs
	appendix string   // settings.SystemAppend
}

// systemPrompt assembles the system prompt as Claude Code 2.1.337 does
// (ccprompt): the identity line; for a main conversation the static
// part, then the session's sections (memory among them) and the other
// context sections; for a subagent its definition's prompt and Claude
// Code's subagent notes. It also returns the prompt split into
// attributed parts whose texts concatenate to the prompt, and the
// system blocks.
//
// With replace the user text stands in place of the whole default
// prompt (Claude Code's --system-prompt, or the main thread's agent):
// the identity line, the text and what --append-system-prompt adds.
// Claude Code 2.1.354 sends no "# Memory" section then (live, zsys);
// an agent's own memory and the other context sections follow the text.
func systemPrompt(spec promptSpec, sections []SystemPart) (string, []SystemPart, []providers.SystemBlock) {
	if spec.bare && !spec.replace && !spec.subagent {
		// Claude Code's bare prompt (2.1.337 tUs, kind "bare"): the
		// identity line and the place, nothing of the default prompt.
		return identityPrompt(spec.identity, []SystemPart{
			{Kind: "system", Text: spec.place}, {Kind: "system", Text: spec.user}, {Kind: "system", Text: spec.appendix}})
	}
	if spec.replace {
		texts := []SystemPart{{Kind: "system", Text: spec.user}}
		for _, s := range sections {
			if s.Kind == "memory" && !strings.HasPrefix(s.Text, "# Persistent Agent Memory") {
				continue
			}
			texts = append(texts, s)
		}
		return identityPrompt(spec.identity, append(texts, SystemPart{Kind: "system", Text: spec.appendix}))
	}
	if spec.appendix != "" {
		sections = append(sections[:len(sections):len(sections)], SystemPart{Kind: "system", Text: spec.appendix})
	}
	if spec.subagent {
		// Claude Code's subagent prompt: the identity line, then the
		// agent's own prompt, its memory and the notes, one block.
		user := strings.TrimSpace(spec.user)
		var memText string
		for _, s := range sections {
			if s.Kind == "memory" && strings.TrimSpace(s.Text) != "" {
				memText += "\n\n" + strings.TrimRight(s.Text, "\n")
			}
		}
		system := spec.identity + "\n" + ccprompt.Subagent(user+memText)
		parts := []SystemPart{{Kind: "system", Text: system}}
		if memText != "" {
			head := spec.identity + "\n" + user
			parts = []SystemPart{{Kind: "system", Text: head}, {Kind: "memory", Text: memText}, {Kind: "system", Text: strings.TrimPrefix(system, head+memText)}}
		}
		for _, s := range sections {
			if s.Kind == "memory" {
				continue
			}
			text := "\n\n" + strings.TrimRight(s.Text, "\n")
			system += text
			parts = addPart(parts, s.Kind, text)
		}
		return system, parts, providers.SubagentBlocks(spec.identity, strings.TrimPrefix(system, spec.identity+"\n"))
	}
	var memory []SystemPart
	var rest []SystemPart
	for _, s := range sections {
		if s.Kind == "memory" {
			memory = append(memory, s)
		} else {
			rest = append(rest, s)
		}
	}
	m := spec.main
	var mem strings.Builder
	for _, s := range memory {
		if mem.Len() > 0 {
			mem.WriteString("\n\n")
		}
		mem.WriteString(strings.TrimRight(s.Text, "\n"))
	}
	m.Memory = mem.String()
	static := ccprompt.Static(m)
	head := spec.identity + "\n" + static
	parts := []SystemPart{{Kind: "system", Text: head}}
	// The session's part, attributed: the memory section to "memory".
	sep := "\n\n"
	if spec.teammate {
		sep = "\n"
	}
	var dyn strings.Builder
	for i, sec := range ccprompt.Sections(m) {
		text := sec
		if i > 0 {
			text = sep + sec
		}
		dyn.WriteString(text)
		kind := "system"
		if m.Memory != "" && strings.TrimRight(sec, "\n") == m.Memory {
			kind = "memory"
		}
		if i == 0 {
			text = sep + text // parts it from the static part
		}
		parts = addPart(parts, kind, text)
	}
	extra := append([]string(nil), spec.static...)
	if spec.user != "" {
		extra = append(extra, spec.user)
	}
	for _, e := range extra {
		text := "\n\n" + strings.TrimRight(e, "\n")
		dyn.WriteString(text)
		parts = addPart(parts, "system", text)
	}
	for _, s := range rest {
		text := "\n\n" + strings.TrimRight(s.Text, "\n")
		dyn.WriteString(text)
		parts = addPart(parts, s.Kind, text)
	}
	system := head + sep + dyn.String()
	if spec.teammate {
		// One text after the identity line: no static part of its own.
		return system, parts, providers.IdentityBlocks(system)
	}
	return system, parts, providers.ConversationBlocks(spec.identity, static, dyn.String())
}

// identityPrompt is a prompt without Claude Code's static part: the
// identity line in a block of its own and texts, a blank line between
// them, in a second one (no newline at its start). Empty texts are left
// out.
func identityPrompt(identity string, texts []SystemPart) (string, []SystemPart, []providers.SystemBlock) {
	parts := []SystemPart{{Kind: "system", Text: identity}}
	rest := ""
	for _, t := range texts {
		if strings.TrimSpace(t.Text) == "" {
			continue
		}
		text, sep := strings.TrimRight(t.Text, "\n"), "\n\n"
		if rest == "" {
			sep = ""
		}
		rest += sep + text
		if rest == text {
			sep = "\n"
		}
		parts = addPart(parts, t.Kind, sep+text)
	}
	if rest == "" {
		return identity, parts, providers.IdentityBlocks(identity)
	}
	if identity == "" {
		return rest, []SystemPart{{Kind: "system", Text: rest}}, providers.IdentityBlocks(rest)
	}
	return identity + "\n" + rest, parts, providers.SubagentBlocks(identity, rest)
}

// addPart appends text to the last part when it has the same kind.
func addPart(parts []SystemPart, kind, text string) []SystemPart {
	if last := len(parts) - 1; last >= 0 && parts[last].Kind == kind {
		parts[last].Text += text
		return parts
	}
	return append(parts, SystemPart{Kind: kind, Text: text})
}

// assistantMessage is the canonical provider form of one response: text
// first, then every tool use (HistoryToMessages produces the same).
func assistantMessage(text string, uses []providers.ToolUseBlock) providers.Message {
	msg := providers.Message{Role: providers.RoleAssistant}
	if text != "" {
		msg.Blocks = append(msg.Blocks, providers.TextBlock{Text: text})
	}
	for _, u := range uses {
		msg.Blocks = append(msg.Blocks, asCalled(u))
	}
	return msg
}

// asCalled is a tool use as the model made it: by the older name it
// used, with the input it gave (Claude Code 2.1.358 sends KillShell
// back as KillShell; live, parity run oddtools).
func asCalled(u providers.ToolUseBlock) providers.ToolUseBlock {
	if u.CalledAs == "" {
		return u
	}
	out := providers.ToolUseBlock{CallID: u.CallID, Name: u.CalledAs, Input: u.Input}
	if len(u.CalledInput) > 0 {
		out.Input = u.CalledInput
	}
	return out
}

// immediateCalls are the calls of a response whose result is there at
// once, by call id, with their place in the response. Claude Code
// 2.1.358 starts a call when its block has arrived, while the rest of
// the response still comes in, and writes a result that is ready before
// the next call (the stream's lines and the next request alike; live,
// parity scenario oddorder, 21 responses of two and three calls):
//
//   - a call of a tool that does not exist is answered where it stands,
//     unless a call that is not concurrency-safe runs before it (its
//     result then keeps its place);
//   - at the start of the response, a call refused for its input, or of
//     a tool that only answers (tools.Definition.Instant: MarkChapter),
//     is answered before the next call. After the first call that takes
//     time such calls wait their turn.
//
// The calls that take time (Read, Bash, Write, …) end in an order that
// depends on the machine there too; sxh runs them once the whole
// response has arrived.
func (l *Loop) immediateCalls(ctx context.Context, hooks *Hooks, info TurnInfo, uses []providers.ToolUseBlock, allowed map[string]tools.Definition) map[string]int {
	if len(uses) < 2 {
		return nil
	}
	var out map[string]int
	leading, blocked := true, false
	for i, use := range uses {
		def, ok := allowed[use.Name]
		if !ok {
			def, ok = hooks.lateTool(ctx, info, use.Name, use.Input)
		}
		switch {
		case !ok && !blocked:
		case ok && leading && (def.Instant || !strings.HasPrefix(use.Name, "mcp__") && tools.CheckInput(use.Name, def.InputSchema, use.Input) != ""):
		default:
			if ok && leading && !l.concurrencySafe(allowed, use) {
				blocked = true // it runs alone: what follows waits for it
			}
			if ok {
				leading = false
			}
			continue
		}
		if out == nil {
			out = map[string]int{}
		}
		out[use.CallID] = i
	}
	return out
}

// concurrencySafe reports whether a call may run beside the
// concurrency-safe calls next to it in the same response.
func (l *Loop) concurrencySafe(allowed map[string]tools.Definition, use providers.ToolUseBlock) bool {
	d, ok := allowed[use.Name]
	if !ok {
		return false
	}
	if !d.ConcurrencySafe && !l.executor.ConcurrencySafeCall(use.Name, use.Input) {
		return false
	}
	// A call whose input the tool's schema refuses runs alone, in its
	// place: Claude Code 2.1.358 answers it after the calls before it
	// (live, parity run oddorder/read-invalid-read: Read, Read {} and
	// Read give their results in that order).
	return strings.HasPrefix(use.Name, "mcp__") || tools.CheckInput(use.Name, d.InputSchema, use.Input) == ""
}

// resolveAliases maps calls made by a Claude Code name of an sxh tool
// (Read, TaskStop; tools.Registry.RegisterAlias) onto the sxh tool and
// its input, and converts the strings a schema wants as numbers or
// booleans (tools.ReplayedInput), before they are recorded, announced or run: the history
// then names the tool the model was given.
func (l *Loop) resolveAliases(uses []providers.ToolUseBlock, offered map[string]tools.Definition) []providers.ToolUseBlock {
	if l.executor == nil || l.executor.Registry() == nil {
		return uses
	}
	for i, use := range uses {
		name, input := l.executor.Registry().Resolve(use.Name, use.Input)
		if name != use.Name {
			uses[i].CalledAs, uses[i].CalledInput = use.Name, use.Input
			uses[i].Name, uses[i].Input = name, input
		}
		if d, ok := offered[name]; ok && !strings.HasPrefix(name, "mcp__") {
			uses[i].Input = tools.ReplayedInput(name, d.InputSchema, uses[i].Input)
			uses[i].Input = tools.RecordedInput(name, uses[i].Input)
		}
		uses[i].Input = loneSurrogates(uses[i].Input)
	}
	return uses
}

// aliasTarget is the sxh tool a called name runs (the name itself when
// it is no alias).
func (l *Loop) aliasTarget(name string) string {
	if l.executor == nil || l.executor.Registry() == nil {
		return name
	}
	target, _ := l.executor.Registry().Resolve(name, nil)
	return target
}

// inputOK reports that the call's input passes the tool's schema (true
// when the tool is not known here: the executor answers that).
func (l *Loop) inputOK(use providers.ToolUseBlock) bool {
	if l.executor == nil || l.executor.Registry() == nil {
		return true
	}
	name, input := l.executor.Registry().Resolve(use.Name, use.Input)
	tool, err := l.executor.Registry().Get(name)
	if err != nil {
		return true
	}
	return tools.CheckInput(name, tool.Definition().InputSchema, input) == ""
}

// toolCallItem builds a tool_call item tied to its response, with the
// provider's message and request ids (apiIDs). inputOK says that the
// input passes the tool's schema.
func toolCallItem(tr TurnRequest, responseID string, use providers.ToolUseBlock, msg providers.Message, inputOK bool) (*conversation.Item, error) {
	args := use.Input
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	content := map[string]any{"call_id": use.CallID, "name": use.Name, "arguments": args, "response_id": responseID}
	if use.CalledAs != "" {
		// The call as the model made it (an older name of the tool):
		// what the conversation sent back shows, as Claude Code 2.1.358
		// keeps KillShell in its history (live, parity run oddtools).
		content["called_as"] = use.CalledAs
		if len(use.CalledInput) > 0 {
			content["called_arguments"] = use.CalledInput
		}
	}
	if use.Name == "Bash" {
		// For a client's count of calls by kind (tool_calls of a -p
		// result), never for a permission decision: feature
		// tool_call_only_reads, docs/protocol.md.
		var in struct {
			Command string `json:"command"`
		}
		// A call whose input the tool refuses counts as one that may
		// change, whatever its command (Claude Code 2.1.358, live:
		// `echo hi` with a number as description or an unknown key).
		content["only_reads"] = inputOK && json.Unmarshal(args, &in) == nil && permissions.ReadOnlyShellKind(in.Command)
	}
	return conversation.New(tr.SessionID, tr.TurnID, conversation.ToolCall, mustJSON(thinkingContent(apiIDs(content, msg), msg)))
}

// assistantItem builds an assistant_message item with the provider's
// message and request ids (apiIDs).
func assistantItem(tr TurnRequest, text string, msg providers.Message) (*conversation.Item, error) {
	return conversation.New(tr.SessionID, tr.TurnID, conversation.AssistantMessage, mustJSON(thinkingContent(apiIDs(map[string]any{"text": text}, msg), msg)))
}

// thinkingContent adds the response's signed thinking blocks
// ("thinking_replay": {model, blocks}) to an item's content: the first
// item of the response holds them (its assistant_message, else its first
// tool_call), and HistoryToMessages gives them back to the rebuilt
// assistant message, so a session loaded after a daemon restart replays
// them as Claude Code does from its transcript (knowledge 01:113).
func thinkingContent(content map[string]any, msg providers.Message) map[string]any {
	if t := msg.Thinking; t != nil && len(t.Blocks) > 0 {
		content["thinking_replay"] = t
	}
	return content
}

// apiIDs adds the provider's message id ("message_id") and request id
// ("request_id") of the response to an item's content, when known:
// Claude Code's stream-json carries them as message.id and request_id
// (feature item_api_ids).
func apiIDs(content map[string]any, msg providers.Message) map[string]any {
	if msg.ID != "" {
		content["message_id"] = msg.ID
	}
	if msg.RequestID != "" {
		content["request_id"] = msg.RequestID
	}
	if msg.ImagesLeftOutFor != "" {
		content["images_left_out_for"] = msg.ImagesLeftOutFor
	}
	// The usage of the response's first event ("start_usage", feature
	// item_start_usage): Claude Code writes each assistant message with
	// it as streamed (output_tokens 1 on the Messages API).
	if u := msg.StartUsage; u != nil {
		content["start_usage"] = map[string]int64{"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
			"cache_read_input_tokens": u.CacheReadTokens, "cache_creation_input_tokens": u.CacheWriteTokens}
	}
	return content
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// shellProgress adds an Bash call's command and whether it runs
// in the background to its agent.progress payload: a parent shows a
// subagent's running shell (Claude Code lists it under Shells and counts
// it in the footer's pill).
// ToolUseSummary is the short description of a tool call Claude Code
// shows after its name (getToolUseSummary): a Bash call's description
// or command, the file of a file tool, the pattern of a search, the URL
// or query of a web tool ("" when none).
func ToolUseSummary(name string, input json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(input, &in) != nil {
		return ""
	}
	str := func(k string) string { v, _ := in[k].(string); return strings.TrimSpace(v) }
	var out string
	switch name {
	case "Bash":
		out = str("description")
		if out == "" {
			out = str("command")
		}
	case "Read", "Write", "Edit", "NotebookEdit":
		out = str("file_path")
		if out == "" {
			out = str("notebook_path")
		}
	case "Grep", "Glob":
		out = str("pattern")
	case "WebFetch":
		out = str("url")
	case "WebSearch":
		out = str("query")
	default:
		out = str("description")
	}
	if i := strings.IndexByte(out, '\n'); i >= 0 {
		out = out[:i]
	}
	if r := []rune(out); len(r) > 80 {
		out = string(r[:79]) + "…"
	}
	return out
}

func shellProgress(use providers.ToolUseBlock, payload map[string]any) map[string]any {
	if use.Name != "Bash" {
		return payload
	}
	var in struct {
		Command    string `json:"command"`
		Background bool   `json:"run_in_background"`
	}
	if json.Unmarshal(use.Input, &in) == nil && in.Command != "" {
		payload["command"] = in.Command
		if in.Background {
			payload["background"] = true
		}
	}
	return payload
}

// registered reports whether the session's registry holds a tool.
func registered(r *tools.Registry, name string) bool {
	if r == nil {
		return false
	}
	_, err := r.Get(name)
	return err == nil
}
