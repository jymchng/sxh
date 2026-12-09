# Transcript rows of Claude Code 2.1.339 (wave 3G)

`rows.jsonl` holds one row of each kind Claude Code 2.1.339 wrote to
`projects/<slug>/<session>.jsonl` in live runs on 2026-12-09: an
interactive session (prompts, a prompt queued behind a turn, Write and
Bash calls, `/rename`, `/compact`), with
SessionStart hooks (one failing, one answering `systemMessage`).
Long strings and lists are cut (`…(N chars)`, `…(N items)`); paths are
shortened to `/work`.

The runs were isolated: an empty `CLAUDE_CONFIG_DIR` and `HOME`,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `ANTHROPIC_BASE_URL` at a
local stand-in on 127.0.0.1 and `HTTPS_PROXY` at a closed local port. No
login, nothing sent to Anthropic.

What the rows show, and where sxh writes the same
(`internal/homestore/facts.go`, `requests.go`; `docs/protocol/storage.md`):

- A new file opens with the hook rows of SessionStart (`parentUuid:
  null`), then `last-prompt`, `mode`, `permission-mode`.
- `file-history-snapshot` precedes each prompt; `file-history-delta`
  follows a call that changed a file (`backupFileName: null` for a file
  the call created); `tools-used` precedes the first call of a tool.
- `queue-operation` `enqueue` (with `content`) and `dequeue` frame a
  prompt typed while a turn runs.
- After every turn the facts are written again: `last-prompt` (with
  `leafUuid`, the last row of the chain), `custom-title`, `ai-title`,
  `agent-name`, `mode`, `permission-mode`. `/rename` writes
  `custom-title` and `agent-name` together. `cost-state` is written at
  exit.
- `compact_boundary` has `parentUuid: null` and `logicalParentUuid`; the
  summary row hangs under it with `isCompactSummary` and
  `isVisibleInTranscriptOnly`.
- Request records: `api-request-route`, `api-request-shape`,
  `api-request-blob`, `api-request` (`base`, `keep`, `tail`); hashes are
  the SHA-256 of the JSON with sorted keys; assistant rows carry
  `requestRef`. The `prompt_snapshot` attachment holds the recorded
  system prompt.
- `atis-latch` (`{"atis": ""}`) appears after each turn; the bundle has
  no text that explains it. `continued-in` did not appear: it belongs to
  the hand-over of a session to a background process.
