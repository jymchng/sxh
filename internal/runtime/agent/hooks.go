package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// ModelSettings selects the provider, model and prompt for one model call.
type ModelSettings struct {
	// Provider serves the call; nil keeps the loop's constructor provider.
	Provider providers.Provider
	// ProviderName labels events; empty keeps the constructor name (or
	// Provider.Name() when Provider is set).
	ProviderName string
	// Model is sent as providers.Request.Model ("" = adapter default).
	Model string
	// System is the session/user part of the system prompt; the loop
	// still appends its base instructions and ContextBuilder sections.
	System string
	// SystemReplace makes System the whole base of the system prompt:
	// the loop's own base instructions are left out (Claude Code's
	// --system-prompt). The ContextBuilder sections still follow.
	SystemReplace bool
	// SystemAppend is added at the end of the system prompt, after the
	// ContextBuilder sections (Claude Code's --append-system-prompt).
	SystemAppend string
	// Effort is sent as providers.Request.Effort.
	Effort string
	// Betas is sent as providers.Request.Betas, ThinkingDisplay as
	// providers.Request.ThinkingDisplay.
	Betas []string
	// Speed is providers.Request.Speed (fast mode).
	Speed           string
	ThinkingDisplay string
	// ExcludeDynamic moves the per-user and per-machine sections (the
	// sections marked DynamicSection: instruction files, auto memory)
	// from the system prompt into the first user message, so the system
	// prompt is the same for every user and folder (Claude Code's --exclude-dynamic-system-prompt-sections).
	// It has no effect with SystemReplace.
	ExcludeDynamic bool
	// Cache is the prompt cache use of the call (providers.PromptCache);
	// the zero value places no breakpoint.
	Cache providers.PromptCache
	// Subagent: System is a subagent definition's prompt, sent in Claude
	// Code's subagent layout (ccprompt.Subagent) instead of the main
	// conversation's prompt.
	Subagent bool
	// Headless: the session is not driven from the terminal UI (Claude
	// Code's -p, "sdk-cli" entrypoint): the identity line and the
	// session guidance follow.
	Headless bool
	// Workflow: a workflow's agent. In a terminal session it has the
	// interactive identity line, as no other subagent has (Claude Code
	// 2.1.354, live, zfi_work).
	Workflow bool
	// AutoMode: the session is in auto permission mode
	// (providers.Request.AutoMode).
	AutoMode bool
	// Teammate: the session is an agent-team teammate (Claude Code
	// 2.1.339): the main conversation's prompt with the SDK identity
	// line, the teammate section appended (SystemAppend).
	Teammate bool
	// OutputStyle: a non-default output style is active (the prompt's
	// opening line follows).
	OutputStyle bool
	// Bare: a main conversation gets Claude Code's bare prompt (simple
	// mode: CLAUDE_CODE_SIMPLE, --bare) in place of the default one: the
	// identity line, then BarePlace ("CWD: <dir>\nDate: <date>"; left
	// out with ExcludeDynamic, as Claude Code does). The static part,
	// the session's sections and the context sections are not sent;
	// System and SystemAppend still follow. It has no effect with
	// SystemReplace or Subagent.
	Bare      bool
	BarePlace string
	// MaxTokens is the output limit of the call (providers.OutputLimit:
	// the model's default, or CLAUDE_CODE_MAX_OUTPUT_TOKENS capped at the
	// model's upper limit); 0 = providers.ModelOutputLimit of Model. A
	// TurnRequest.MaxTokens wins.
	MaxTokens int
	// OutputLimitAssumed: neither Claude Code's table nor the provider
	// knows the model's limit and no variable sets it; a continuation
	// of a response cut at the limit is sent with Claude Code's assumed
	// upper limit (its ceiling for a continued cut reply).
	OutputLimitAssumed bool
	// ChildAgent: the session is a subagent (Claude Code's "subagent"
	// query source), whose caller only gets its final answer: a response
	// cut at the output limit is answered with Claude Code's subagent
	// continuation texts.
	ChildAgent bool
}

// Resolver returns the settings for the next model call. The loop calls it
// exactly once before every model call (retries of the same call reuse the
// result), so a session.configure change applies from the next model
// call. When Config.Resolve is set its Model, System and Effort replace
// the TurnRequest values entirely (empty means empty, not "keep").
type Resolver func(ctx context.Context) (ModelSettings, error)

// TurnInfo identifies the turn and iteration a hook runs for.
type TurnInfo struct {
	SessionID     string
	TurnID        string
	WorkspacePath string
	// Iteration is the 1-based model-call number within the turn.
	Iteration    int
	ProviderName string
	Model        string
}

// ContextBuilder contributes a section appended to the system prompt of
// every model call ("" contributes nothing). An error aborts the turn.
type ContextBuilder func(ctx context.Context, info TurnInfo) (string, error)

// CallState is the mutable state of one model call. BeforeModelCall hooks
// may rewrite Request (messages, tools, system, model, effort, ...).
type CallState struct {
	TurnInfo
	Provider providers.Provider
	Request  *providers.Request
	// ReloadHistory, when set by a BeforeModelCall hook, makes the loop
	// rebuild its running message list from the durable conversation
	// (through HistoryViews and ItemMappers) and replace Request.Messages
	// with it before the call. Compaction uses it: after the hook stored a
	// compaction item the model must see the compacted history.
	ReloadHistory bool
	// TooLongSingleExchange is set by an OnPromptTooLong hook that could
	// not compact because the conversation is a single exchange: the
	// turn then fails with Claude Code's text for that case.
	TooLongSingleExchange bool
	// TooLongFailure is set by an OnPromptTooLong hook whose attempt to
	// make room failed: the text the turn then fails with, which says
	// why.
	TooLongFailure string
	// ConversationTokens, set with TooLongSingleExchange, estimates the
	// request's messages (the conversation's own content) for the
	// error's text (TooLongSingleExchangeError).
	ConversationTokens int64
	// Dynamic are the user-context blocks put at the start of the first
	// user message of the request (UserContext: instruction files, git
	// status); they are part of what loads with every request.
	Dynamic []string

	// hold is the held hooks' state of the call (HeldHooks): set while
	// some still run, so the call is sent early.
	hold *Held
}

// Section is a labelled system-prompt section. Kind attributes the text
// in context accounting (session.context): "instructions" and "memory"
// have their own rows, any other kind is counted under "system".
type Section struct {
	Kind  string
	Build ContextBuilder
}

// HistoryView filters or reorders the stored conversation items before
// they are mapped to provider messages (rewind hides items, compaction
// replaces ranges with their summary). It must not modify the items.
type HistoryView func(ctx context.Context, sessionID string, items []conversation.Item) ([]conversation.Item, error)

// RoundBoundaryHook runs at a tool-round boundary: before a provider call,
// after every tool result of the previous iteration was stored (for
// Iteration 1: after the turn's user message). The messages it returns
// are appended to the loop's running message list and to the outgoing
// request, and stay there for the rest of the turn.
//
// A hook MUST persist what it injects as conversation items (with an
// ItemMapper for its item type when it is not a built-in one) before
// returning: after a compaction or a history reload the loop rebuilds its
// messages from the durable items, and only persisted input survives.
// An error aborts the turn.
type RoundBoundaryHook func(ctx context.Context, cs *CallState) ([]providers.Message, error)

// ToolEventHook observes the ephemeral events tools publish through
// tools.CallContext.Emit (tool.output, ...). The payload carries turn_id,
// call_id and tool. It runs on the tool's goroutine: keep it fast.
type ToolEventHook func(sessionID, eventType string, payload map[string]any)

// ModelResult describes a completed model call.
type ModelResult struct {
	// ItemID is the pre-allocated id of the assistant item; message.delta
	// and agent.thinking events of this call carry it, and the persisted
	// assistant_message item (when the response has text) uses it.
	ItemID string
	// Message is the completed response. AfterModelCall hooks may modify
	// it before it is persisted and its tool calls are executed.
	Message    providers.Message
	Reasoning  string // concatenated reasoning deltas (not persisted)
	Usage      *providers.Usage
	StopReason string
	Duration   time.Duration // the successful attempt, request to stream end
	Attempts   int

	// announced holds the call ids already reported by tool.started while
	// the response streamed (providers.EventToolUseStart).
	announced map[string]bool
}

// ToolCallInfo describes one tool call. BeforeToolCall hooks may rewrite
// Input (the rewritten input is what executes; the persisted tool_call
// item keeps the model's original arguments).
type ToolCallInfo struct {
	TurnInfo
	CallID string
	Name   string
	Input  json.RawMessage
	// Definition is the registry definition (zero when the tool is
	// unknown or filtered out).
	Definition tools.Definition
	// HookDecision is the permission decision of the PreToolUse hooks
	// (allow or ask), handed to the permission check.
	HookDecision *tools.HookDecision
	// HookNotes is the additionalContext of the PreToolUse hooks, for
	// the model after the call's result.
	HookNotes []string
	// HookStop is the stop reason of a PreToolUse hook that answered
	// continue: false: the call runs and the turn ends after it.
	HookStop string
	// EndTurn, set by a BeforeToolCall hook with its result, ends the
	// turn after this call without another model request (a PreToolUse
	// hook's "defer" in print mode).
	EndTurn bool
}

// DataHookDeferred marks (tools.Result.Data) a call a PreToolUse hook
// deferred; its value is the hook's name.
const DataHookDeferred = "hook_deferred"

// DataHookStopped marks (tools.Result.Data) a call after which a hook
// stopped the turn (continue: false); its value is the stop reason.
const DataHookStopped = "hook_stopped"

// DataEndsTurn marks (tools.Result.Data, value true) a call that ends
// the turn: once every call of the response has its result, the turn
// completes without another model request (SubagentHandback: "The call
// ends your run").
const DataEndsTurn = "ends_turn"

// DataFailsTurn marks (tools.Result.Data, a *StructuredOutputError) the
// call after which the turn ends with that error.
const DataFailsTurn = "fails_turn"

// StructuredOutputError ends a turn whose StructuredOutput calls never
// matched the schema.
type StructuredOutputError struct {
	Attempts int
	Last     string // the last call's error
}

func (e *StructuredOutputError) Error() string {
	return fmt.Sprintf("Failed to provide valid structured output after %d attempts — last StructuredOutput error: %s", e.Attempts, e.Last)
}

func keepCtx(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

// TurnEnd reports how a turn's loop ended.
type TurnEnd struct {
	SessionID  string
	TurnID     string
	Iterations int
	FinalText  string
	// Err is nil on success; context.Canceled/DeadlineExceeded (possibly
	// wrapped) when the turn was cancelled.
	Err error
}

// ToolFilter narrows the tools offered to the model for one iteration
// (for example plan mode removing write/shell tools by Effects). Calls to
// a tool that is not in the filtered set are answered with an error
// result and never executed.
type ToolFilter func(ctx context.Context, info TurnInfo, defs []tools.Definition) []tools.Definition

// Notice is one kind of mid-conversation system message (Claude Code
// 2.1.337's api_system attachments: environment, model, deferred tools,
// skills, date). Before every model call the loop asks each notice what
// to announce: announced is the state of the last announcement of the
// kind in the current history view ("" when there is none, as after a
// compaction). A non-empty text is stored as an api_system item and
// sent, with the other announcements of the call, in one system message
// after the last message; state is what it records.
type Notice struct {
	Kind string
	// Order places the announcement in the system message, lowest
	// first (Claude Code's order: NoticeOrderEnvironment, ...).
	Order int
	Build func(ctx context.Context, info TurnInfo, announced string) (text, state string, err error)
}

// NoticeGate chooses the notices of one model call. It is asked once
// per call (afterCompaction: the view starts with a compaction and
// nothing was announced since) and answers nil for "every notice, as
// registered" or a function asked for each notice: send=false leaves
// the notice out without building it (its state stays what it was),
// and order replaces Notice.Order for this call. Claude Code's
// CLAUDE_CODE_DISABLE_ATTACHMENTS and simple mode are gates.
type NoticeGate func(ctx context.Context, info TurnInfo, afterCompaction bool) func(kind string, order int) (newOrder int, send bool)

// Orders of the notices, as Claude Code folds its attachments.
const (
	NoticeOrderHookStart       = 5
	NoticeOrderEnvironment     = 10
	NoticeOrderModel           = 20
	NoticeOrderOutputStyle     = 22
	NoticeOrderLanguage        = 24
	NoticeOrderRestoredFiles   = 25
	NoticeOrderPlanReference   = 26
	NoticeOrderInvokedSkills   = 27
	NoticeOrderUnloadedTools   = 28
	NoticeOrderDeferred        = 30
	NoticeOrderAgents          = 40
	NoticeOrderMCPInstructions = 42
	NoticeOrderNestedMemory    = 45
	// NoticeOrderUnavailableMCPTools: Claude Code 2.1.341 sends its
	// "# Unavailable MCP Tools" after the agents and before the skills.
	NoticeOrderUnavailableMCPTools = 47
	NoticeOrderSkills              = 50
	NoticeOrderPlanMode            = 65
	NoticeOrderStyleReminder       = 80
	NoticeOrderHookPrompt          = 85
	NoticeOrderTotalTokens         = 88
	// NoticeOrderRapidRefill: Claude Code 2.1.347 sends its rapid
	// refill note after the model line, before the date.
	NoticeOrderRapidRefill = 89
	NoticeOrderDate        = 90
)

// ItemMapper converts a stored conversation item into provider messages
// when history is rebuilt. ok=false skips the item.
type ItemMapper func(it conversation.Item) (msgs []providers.Message, ok bool)

// Hooks are the loop's extension points. Every field is optional and a
// nil *Hooks is valid. Slices run in order.
type Hooks struct {
	// Identity hooks may replace the opening identity line of the system
	// prompt (CodingIdentity); the first non-empty answer wins. The line
	// is the first system block a provider with explicit cache
	// breakpoints sends (providers.IdentityBlocks).
	Identity []func(ctx context.Context, info TurnInfo) string
	// Static are paragraphs of the system prompt that are the same in
	// every session and project: they go before Claude Code's dynamic
	// boundary, in the part a first-party provider caches for everyone
	// (providers.ConversationBlocks).
	Static []string
	// Notices tell the model about the session as it goes, in
	// mid-conversation system messages (see Notice).
	Notices []Notice
	// NoticeFilters see each notice's text before it is stored and sent
	// (the mods' prompt.attachment): they answer the text to send, ""
	// to leave the notice out of the request (its state still counts as
	// announced). They run in order, each on the text the last answered.
	NoticeFilters []func(ctx context.Context, info TurnInfo, kind, text string) string
	// NoticeGates choose the notices of a model call before any is built
	// (see NoticeGate).
	NoticeGates []NoticeGate
	// ContextBuilders append system-prompt sections before every call.
	ContextBuilders []ContextBuilder
	// UserContext builders give the blocks Claude Code puts at the start
	// of the first user message on every call (its user context: the
	// instruction files, the git status), each
	// a whole text block ("" contributes nothing). They are not stored in
	// the history.
	UserContext []ContextBuilder
	// Sections are labelled system-prompt sections, appended after the
	// ContextBuilders sections (see Section).
	Sections []Section
	// AtToolRoundBoundary hooks run before every provider call, once the
	// tool results of the previous iteration are stored, and inject
	// messages into the running conversation (see RoundBoundaryHook).
	// They run in order; the steering drain is registered before
	// inter-session message delivery, so steered input comes first.
	AtToolRoundBoundary []RoundBoundaryHook
	// BeforeModelCall may mutate the request; an error aborts the turn.
	// It runs after the AtToolRoundBoundary hooks.
	BeforeModelCall []func(ctx context.Context, cs *CallState) error
	// OnPromptTooLong runs when a model call fails because the request
	// does not fit the model's context window (providers.PromptTooLong).
	// A hook that made room (a reactive compaction, as Claude Code's)
	// returns true; the loop then reloads the history and sends the
	// request again, once per model call. Hooks run in order until one
	// returns true.
	OnPromptTooLong []func(ctx context.Context, cs *CallState, tooLong providers.TooLong, err error) bool
	// OnResponding observes the first event of a model call's response.
	OnResponding []func(ctx context.Context, cs *CallState)
	// AfterModelCall observes (and may modify) a completed response,
	// including its Usage, before usage.recorded is emitted and the
	// response is persisted. (Use an event commit hook to enrich the
	// usage.recorded payload or write rows atomically with it.)
	AfterModelCall []func(ctx context.Context, cs *CallState, res *ModelResult)
	// BeforeToolCall runs before each tool execution. A non-nil result
	// short-circuits execution and is used as the tool's result (return
	// an IsError result to block the call); an error aborts the turn.
	BeforeToolCall []func(ctx context.Context, call *ToolCallInfo) (*tools.Result, error)
	// AfterToolCall observes (and may modify) each tool result before it
	// is persisted and fed back to the model.
	AfterToolCall []func(ctx context.Context, call *ToolCallInfo, res *tools.Result)
	// AfterToolBatch runs once every call of a model response has its
	// result, before the next model call (Claude Code's PostToolBatch).
	// Context texts follow the results; Stop ends the turn there.
	AfterToolBatch []func(ctx context.Context, info TurnInfo, batch []ToolBatchCall) ToolBatchOutcome
	// OnTurnEnd runs once when Run returns, on every path. Its context is
	// not cancelled even when the turn was.
	OnTurnEnd []func(ctx context.Context, end TurnEnd)
	// BeforeFinish runs when a response has no tool call, before the
	// turn completes. A non-empty text keeps the turn going: it is
	// stored as a context item (source "reminder") and sent to the model
	// as the next user message. The first non-empty text wins.
	BeforeFinish []func(ctx context.Context, info TurnInfo) string
	// ToolFilters narrow the offered tool set each iteration.
	ToolFilters []ToolFilter
	// FinalToolFilters run after every ToolFilter, on the set the model
	// may use: tool search defers definitions there, so that it announces
	// only tools that the other filters left.
	FinalToolFilters []ToolFilter
	// UnavailableFuncs give the error result of a call to a tool the
	// filters removed, before UnavailableTexts: the first non-empty text
	// wins (a deferred tool that is not loaded answers with Claude Code's
	// "Load the tool first" text).
	UnavailableFuncs []func(ctx context.Context, info TurnInfo, name string, input json.RawMessage) string
	// ListingFilters narrow the tools a session lists for its clients
	// (tools.list with a session) after ToolFilters: what no request of
	// the session would offer whatever the model (ToolSearch with tool
	// search switched off).
	ListingFilters []ToolFilter
	// NoCaseHint names the tools whose name in another case gets no
	// "Tool names are case-sensitive" hint: the tools that tool search
	// may defer (withCaseHint).
	NoCaseHint map[string]bool
	// ReadRoom gives the tokens left before the conversation is
	// compacted when the calls of a response start (ok false: not
	// known): the room of its reads with allow_large (tools.ReadRoom).
	// The first that knows wins.
	ReadRoom []func(ctx context.Context, cs *CallState) (left int64, ok bool)
	// UnavailableData give the data of that error result: the first one
	// that returns some wins (a not-loaded deferred tool's refused
	// input carries the validator's issue list, tools.DataInputIssues).
	UnavailableData []func(ctx context.Context, info TurnInfo, name string, input json.RawMessage) map[string]any
	// LateTools let a call to a tool the filters removed run after all:
	// the first function that answers true gives the definition to run
	// (Claude Code runs a deferred tool that is not loaded when the
	// call's input fits its schema).
	LateTools []func(ctx context.Context, info TurnInfo, name string, input json.RawMessage) (tools.Definition, bool)
	// UnavailableTexts give the error result of a call to a tool the
	// filters removed, by tool name (default "tool <name> is not
	// available"): ExitPlanMode outside plan mode answers with Claude
	// Code's text.
	UnavailableTexts map[string]string
	// ItemMappers convert item types to provider messages in history.
	// A mapper for a built-in type replaces the built-in mapping.
	ItemMappers map[conversation.ItemType]ItemMapper
	// HistoryViews run in order over the stored items every time the loop
	// (re)builds its message list.
	HistoryViews []HistoryView
	// ToolEvents observe the live events of executing tools.
	ToolEvents []ToolEventHook
	// HeldHooks report, before every model call, the hooks that hold
	// the session's tools after a tool call (see Held).
	HeldHooks []func(ctx context.Context, info TurnInfo) Held
}

// Held is the state of the hooks that hold a session's tools while
// they run (holdsTools on PostToolUse, OWN-046; Claude Code 2.1.337
// `qka`, `dh`, `yud`): the next model request is sent without waiting
// for them, nothing of its reply is published and no tool runs until
// they end; then the reply is dropped and the request sent again when
// they added context, blocked or stopped the turn.
type Held struct {
	// Said are the model-visible texts of the held hooks that ended
	// since they were last asked for: they are stored as tool followups
	// and sent before the request.
	Said []string
	// Stop is the message of an ended hook that stopped the turn
	// (continue: false): the turn ends before the request.
	Stop string
	// Running is closed once the held hooks still running have ended;
	// nil when none runs.
	Running <-chan struct{}
	// Resend reports, once Running is closed, whether those hooks
	// added context, blocked or stopped the turn (Claude Code's `gud`).
	Resend func() bool
}

// held merges the HeldHooks answers of one model call.
func (h *Hooks) held(ctx context.Context, info TurnInfo) Held {
	var out Held
	if h == nil {
		return out
	}
	var running []<-chan struct{}
	var resend []func() bool
	for _, f := range h.HeldHooks {
		if f == nil {
			continue
		}
		o := f(ctx, info)
		out.Said = append(out.Said, o.Said...)
		if out.Stop == "" {
			out.Stop = o.Stop
		}
		if o.Running != nil {
			running = append(running, o.Running)
			resend = append(resend, o.Resend)
		}
	}
	switch len(running) {
	case 0:
	case 1:
		out.Running, out.Resend = running[0], resend[0]
	default:
		done := make(chan struct{})
		go func() {
			for _, c := range running {
				<-c
			}
			close(done)
		}()
		out.Running = done
		out.Resend = func() bool {
			for _, r := range resend {
				if r != nil && r() {
					return true
				}
			}
			return false
		}
	}
	return out
}

// Merge returns a new Hooks running h's hooks then o's. For ItemMappers o
// wins on conflicts. Either side may be nil.
func (h *Hooks) Merge(o *Hooks) *Hooks {
	out := &Hooks{}
	for _, x := range []*Hooks{h, o} {
		if x == nil {
			continue
		}
		out.ContextBuilders = append(out.ContextBuilders, x.ContextBuilders...)
		out.UserContext = append(out.UserContext, x.UserContext...)
		out.Static = append(out.Static, x.Static...)
		out.Notices = append(out.Notices, x.Notices...)
		out.NoticeFilters = append(out.NoticeFilters, x.NoticeFilters...)
		out.NoticeGates = append(out.NoticeGates, x.NoticeGates...)
		out.Sections = append(out.Sections, x.Sections...)
		out.AtToolRoundBoundary = append(out.AtToolRoundBoundary, x.AtToolRoundBoundary...)
		out.BeforeModelCall = append(out.BeforeModelCall, x.BeforeModelCall...)
		out.Identity = append(out.Identity, x.Identity...)
		out.HistoryViews = append(out.HistoryViews, x.HistoryViews...)
		out.ToolEvents = append(out.ToolEvents, x.ToolEvents...)
		out.OnResponding = append(out.OnResponding, x.OnResponding...)
		out.AfterModelCall = append(out.AfterModelCall, x.AfterModelCall...)
		out.OnPromptTooLong = append(out.OnPromptTooLong, x.OnPromptTooLong...)
		out.BeforeToolCall = append(out.BeforeToolCall, x.BeforeToolCall...)
		out.AfterToolCall = append(out.AfterToolCall, x.AfterToolCall...)
		out.AfterToolBatch = append(out.AfterToolBatch, x.AfterToolBatch...)
		out.OnTurnEnd = append(out.OnTurnEnd, x.OnTurnEnd...)
		out.BeforeFinish = append(out.BeforeFinish, x.BeforeFinish...)
		out.ToolFilters = append(out.ToolFilters, x.ToolFilters...)
		out.FinalToolFilters = append(out.FinalToolFilters, x.FinalToolFilters...)
		out.UnavailableFuncs = append(out.UnavailableFuncs, x.UnavailableFuncs...)
		out.ListingFilters = append(out.ListingFilters, x.ListingFilters...)
		for name := range x.NoCaseHint {
			if out.NoCaseHint == nil {
				out.NoCaseHint = map[string]bool{}
			}
			out.NoCaseHint[name] = true
		}
		out.UnavailableData = append(out.UnavailableData, x.UnavailableData...)
		out.ReadRoom = append(out.ReadRoom, x.ReadRoom...)
		out.LateTools = append(out.LateTools, x.LateTools...)
		out.HeldHooks = append(out.HeldHooks, x.HeldHooks...)
		for k, v := range x.UnavailableTexts {
			if out.UnavailableTexts == nil {
				out.UnavailableTexts = map[string]string{}
			}
			out.UnavailableTexts[k] = v
		}
		for k, v := range x.ItemMappers {
			if out.ItemMappers == nil {
				out.ItemMappers = map[conversation.ItemType]ItemMapper{}
			}
			out.ItemMappers[k] = v
		}
	}
	return out
}

func (h *Hooks) mappers() map[conversation.ItemType]ItemMapper {
	if h == nil {
		return nil
	}
	return h.ItemMappers
}

// SystemPart is one attributed piece of an assembled system prompt.
type SystemPart struct {
	Kind string // "system" or a Section kind
	Text string
}

// contextSections runs the context builders and the labelled sections.
// identity is the opening line of the system prompt: the first
// non-empty Identity answer, else CodingIdentity.
// static returns the Static paragraphs.
func (h *Hooks) static() []string {
	if h == nil {
		return nil
	}
	return h.Static
}

func (h *Hooks) identity(ctx context.Context, info TurnInfo) string {
	if h != nil {
		for _, f := range h.Identity {
			if f == nil {
				continue
			}
			if line := strings.TrimSpace(f(ctx, info)); line != "" && !strings.Contains(line, "\n") {
				return line
			}
		}
	}
	return CodingIdentity
}

func (h *Hooks) contextSections(ctx context.Context, info TurnInfo) ([]SystemPart, error) {
	if h == nil {
		return nil, nil
	}
	var out []SystemPart
	for _, b := range h.ContextBuilders {
		if b == nil {
			continue
		}
		s, err := b(ctx, info)
		if err != nil {
			return nil, err
		}
		if s != "" {
			out = append(out, SystemPart{Kind: "system", Text: s})
		}
	}
	for _, sec := range h.Sections {
		if sec.Build == nil {
			continue
		}
		s, err := sec.Build(ctx, info)
		if err != nil {
			return nil, err
		}
		if s != "" {
			kind := sec.Kind
			if kind == "" {
				kind = "system"
			}
			out = append(out, SystemPart{Kind: kind, Text: s})
		}
	}
	return out, nil
}

// userContext runs the UserContext builders.
// UserContextOf returns the user context blocks a model call of info
// would send (Hooks.UserContext, in order): the daemon keys its cached
// request previews with them (PERF-DMN-10).
func (h *Hooks) UserContextOf(ctx context.Context, info TurnInfo) ([]string, error) {
	return h.userContext(ctx, info)
}

func (h *Hooks) userContext(ctx context.Context, info TurnInfo) ([]string, error) {
	if h == nil {
		return nil, nil
	}
	var out []string
	for _, b := range h.UserContext {
		if b == nil {
			continue
		}
		s, err := b(ctx, info)
		if err != nil {
			return nil, err
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func (h *Hooks) roundBoundary(ctx context.Context, cs *CallState) ([]providers.Message, error) {
	if h == nil {
		return nil, nil
	}
	var out []providers.Message
	for _, f := range h.AtToolRoundBoundary {
		if f == nil {
			continue
		}
		msgs, err := f(ctx, cs)
		if err != nil {
			return nil, err
		}
		out = append(out, msgs...)
	}
	return out, nil
}

func (h *Hooks) viewHistory(ctx context.Context, sessionID string, items []conversation.Item) ([]conversation.Item, error) {
	if h == nil {
		return items, nil
	}
	for _, v := range h.HistoryViews {
		if v == nil {
			continue
		}
		var err error
		if items, err = v(ctx, sessionID, items); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (h *Hooks) toolEvent(sessionID, eventType string, payload map[string]any) {
	if h == nil {
		return
	}
	for _, f := range h.ToolEvents {
		if f != nil {
			f(sessionID, eventType, payload)
		}
	}
}

// filterToolsPool is filterTools that also returns the set before the
// final filters.
func (h *Hooks) filterToolsPool(ctx context.Context, info TurnInfo, defs []tools.Definition) (out, pool []tools.Definition) {
	if h == nil {
		return defs, defs
	}
	for _, f := range h.ToolFilters {
		if f != nil {
			defs = f(ctx, info, defs)
		}
	}
	pool = defs
	for _, f := range h.FinalToolFilters {
		if f != nil {
			defs = f(ctx, info, defs)
		}
	}
	return defs, pool
}

func (h *Hooks) filterTools(ctx context.Context, info TurnInfo, defs []tools.Definition) []tools.Definition {
	if h == nil {
		return defs
	}
	for _, list := range [][]ToolFilter{h.ToolFilters, h.FinalToolFilters} {
		for _, f := range list {
			if f != nil {
				defs = f(ctx, info, defs)
			}
		}
	}
	return defs
}

// noCaseHint is Hooks.NoCaseHint of a Hooks that may be nil.
func (h *Hooks) noCaseHint() map[string]bool {
	if h == nil {
		return nil
	}
	return h.NoCaseHint
}

// unavailableText is the error result of a call to a filtered-out tool.
func (h *Hooks) unavailableText(ctx context.Context, info TurnInfo, name string, input json.RawMessage) string {
	if h != nil {
		for _, f := range h.UnavailableFuncs {
			if f == nil {
				continue
			}
			if msg := f(ctx, info, name, input); msg != "" {
				return msg
			}
		}
		if msg := h.UnavailableTexts[name]; msg != "" {
			return msg
		}
	}
	return UnavailableToolText(name)
}

// readRoom is the room of the large reads of a response's calls (nil:
// not known).
func (h *Hooks) readRoom(ctx context.Context, cs *CallState) *tools.ReadRoom {
	if h == nil {
		return nil
	}
	for _, f := range h.ReadRoom {
		if f == nil {
			continue
		}
		if left, ok := f(ctx, cs); ok {
			return &tools.ReadRoom{Left: left}
		}
	}
	return nil
}

// unavailableData is the data of the error result of a call to a
// filtered-out tool (nil: none).
func (h *Hooks) unavailableData(ctx context.Context, info TurnInfo, name string, input json.RawMessage) map[string]any {
	if h == nil {
		return nil
	}
	for _, f := range h.UnavailableData {
		if f == nil {
			continue
		}
		if d := f(ctx, info, name, input); len(d) > 0 {
			return d
		}
	}
	return nil
}

// UnavailableToolText is Claude Code 2.1.339's error result of a call to
// a tool the session does not offer (Glob and Grep: 2.1.341's hints). TodoWrite, a tool Claude Code
// knows but disables when its task tools (or none) are offered, gets its
// "disabled for this session" sentence (parity harness todo,
// 2026-12-10).
func UnavailableToolText(name string) string {
	text := "Error: No such tool available: " + name
	switch name {
	case "TodoWrite", "TaskCreate", "TaskGet", "TaskList", "TaskUpdate", "PushNotification", "LSP": // LSP: 2.1.358, live, parity run oddprog
		text += ". " + name + " is disabled for this session, in subagents as well as here."
	case "Glob":
		// Claude Code 2.1.341 (live): its search tools are off, the
		// result points to the shell.
		text += ". Glob is not available in this session — find files with `find` via the Bash tool instead."
	case "Grep":
		text += ". Grep is not available in this session — search file contents with `grep` via the Bash tool instead."
	}
	return "<tool_use_error>" + text + "</tool_use_error>"
}

// withCaseHint adds Claude Code's hint to the plain "No such tool"
// error when the name is an offered tool's in another case (2.1.358,
// live: `read` gets "Error: No such tool available: read. Tool names
// are case-sensitive: call Read instead.").
//
// The hint follows any other case of the name (BASH, bAsh, rEAD) of a
// tool that tool search never defers, whether tool search is on or
// not: Bash, Read, Agent, Skill, ToolSearch get it; WebFetch,
// WebSearch, NotebookEdit, TodoWrite, AskUserQuestion, ExitPlanMode,
// TaskStop, CronCreate and an MCP tool do not (live, probes al, al2,
// ca, cb and mc of round 7; quiet: the names that get none). The API's
// own names of two tools get another one when the tool
// is offered: "Error: No such tool available: web_fetch. Call WebFetch
// instead." (probe al2; a deferred tool: notLoadedText of the
// extensions module; a tool the session does not have: no hint, probe
// al3).
func withCaseHint(text, name string, allowed map[string]tools.Definition, quiet map[string]bool) string {
	if text != UnavailableToolText(name) || !strings.HasSuffix(text, name+"</tool_use_error>") {
		return text
	}
	if target := ServerToolNames[name]; target != "" {
		if _, ok := allowed[target]; ok {
			return strings.TrimSuffix(text, "</tool_use_error>") + ". Call " + target + " instead.</tool_use_error>"
		}
		return text
	}
	match := ""
	for offered := range allowed {
		if strings.EqualFold(offered, name) && !quiet[offered] && !strings.HasPrefix(offered, "mcp__") && (match == "" || offered < match) {
			match = offered
		}
	}
	if match == "" {
		return text
	}
	return strings.TrimSuffix(text, "</tool_use_error>") + ". Tool names are case-sensitive: call " + match + " instead.</tool_use_error>"
}

// ServerToolNames maps the Anthropic API's names of its own tools to
// the session's tool a model that calls one of them is pointed to
// (Claude Code 2.1.358, live, probes al to al4 of round 7: these two
// and no other of the names tried: code_execution, text_editor,
// computer, memory, bash_code_execution, tool_search_tool_regex,
// advisor, str_replace_editor, str_replace_based_edit_tool).
var ServerToolNames = map[string]string{"web_fetch": "WebFetch", "web_search": "WebSearch"}

// lateTool is the definition of a filtered-out tool that runs after all.
func (h *Hooks) lateTool(ctx context.Context, info TurnInfo, name string, input json.RawMessage) (tools.Definition, bool) {
	if h != nil {
		for _, f := range h.LateTools {
			if f == nil {
				continue
			}
			if d, ok := f(ctx, info, name, input); ok {
				return d, true
			}
		}
	}
	return tools.Definition{}, false
}

func (h *Hooks) beforeModel(ctx context.Context, cs *CallState) error {
	if h == nil {
		return nil
	}
	for _, f := range h.BeforeModelCall {
		if f == nil {
			continue
		}
		if err := f(ctx, cs); err != nil {
			return err
		}
	}
	return nil
}

// promptTooLong runs the OnPromptTooLong hooks on a failed call; true
// when one made room for the request.
func (h *Hooks) promptTooLong(ctx context.Context, cs *CallState, err error) bool {
	if h == nil || len(h.OnPromptTooLong) == 0 || ctx.Err() != nil {
		return false
	}
	tl, ok := providers.PromptTooLong(err)
	if !ok {
		return false
	}
	for _, f := range h.OnPromptTooLong {
		if f != nil && f(ctx, cs, tl, err) {
			return true
		}
	}
	return false
}

func (h *Hooks) afterModel(ctx context.Context, cs *CallState, res *ModelResult) {
	if h == nil {
		return
	}
	for _, f := range h.AfterModelCall {
		if f != nil {
			f(ctx, cs, res)
		}
	}
}

func (h *Hooks) beforeTool(ctx context.Context, call *ToolCallInfo) (*tools.Result, error) {
	if h == nil {
		return nil, nil
	}
	for _, f := range h.BeforeToolCall {
		if f == nil {
			continue
		}
		res, err := f(ctx, call)
		if err != nil || res != nil {
			return res, err
		}
	}
	return nil, nil
}

func (h *Hooks) afterTool(ctx context.Context, call *ToolCallInfo, res *tools.Result) {
	if h == nil {
		return
	}
	for _, f := range h.AfterToolCall {
		if f != nil {
			f(ctx, call, res)
		}
	}
}

// ToolBatchCall is one call of a resolved batch (AfterToolBatch).
type ToolBatchCall struct {
	Name    string
	CallID  string
	Input   json.RawMessage
	Output  string
	IsError bool
}

// ToolBatchOutcome is what AfterToolBatch hooks answer.
type ToolBatchOutcome struct {
	Context []string
	Stop    bool
	Message string
}

func (h *Hooks) afterBatch(ctx context.Context, info TurnInfo, batch []ToolBatchCall) ToolBatchOutcome {
	var out ToolBatchOutcome
	if h == nil {
		return out
	}
	for _, f := range h.AfterToolBatch {
		if f == nil {
			continue
		}
		o := f(ctx, info, batch)
		out.Context = append(out.Context, o.Context...)
		if o.Stop && !out.Stop {
			out.Stop, out.Message = true, o.Message
		}
	}
	return out
}

func (h *Hooks) turnEnd(ctx context.Context, end TurnEnd) {
	if h == nil {
		return
	}
	for _, f := range h.OnTurnEnd {
		if f != nil {
			f(ctx, end)
		}
	}
}

// beforeFinish returns the first BeforeFinish text ("" = finish).
func (h *Hooks) beforeFinish(ctx context.Context, info TurnInfo) string {
	if h == nil {
		return ""
	}
	for _, f := range h.BeforeFinish {
		if t := f(ctx, info); t != "" {
			return t
		}
	}
	return ""
}

// respondingHooks is OnResponding of hooks that may be nil.
func (h *Hooks) respondingHooks() []func(context.Context, *CallState) {
	if h == nil {
		return nil
	}
	return h.OnResponding
}
