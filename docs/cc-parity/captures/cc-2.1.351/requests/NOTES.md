# Requests to the model, Claude Code 2.1.346 to 2.1.351, and sxh (2026-12-17)

Rows: [../../../diff-2.1.346-2.1.351.md](../../../diff-2.1.346-2.1.351.md#what-the-model-is-sent-live-request-captures) (W-01 to W-20).

How they were made: the linux-x64 binary of the named version, `env -i`
with HOME and CLAUDE_CONFIG_DIR on a fresh scratch home (onboarded
`.claude.json`, nothing else), the working folder `/tmp/cc351-wire/proj`
(not a git repository, one file `a.txt`), `ANTHROPIC_BASE_URL` on a local
recording stub of the Messages API, a dummy API key,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, a dead `HTTPS_PROXY` with
`NO_PROXY=127.0.0.1,localhost` (without NO_PROXY 2.1.351 sends its API
call into the dead proxy). Never logged in. One Claude Code process at a
time. The stub answers `hi`, or, when the prompt holds a marker, with
canned tool calls (Read of a.txt, `ls`, `touch …`, Read outside the
folder; a ToolSearch `select:` of the eleven deferred tools; `sleep 30`
with `timeout: 4000` and `sleep 30 && echo ok`; `echo start; sleep 6;
echo z` with `timeout: 2000`), and `done` after tool results. Terminal
sessions (`i-*`) ran in tmux on a private socket, 110x40, prompt
`say hi`; they open in auto mode. sxh (`*-sxh-dev.json`) is dev 1eadb1b8
of this repository, built and run the same way (`~/.sxh.json`,
XDG_RUNTIME_DIR in the scratch folder).

The `*.json` files are one recorded request each, shortened and
scrubbed: texts over 400 characters are cut ("… [N characters in all]"),
`tools` lists names only, uuids are zeros, the device id is 64 `d`,
other 32-digit ids are `a`, keys are masked. `body_keys` is the body's
key order as sent. The `*.diff` files compare normalised full requests
(headers, body keys, every system block, message and tool description
and schema in full).

| File | What |
|---|---|
| `p-hi-2.1.346.json`, `p-hi-2.1.351.json`, `p-hi-sxh-dev.json` | `-p "say hi"` |
| `p-346-vs-351.diff` | full `-p` request after a ToolSearch of all deferred tools, 346 vs 351: only the Read (W-01, 347), Workflow (W-02, 348) and Bash (W-04, 349) texts change |
| `p-351-vs-sxh.diff` | the same request, 2.1.351 vs sxh: every text difference (W-03, W-06, W-11, W-12, W-19, W-20, …) |
| `p-tool-results-2.1.351.json` | tool results: Read with line numbers, `ls`, the `touch` refusal, the outside-read refusal (W-13); 346 identical |
| `p-toolsearch-2.1.351.json` | ToolSearch result as `tool_reference` blocks plus `Tool loaded.` (W-11) |
| `p-sleep-2.1.346.json`, `p-sleep-2.1.351.json`, `p-sleep-sxh-dev.json` | long foreground sleep: Blocked in 346 (and 348) and sxh, run in 351 (W-05) |
| `p-moved-to-background-2.1.351.json`, `p-moved-to-background-sxh-dev.json` | a command moved to the background and its late notice (W-14, W-15) |
| `p-memory-2.1.346.json`, `p-memory-2.1.351.json`, `p-memory-346-vs-351.diff` | project CLAUDE.md and a two-line auto-memory MEMORY.md: own `Auto-memory is shown below.` block with `> ` prefixes from 2.1.348 (W-07; 347 = 346) |
| `i-hi-2.1.346.json`, `i-hi-2.1.351.json`, `i-346-vs-351.diff` | terminal session: McpTaskCheck deferred with a hint (W-08, 347), safeguards `text_provenance` (W-09, 347), code-review description (W-10, 348), plus the three `-p` text changes |

Attribution was settled with the same captures of 2.1.347, 2.1.348 and
2.1.349 (not kept): 2.1.349 and 2.1.351 sent identical requests.
