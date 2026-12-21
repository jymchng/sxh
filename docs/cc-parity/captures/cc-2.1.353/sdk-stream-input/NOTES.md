# stream-json input: failed turns and empty messages (Claude Code 2.1.353)

Made 2026-12-21, offline against local stubs.

- A turn that fails with an API error (HTTP 400, 401; harness `sdk`
  mode): its result is `subtype: success`, `is_error: true`; its
  `command_lifecycle` ends `cancelled` with `idle: true` (a turn that
  succeeds ends `completed`); the next user message runs; the exit
  status is 1 when the last turn failed.
- A user message with empty content (`"content": ""` and
  `"content": []`, piped to `claude -p --input-format stream-json
  --output-format stream-json --verbose` after an answered message):
  each runs a turn; its request ends with a user message whose text is
  `(no content)`, and the result is that turn's answer. A later
  `claude -p -c` request holds every message, the `(no content)` ones
  included (2.1.352: "-p --input-format stream-json failing with 'This
  model does not support assistant message prefill' when a user message
  with empty content followed a reply").
- After a background Bash job's report turn, `claude -p -c` also holds
  the whole conversation.
