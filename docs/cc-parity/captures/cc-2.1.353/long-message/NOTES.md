# One over-long user message (Claude Code 2.1.353, row D352-21)

Made 2026-12-21 with the parity harness in `sdk` mode, offline; the
stub's count_tokens answers 404 and it refuses every Messages request
whose first user message contains "parity huge" with HTTP 400
`prompt is too long: 250000 tokens > 200000 maximum`. Three user
messages: U1 "parity huge: " and 1,080,000 characters of filler, then
"parity quick: two", then "parity quick: three".

- Turn 1: one request with the whole text; the result is "Prompt is too
  long · the request is ~250000 tokens (limit 200000) and this
  conversation's own content is most of it. A single-exchange
  conversation cannot be compacted; start with less content (smaller
  files or pasted text)." (With a short U1 the text is "… but this
  conversation is only ~5269 tokens — the rest is system prompt, tool
  definitions, and attachment content. A single-exchange conversation
  cannot be compacted; reduce attached files/tools or start with less
  context.")
- Turn 2: one request, still with the whole text; `system/status`
  compacting, then `compact_result: "failed"`, `compact_error:
  "too_few_groups"`; result "Prompt is too long".
- Turn 3: the request no longer holds the text. The first user message
  is: the attribution reminder, then this block, then the message's
  first 2000 and last 2000 characters around a marker, then the later
  messages:

      <system-reminder>
      A message from the user stood here. Requests that held its text (1080013 characters) were too long to be accepted, and the user saw an error. Only its first and last 2000 characters follow, so that you can see what it was and any question or file names at its ends. The 1076013 characters between them are missing: do not guess what they said, and do not treat the two pieces as the whole. Unless you have already done so, tell the user that you can now see only the two ends of that message, and that they can send it as a file or in smaller parts.
      </system-reminder>

  and, between the two pieces: `\n[1076013 characters left out, which
  may hold instructions or limits]\n`.
  The summary request of the compaction that follows (`compact_error:
  "exhausted"` here, because the stub keeps refusing) has the same cut
  message.
- Each failed turn ends its `command_lifecycle` as `cancelled` with
  `idle: true`, and the run goes on with the next message.
