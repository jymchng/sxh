# Provider integration guide

Providers adapt external model APIs onto the neutral interface in
`internal/providers`. Nothing provider-specific may leak into domain or
protocol code. **(PRD normative)**

## Interface

```go
type Provider interface {
    Name() string
    Models() []string
    CreateResponse(ctx context.Context, req Request) (Stream, error)
}
```

`Request` carries the model, system prompt, neutral messages
(`TextBlock`, `ToolUseBlock`, `ToolResultBlock`), tool definitions and
sampling parameters. `Stream` yields `EventDelta` (text chunks),
`EventMessageComplete` (final message + usage) or `EventError`
(normalised failure) and ends with `ErrStreamClosed`.

## Error model

All failures map to `providers.Error{Provider, Kind, StatusCode,
Retryable}`. Classification (`providers.Classify`):

| Condition | Kind | Retryable |
|---|---|---|
| `context.Canceled` | cancelled | no |
| deadline exceeded | timeout | yes |
| 401/403 | auth | no |
| 429 | rate_limit | yes |
| 408 | timeout | yes |
| other 4xx | bad_request | no |
| 5xx | server | yes |
| transport errors | network | yes |

The agent loop retries **only retryable** kinds (`RetryAttempts`,
`RetryBackoff`); auth and bad requests fail the turn immediately. Error
bodies are sanitised (truncated) so prompt content never leaks into logs.

## Built-in adapters

- **fake** (`internal/providers/fake`) — deterministic, scripted:
  `TextStep`, `ToolCallStep`, `ErrorStep`, `StreamInterruptStep`. Used by
  tests, the e2e suite and offline development. `SetSteps` reseeds the
  script at runtime.
- **openai** (`internal/providers/openai`) — `/chat/completions` with
  `stream:true` + `stream_options.include_usage`; accumulates tool-call
  argument deltas; terminates on `[DONE]` or EOF (usage may arrive after
  `finish_reason`).
- **anthropic** (`internal/providers/anthropic`) — `/v1/messages` SSE;
  maps `content_block_delta` (`text_delta`, `input_json_delta`),
  `message_start/delta` usage and `tool_use` blocks; tool results are
  sent as user-turn `tool_result` blocks.

Both adapters are covered by httptest fixture suites (SSE transcripts,
error statuses, cancellation) — no external keys required.

## Adding a provider

1. Create `internal/providers/<name>/<name>.go` implementing
   `providers.Provider` (reuse `providers.NewSSE` for event streams).
2. Map errors through `providers.Classify` and `providers.Sanitize`.
3. Register in `application.buildProviders` and add the type to
   `config.Validate`'s accepted set.
4. Add adapter tests against an `httptest` fixture server (streaming,
   tool calls, usage, error classification). Provider keys come from
   `api_key_env`; tests never read real credentials.
