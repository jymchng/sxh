# Captures for the strings study of 2.1.351 to 2.1.353, 2026-12-20

Page: ../../../strings-2.1.351-2.1.353.md (rows S352-NN, S353-NN, O-NN).

How they were made: the linux-x64 binaries of 2.1.351, 2.1.352 and
2.1.353, each with a fresh scratch home (`HOME`, `CLAUDE_CONFIG_DIR`),
`ANTHROPIC_BASE_URL` on tests/parity's recording stub, a dummy API key,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_AUTOUPDATER=1`.
Never logged in. A `.flat` file is one request to the model, flattened
to one line per text (system blocks, tools, messages) so that two
versions diff line by line.

| File | What |
|---|---|
| p351.flat, p352.flat, p353.flat | the request of `-p` (default tools) |
| p-351-vs-352.diff, p-352-vs-353.diff | their differences |
| i351.flat, i352.flat, i353.flat | the first request of a terminal session (tmux, 110x40) |
| i-351-vs-352.diff, i-352-vs-353.diff | their differences |
| ts351.flat, ts353.flat | `-p` with ToolSearch answering every deferred tool (all definitions) |
| nt351.flat, nt353.flat, notools-351-vs-353.diff | `-p --tools ""`: the no-tools line of the environment section |
| ed1.flat, ed2.flat, ed353.flat | `-p` with `CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO=1`, `CLAUDE_CODE_DISABLE_CURRENT_DATE=1`, and neither |
| trust-2.1.351-110x40.txt, trust-2.1.353-110x40.txt | the trust dialog |
| slash-prompts/sl-<command>-<version>.msgs | the messages a slash command adds to the request (2.1.351 and 2.1.353) |

Paths are the scratch folder's; the account's home path and the host
name appear nowhere.
