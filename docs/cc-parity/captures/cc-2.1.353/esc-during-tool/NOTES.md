# Esc while a tool call runs, Claude Code 2.1.351 and 2.1.352 (D352-18)

Made 2026-12-20, offline: each version in tmux (`tmux -S <private socket>`,
110x40), `env -i`, scratch HOME and CLAUDE_CONFIG_DIR (onboarded
`.claude.json`, folder trusted, project settings `permissions.allow:
["Bash"]`), dummy API key, `ANTHROPIC_BASE_URL` on tests/parity's stub,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, dead `HTTPS_PROXY` with
`NO_PROXY=127.0.0.1,localhost`. The stub answers the prompt `runwrite` with
a Bash call `echo started > started.txt; sleep 25; echo end > end.txt`. Esc
was pressed 7 s after the prompt (the command had started: `started.txt`
exists), then the prompt `next` was sent; the request of `next` is what the
model sees.

Screen, both versions (`01-cc-2.1.352-screen.txt`):

```
❯ runwrite

  No result recorded for 1 call
  ⎿  $ echo started > started.txt; sleep 25; echo end > end.txt
  ⎿  Interrupted · What should Claude do instead?
```

Request of `next`, last user message (three blocks):

- 2.1.351: `tool_result` (is_error) `The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). STOP what you are doing and wait for the user to tell you how to proceed.`; text `[Request interrupted by user for tool use]\n`; text `next`.
- 2.1.352: the same three blocks, and the tool_result's text goes on, after one space: `Correction to the text above: this call was stopped while running, not refused before it ran. It may have run in part or in full, and its changes may have been written. No permission prompt was involved. Work it started elsewhere (a remote command, a background process) may still be running, so check before starting the same work again. The instruction to stop and wait still stands.`

The correction sentence is in the 2.1.351 string table too (2 copies in
each bundle); 2.1.352 is the first version that sends it here.
