# Step down of a family alias, last_resort fallback (Claude Code 2.1.353)

Made 2026-12-20 with the parity harness (`tests/parity/cmd/parity-run`)
against the scripted stub, offline (`env -i`, a fresh home, a dummy key,
`ANTHROPIC_BASE_URL` on the stub; run `nf-proxy` used the harness's
proxy network, so the program believed it spoke to api.anthropic.com).
`runs.txt` has one entry per run: the scenario (flags, stub rules: a
rule refuses the requests whose model contains `model`), the model and
HTTP status of each Messages request in order (`:nostream` for a
non-streaming one), the `system/model_fallback` lines and the results.
Session ids and uuids are replaced by placeholders.

What the runs show (rows D352-23, D352-24; the harness difference
`count[error]` of `errors/invalid.text`):

- A family alias steps down once when the newest model is refused:
  claude-opus-5-5 to claude-opus-5 (default, `opus`, `best`, `opus[1m]`,
  `opusplan`, settings `model: opus`), claude-sonnet-5-5 to
  claude-sonnet-5, claude-fable-5-2 to claude-fable-5-1; haiku has no
  step. An agent's `model: sonnet` (`--agent`, and the Agent tool's
  subagent) steps down too.
- No step for a model named by its id, nor for a family pinned with
  `ANTHROPIC_DEFAULT_<FAMILY>_MODEL`. One step only: when the previous
  model is refused too, the turn fails ("There's an issue with the
  selected model (claude-opus-5). … Run --model to pick a different
  model." in print mode). The next turn tries the newest model again.
- Triggers: HTTP 404 (`trigger: model_not_found`, "Switched to Opus 5
  because Opus 5.5 is not available"); any HTTP 403, and an HTTP 400 the
  program does not recognize after its four repair requests (both
  `trigger: last_resort`, "Switched to Opus 5 because Opus 5.5 returned
  an error that could not be retried (403 nope)"). Not 401, 413, 500, a
  credit balance 400 or a too-long prompt 400.
- `--fallback-model` (or `fallbackModel`) replaces the step down: 404
  switches to it, an unrecognized 400 switches after the repairs
  (`last_resort`), a 403 does not switch. A fallback model equal to the
  primary is dropped, and the step down applies.
- The 404 is retried once without streaming before the switch.
- stream-json writes `{"type":"system","subtype":"model_fallback",
  "uuid","trigger","original_model","fallback_model","content",
  "session_id","written_at"}` before the assistant message.

## After an answered turn (2026-12-21)

`after-an-answered-turn.txt`: harness `sdk` mode runs
(`--permission-prompt-tool stdio`, stream-json in and out) with two or
three user messages; the stub refuses claude-opus-5-5 only for the
messages that say "parity sdk bad" (`first-*`: from the first message;
`ok-then-*`: after a first message it answered; `fb-*`: with
`--fallback-model sonnet`).

- A last-resort step down (403, unrecognized 400) happens only while
  the newest model has not answered in the session. After it answered,
  a 403 is the turn's error after one request (`API Error: 403 nope`)
  and an unrecognized 400 after its four requests; no step down.
- A last-resort step down is remembered: the later turns go to the
  previous model without a request to the newest, and each writes the
  same `system/model_fallback` line again (same `content`).
- A 404 steps down in every turn, answered before or not, and each turn
  asks the newest model first.
- `--fallback-model`: the unrecognized 400 switches to the fallback also
  after the model answered, and every turn asks the primary first.
- In a later turn, the fourth repair request's note
  (`<system-reminder>\nToolSearch is no longer available. …\n</system-reminder>\n`)
  is the block before that turn's prompt in the last user message
  (harness run `sdk353/failed`).
