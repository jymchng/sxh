// Package providers defines the provider-neutral model API used by the
// agent runtime. Provider-specific SDKs stay isolated behind adapters
// (openai, anthropic, fake); no provider-specific type ever reaches the
// domain or the protocol. All adapters support streaming, tool calls,
// usage reporting, error normalisation, timeout handling and cancellation.
//
// # Architecture
//
// The agent loop (internal/runtime/agent) assembles a [Request] from the
// durable conversation history, calls [Provider.CreateResponse], and
// consumes the returned [Stream]. Providers never touch storage or the
// event system: they translate a neutral request into one HTTP call (or a
// script, for the fake) and a stream of neutral events back. Concrete
// adapters live in the sub-packages
// [github.com/sxh-io/sxh/internal/providers/openai],
// [github.com/sxh-io/sxh/internal/providers/anthropic] and
// [github.com/sxh-io/sxh/internal/providers/fake]; the daemon builds a
// [Registry] from the configuration at startup (see internal/application
// and docs/providers.md).
//
// # Request and message model
//
// A [Request] carries the model name (an adapter falls back to its
// configured default when empty), the system prompt, a list of [Message]
// values, advertised [ToolDef] entries, MaxTokens and Temperature. A
// [Message] has a [Role] ([RoleUser], [RoleAssistant], [RoleSystem],
// [RoleTool]) and a list of [ContentBlock] values: [TextBlock],
// [ToolUseBlock] (a model-initiated call with CallID, Name and JSON Input)
// and [ToolResultBlock] (the outcome fed back, with an IsError flag).
// [Message.Text] and [Message.ToolUses] extract the text and tool calls.
// How roles and blocks map onto each vendor's wire format is the
// adapter's business; for example the Anthropic adapter sends tool results
// inside user turns.
//
// # Streaming contract
//
// [Provider.CreateResponse] returns a [Stream] (or an error if the request
// could not be started, for example a non-200 HTTP status). The stream
// yields [StreamEvent] values:
//
//   - [EventDelta]: a text delta, in Delta;
//   - [EventMessageComplete]: the fully assembled assistant [Message] and
//     optional [Usage]; it is the last data event of a successful stream;
//   - [EventError]: a normalised failure in Err (Next also returns the
//     error alongside the event).
//
// After the final event, Next returns [ErrStreamClosed], which callers
// treat like [io.EOF]. [Stream.Close] is idempotent and must be called to
// release the underlying connection. Streams are consumed by a single
// goroutine; Next takes a context so that cancellation interrupts a
// blocked read. Ephemeral message.delta events for clients are derived by
// the agent loop from [EventDelta]; only the completed message is
// persisted.
//
// # Error model
//
// Failures are normalised into [*Error] (Provider, [ErrorKind], HTTP
// StatusCode, Retryable, Msg). [Classify] maps a status code or transport
// error onto it:
//
//   - context cancellation: [ErrCancelled], not retryable;
//   - deadline exceeded, or HTTP 408: [ErrTimeout], retryable;
//   - HTTP 401/403: [ErrAuth], not retryable;
//   - HTTP 429: [ErrRateLimit], retryable;
//   - other 4xx: [ErrBadRequest], not retryable;
//   - 5xx: [ErrServer], retryable;
//   - any other transport error: [ErrNetwork], retryable;
//   - anything else: [ErrUnknown], not retryable.
//
// [AsError] extracts a [*Error] from an error chain (it uses errors.As, so
// wrapped errors work). The agent loop retries only errors whose Retryable
// flag is set and fails the turn immediately for the others. [Sanitize]
// truncates provider error bodies so that prompt content is never logged
// at full length; adapters apply it to the messages they attach.
//
// # Registry
//
// A [Registry] maps provider names to adapters and remembers the default
// name ([NewRegistry], [Registry.Register], [Registry.Get],
// [Registry.Default], [Registry.DefaultName], [Registry.Names]).
// Registration normally happens once at startup, and the registry is
// protected by a read/write mutex so lookups are safe for concurrent use.
// A [Provider] implementation must itself be safe for concurrent use,
// since many sessions share one adapter.
//
// # Server-sent events
//
// [SSE] and [NewSSE] are a small shared reader for the text/event-stream
// wire format used by the OpenAI and Anthropic adapters: [SSE.Next]
// returns the next [SSEEvent] (event name plus data lines joined with a
// newline), ignores comments and unknown fields, and returns [io.EOF] at
// the end of the stream. Lines up to 1 MiB are accepted. An SSE reader is
// not safe for concurrent use.
//
// # Example
//
//	reg := providers.NewRegistry("fake")
//	reg.Register(fake.New("", fake.TextStep{Chunks: []string{"hello"}}))
//	p, _ := reg.Default()
//	st, err := p.CreateResponse(ctx, providers.Request{
//		Messages: []providers.Message{{
//			Role:   providers.RoleUser,
//			Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}},
//		}},
//	})
//	if err != nil {
//		return err
//	}
//	defer st.Close()
//	for {
//		ev, err := st.Next(ctx)
//		if errors.Is(err, providers.ErrStreamClosed) {
//			break
//		}
//		if err != nil {
//			return err
//		}
//		_ = ev // EventDelta..., then EventMessageComplete
//	}
package providers
