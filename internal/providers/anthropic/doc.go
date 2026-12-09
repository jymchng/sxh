// Package anthropic adapts Anthropic Messages API endpoints to the
// provider-neutral interface: streaming SSE, tool use blocks, usage and
// normalised errors, with no Anthropic-specific types leaking outward.
//
// # Usage
//
// [New] builds an [Adapter] from [Options]; it implements
// [github.com/sxh-io/sxh/internal/providers.Provider] and is registered by
// the daemon for the "anthropic" provider type (see docs/configuration.md
// and docs/providers.md). Options.Name defaults to "anthropic", BaseURL to
// https://api.anthropic.com (a trailing slash is trimmed), Version (the
// anthropic-version header) to "2023-06-01", and Model is the default model
// when a request names none. The key, when set, is sent in the x-api-key
// header.
//
//	p := anthropic.New(anthropic.Options{
//		APIKey: os.Getenv("ANTHROPIC_API_KEY"),
//		Model:  "claude-sonnet-5-5",
//	})
//	stream, err := p.CreateResponse(ctx, providers.Request{ /* ... */ })
//
// # Wire behaviour
//
// CreateResponse POSTs to {BaseURL}/v1/messages?beta=true with stream:true
// and Claude Code's beta set (betas.go).
// MaxTokens defaults to the model's default output limit
// (providers.ModelOutputLimit) when the request leaves it unset (the API
// requires it; the agent loop always sets it). The system prompt goes in the top-level "system" field and
// system-role messages are skipped; text, tool_use and tool_result blocks
// map one-to-one, a message holding a ToolResultBlock is sent with role
// "user" (Anthropic carries tool results in user turns), nil tool input
// becomes {} and a tool without a schema gets {"type":"object"}. Messages
// that end up with no content blocks are dropped.
//
// The stream consumes the named SSE events: message_start (input tokens),
// content_block_start (registers a tool_use block by index),
// content_block_delta with text_delta (emitted as EventDelta) and
// input_json_delta (accumulated per block), message_delta (output tokens)
// and message_stop. It completes on message_stop or end of stream with one
// EventMessageComplete holding the text block, then the tool_use blocks in
// index order (input that is empty or invalid JSON becomes "{}"), with the
// usage. Afterwards Next returns
// [github.com/sxh-io/sxh/internal/providers.ErrStreamClosed].
//
// # Errors
//
// Transport failures and non-200 responses are normalised with
// [github.com/sxh-io/sxh/internal/providers.Classify]; the error message
// for HTTP errors is a sanitised 512-byte excerpt of the response body.
// SSE "error" events and undecodable events surface as EventError (also
// returned as the error from Next).
//
// # Concurrency and limits
//
// An [Adapter] holds only immutable configuration and an *http.Client and
// is safe for concurrent use. Each stream must be consumed by one goroutine
// and closed by the caller. A positive Options.Timeout replaces
// Options.Client with a new client using that timeout; since
// http.Client.Timeout includes reading the response body it bounds the
// whole stream.
package anthropic
