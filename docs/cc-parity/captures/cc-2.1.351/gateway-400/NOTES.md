# Unexplained 400s and per-turn refusals behind a gateway (D347-32, D347-64)

Claude Code 2.1.351, Linux, 2026-12-17, offline: the parity stub
(tests/parity/cmd/parity-stub) as ANTHROPIC_BASE_URL, scratch HOME and
CLAUDE_CONFIG_DIR, `claude -p --input-format stream-json --output-format
stream-json --verbose` fed two user messages ("parity heal: first turn",
"second turn please"). The stub answered the first `times` requests of the
turn with HTTP 400 `invalid_request_error`, then a text.

## Unexplained 400 ("messages.1: something odd happened")

Requests (status, context_management, thinking, betas):

times 1 (the same request once more answers):

    0 400 cm  adaptive+display  claude-code,interleaved-thinking,context-management,per-turn-control,mid-conversation-tool-changes,thinking-token-count,advanced-tool-use,effort,thinking-display-updates
    1 200 (same)
    2 200 turn 2: (same, whole)

times 2 (the second heal answers):

    0 400 whole
    1 400 whole
    2 200 -   adaptive          claude-code,interleaved-thinking,per-turn-control,mid-conversation-tool-changes,advanced-tool-use,effort
    3 200 turn 2: as request 2 (no context_management, thinking-token-count, display)

times 3 (the last heal answers):

    0 400 whole; 1 400 whole; 2 400 without the optional features
    3 200 claude-code,interleaved-thinking,effort; 21 tools inline, no system message
    4 200 turn 2: as request 3

times 4 (every attempt fails): turn 1 is an error; turn 2 goes out whole.

So a heal that is answered stays for the conversation ("until /clear"),
one that fails is not remembered.

## Per-turn effort refused behind LiteLLM

Reply: 400 `litellm.BadRequestError: AnthropicException -
output_config.effort requires a model that supports per-turn effort`,
header `x-litellm-version: 1.80.0`, once:

    0 400 per-turn statements (system message output_config), per-turn-control beta
    1 200 without the per-turn statements and without per-turn-control
    2 200 turn 2: still without them

Bundle matcher: `messages\.\d+\.output_config: Extra inputs|requires a
model that supports per-turn effort`, log line "[per-turn-control] server
rejected the per-turn statements — resending without them".

sxh: internal/providers/anthropic/anthropic.go (Adapter.healed,
blindHeal.preset, refusesPerTurn); tests TestBlindHealRememberedUntilClear,
TestRefusesPerTurn.
