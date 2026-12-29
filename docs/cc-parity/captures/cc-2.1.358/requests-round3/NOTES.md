# Requests area, third round (Claude Code 2.1.358, 2026-12-28, OWN-122)

How each file was made. Claude Code ran with its own empty home and
`CLAUDE_CONFIG_DIR`, a dummy API key, a local stub (or a dead port) as
base URL and the proxy variables on a dead port, as `scripts/parity/run.sh`
does. No home paths, host names, keys or e-mail addresses: run folders
are written `<run>`, the scratch folder `<scratch>`.

- `model-notices-text.txt`, `model-notices-more.txt`: `claude -p hi --model <id>`
  with text output against a dead port, one id per `##` line; what
  follows is stderr before the connection error (nothing = no line).
- `model-notices-tui.txt`: the start screens of the parity runs
  `oddcli2/model-*-tui` (`--model` claude-3-5-haiku-20241022,
  claude-opus-4-5, claude-opus-4-1, claude-opus-5-7).
- `settings-model-unknown.txt`: user settings `{"model":"no-such-model"}`,
  `claude -p hi`, stderr.
- `rule-warnings.txt`: `claude -p hi` with deny, ask and allow rules of
  unknown tools and malformed rules in the user settings, in
  `--settings` and in `--disallowedTools`, text and json output; stderr.
- `settings-wrong-type.txt`: `--settings` as a file and as inline JSON,
  `{"cleanupPeriodDays":"x","permissions":{"deny":["Bash"]}}`, with
  `--output-format text` and `json`; stderr (the json runs print
  nothing).
- `retry-group.txt`: a local listener that answers every request with
  529; `CLAUDE_CODE_MAX_RETRIES=2 CLAUDE_CODE_RETRY_GROUP_HEADER=1
  claude -p hi`. One line per request received: the
  `anthropic-retry-group-id` header, `x-stainless-retry-count`, the
  model and the number of messages. The three tries carry one id.
- `chapters.txt`: parity runs `oddcli2/chapters-on` and `chapters-tui`
  (`CLAUDE_CODE_ENABLE_CHAPTERS=1`; the stub calls MarkChapter with a
  title and summary, with a title of more than 40 characters, and
  without a title).
- `budget-line.txt`: where the requests of `oddcli/budget-tiny` and
  `oddcli2/budget-big` hold the `USD budget:` line.
- `mcp-failed-notice.txt`: the notice in the first request of
  `oddcli/mcp-dead` (a command that does not exist),
  `oddcli2/mcp-dead-exit` (`false`) and `oddcli2/mcp-dead-http`
  (`http://127.0.0.1:9/mcp`).
- `at-mentions.txt`: the messages of the first request of the runs with
  `@file`, two files, `@folder`, and `@file` typed in the terminal.
