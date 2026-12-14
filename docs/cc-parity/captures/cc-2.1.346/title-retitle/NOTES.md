# Re-titling a session that has a title (D345-30, `<current_title>`)

Taken 2026-12-13 with Claude Code 2.1.346, `env -i` and a throw-away
copy of the onboarded template home, a scripted recording stub on a local
port (dummy key; it answers a title request with `{"title":"Stub title
<n>"}`), `claude -p --input-format stream-json --output-format
stream-json --verbose`.

The 2.1.346 binary holds the paragraph "When <current_title> is given,
the session already has that name, and the test is recognition, not
polish: …" and the user-text pieces `<current_title>` /
`</current_title>`. The 2.1.337 code has no such paragraph. The SDK
control request `generate_session_title` gains a `from_reply` field in
2.1.346 (errors `generate_session_title: send from_reply without
persist`; 2.1.337 has `description must be a string` and `persist must
be a boolean` only), next to the string "Could not read the messages
from before a compaction:". So the re-title path is the host's
`generate_session_title` with `from_reply`.

- `s1.input.jsonl`, `s2.input.jsonl`: what was written to stdin.
- `s1.control.jsonl`, `s2.control.jsonl`: the control requests and their
  responses.
- `title-requests.txt`: every request the stub received.

## Findings

- A `-p` stream-json session makes no automatic title request (as
  2.1.339, PROMPT-19).
- `generate_session_title` with `persist: true` makes one title request
  (`<session>` + the description) and stores the title; a second one
  with `persist: true` after more messages answers the stored title
  with no request.
- `persist: false` makes a request every time, with no
  `<current_title>`.
- `from_reply: true` with `persist: true` is refused (`send from_reply
  without persist`). With `persist` false or absent it answers
  `{"title": null}` and makes no request, also after more turns.
- No request carried `<current_title>` or the re-title paragraph. With
  the earlier terminal probe ([../title](../title/NOTES.md): nine more
  messages, a `/compact` and a `--continue`), Claude Code 2.1.346 with
  default flags never re-titles a session: the path stands behind
  Anthropic's feature flags, as the work-safe paragraph does.
