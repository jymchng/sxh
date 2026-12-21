# Non-streaming fallback (Claude Code 2.1.353)

Made 2026-12-21 with the parity harness
(`/var/tmp/.../parity-run -cc ~/.local/share/claude/versions/2.1.353
-scenarios <dir>`) against the scripted stub, offline (`env -i`, a fresh
home, a dummy key, `ANTHROPIC_BASE_URL` on the stub). The scenarios are
`ms.json`, `ms2.json`, `ms3.json` and `ms4.json` here (ms4 also set
`CLAUDE_CODE_MAX_RETRIES=4`, which `runs.txt` does not show) (stream-json mode, prompt
`parity ms: answer`); a stub rule with `"stream_error": true` answers a
streaming request with `message_start` then an SSE `error` event
(`{"type":"error","error":{"type":…,"message":…}}`) and a non-streaming
request with an empty message. `runs.txt` has one entry per run: the
rules (name, match, times, reply), each Messages request in order
(`rule:model:status`, `:nostream` for `"stream": false`, `max_tokens`,
the `x-stainless-timeout` header), the `api_retry`, `model_fallback` and
API error lines, and the result. Session ids and uuids are left out.

What the runs show:

- An error event in the stream of any type but `overloaded_error`
  (`api_error`, `invalid_request_error`, `rate_limit_error`,
  `not_found_error`): the same request again at once with
  `"stream": false`, `max_tokens` 64000 (the stream had 128000) and
  `x-stainless-timeout: 300` (600 for a stream); no `api_retry` line.
  Its answer is the turn's (ms/api-once, ms/invalid-once, ms2/rate-once).
- `overloaded_error` in the stream: retried as a stream (`api_retry`
  529 `overloaded`, attempts 1 and 2); the third overloaded stream in a
  row goes without streaming, on claude-opus-5-5 and claude-sonnet-5-5
  alike, with no "Repeated 529" failure (ms/ovl-always, ms2/sonnet-ovl).
  Each model call of the turn starts streaming again (ms/ovl-always:
  three streams then one request without streaming, twice).
- An HTTP 529 at the request itself: three requests, then
  `API Error: Repeated 529 Overloaded errors…` on claude-opus-5-5 from
  the default alias: no step down, no request without streaming
  (ms2/http529).
- The request without streaming: an HTTP 400 that names nothing is sent
  once more as it is, then is the turn's error (`API Error: 400 ns bad`,
  no step down; ms/both-fail, ms2/nsfail-once: 400 then 200 answers);
  an HTTP 500 is retried once (`api_retry` attempt 1, `max_retries` 1,
  also with `CLAUDE_CODE_MAX_RETRIES=2`), then is the turn's error
  (ms2/ns500).
- An HTTP 404 "Not Found" to the stream (a body that does not name the
  model): sent again without streaming; answered, no step down
  (ms/s404); refused again, the alias steps down as a last resort:
  `Switched to Opus 5 because Opus 5.5 returned an error that could not
  be retried (404 Not Found)`, the claude-opus-5 request streaming with
  its own default `max_tokens` 64000 (ms2/ns404). A 404 whose body names
  the model (`model: x`) steps down at once (capture model-step-down).
- `CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1`: an `api_error` in the
  stream is retried as a stream (`api_retry` with `error_status` null,
  `error` `unknown`, `max_retries` 2) (ms2/nofallback).
- With `--fallback-model claude-sonnet-5-5`: the third overloaded stream
  switches to the fallback model, which streams (`model_fallback`
  trigger `overloaded`, ms3/fb-ovl); a 500 of the request without
  streaming switches at once (trigger `server_error`, "Switched to
  Sonnet 5.5 due to high demand for Opus 5.5", ms3/fb-api); an HTTP 500
  to the stream switches at once too, with no retry (ms4/fb-500: one
  claude-opus-5-5 request, then claude-sonnet-5-5 streaming with 128000).

sxh: internal/providers/anthropic (nonstream.go, anthropic.go),
internal/runtime/agent/loop.go (callProvider), internal/providers
(fallback.go: 404 classification, SwitchesAt, SwitchNow, a step down is
no fallback for overloads, fallbackMaxTokens). Tests:
TestNonStreamingRequest, TestStreamErrorMarksNonStreamingFallback,
TestStream404RetriedWithoutStreaming, TestStream404NamingTheModel,
TestNonStreamingUnrecognized400 (anthropic);
TestStreamFailureFallsBackToNonStreaming,
TestNonStreamingFallbackWithFallbackModel,
TestStepDownGivesUpOnRepeated529 (agent); TestStepDownIgnoresOverloads,
TestWithFallbackUnavailableModel (providers).
