// Package openai adapts OpenAI-compatible chat-completions endpoints to
// the provider-neutral interface. The adapter speaks streaming SSE, maps
// tool calls, usage and errors onto the neutral types, and never leaks
// OpenAI-specific structures beyond this package.
//
// # Usage
//
// [New] builds an [Adapter] from [Options]; the adapter implements
// [github.com/sxh-io/sxh/internal/providers.Provider] and is registered in
// a [github.com/sxh-io/sxh/internal/providers.Registry] by the daemon
// according to the "openai" provider type in the configuration (see
// docs/configuration.md and docs/providers.md). Options.Name defaults to
// "openai", BaseURL to https://api.openai.com/v1 (a trailing slash is
// trimmed, so any OpenAI-compatible gateway works) and Model is the default
// model used when a request names none. The API key, when set, is sent as a
// bearer token; an empty key sends no Authorization header.
//
//	p := openai.New(openai.Options{
//		BaseURL: "http://localhost:4000/v1",
//		APIKey:  os.Getenv("OPENAI_API_KEY"),
//		Model:   "gpt-6-luna",
//	})
//	stream, err := p.CreateResponse(ctx, providers.Request{ /* ... */ })
//
// # Wire behaviour
//
// CreateResponse POSTs to {BaseURL}/chat/completions with stream:true and
// stream_options.include_usage:true. The system prompt becomes a leading
// "system" message; user and system messages are flattened to their text
// (content parts when breakpoints are sent);
// assistant messages carry their text plus tool_calls built from
// ToolUseBlock values; each ToolResultBlock of a tool-role message becomes
// a separate "tool" message keyed by tool_call_id; tools are advertised as
// function tools. MaxTokens and Temperature are omitted when zero.
//
// For the models Options.CacheControl selects (providers.<name>.cacheControl;
// by default the Claude ids of a gateway) a request that caches carries the
// Anthropic adapter's cache_control breakpoints on its content parts, and
// prompt_cache_key goes where Options.PromptCacheKey allows (cache.go).
//
// The stream turns text deltas into EventDelta events, accumulates
// tool-call argument fragments per call index, records usage when it
// arrives (possibly after finish_reason), and completes on the "[DONE]"
// sentinel or end of stream with a single EventMessageComplete holding
// the assistant text, the tool calls ordered by index (arguments that are
// empty or not valid JSON become "{}") and the usage. Afterwards Next
// returns [github.com/sxh-io/sxh/internal/providers.ErrStreamClosed].
//
// # Errors
//
// A transport failure or non-200 response is normalised with
// [github.com/sxh-io/sxh/internal/providers.Classify]; for HTTP errors up
// to 8 KiB of the body is read and a sanitised (512 byte) excerpt becomes
// the error message. Malformed chunks and SSE "error" events surface as
// EventError (also returned as the error from Next).
//
// # Concurrency and limits
//
// An [Adapter] holds only immutable configuration and an *http.Client, so
// it is safe for concurrent use. Each stream must be consumed by one
// goroutine and closed by the caller. When Options.Timeout is positive the
// adapter replaces Options.Client with a new client using that timeout;
// because http.Client.Timeout covers reading the response body, it bounds
// the whole stream, not just time to first byte.
package openai
