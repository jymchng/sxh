# Web fetch drawn as one tool call (D353-103)

How made: Claude Code 2.1.352 and 2.1.353 (linux-x64 native builds), offline and never signed in: `env -i`, a fresh HOME and CLAUDE_CONFIG_DIR under /var/tmp/cc353/t353b, a dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL set to the parity stub (tests/parity/cmd/parity-stub) with the scripted replies in stub-script.json where present, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, a dead HTTPS_PROXY with NO_PROXY=127.0.0.1,localhost. Interactive captures: tmux on a private socket (`tmux -S`), 120x45 unless the file name gives a width, `capture-pane -e -p` (.ansi keeps the colours and OSC 8 links). Date: 2026-12-20/21. Paths in the files are the scratch folders; no home path, host name, key or e-mail address.

CLAUDE_CODE_WEB_FETCH_AGENT=1, default mode with allow rules, scripted `Agent{subagent_type:"web-fetch"}` for a page on a local http.server. mid/mid2: while the fetch runs; end: after it. 2.1.352 shows the agent panel rows (`● main` / `◯ web-fetch …`) under the prompt; 2.1.353 does not. The fetch itself failed offline (`Not fetched`) in both.

## A fetch that succeeds, and two pages (implementer d2, 2026-12-21)

Same way, with user settings `{"skipWebFetchPreflight":true,"permissions":{"defaultMode":"default","allow":["Agent","WebFetch"]}}`,
a local HTTPS page (WebFetch upgrades http to https; a self-signed certificate given with NODE_EXTRA_CA_CERTS)
and the port 18591 in the script.

- `wf-ok-end-2.1.353.ansi|.txt`: the page came: `● Fetch(http://127.0.0.1:18591/x.html)` / `⎿  Received 31 bytes`
  (`Received ` plain, the size bold). 31 bytes is the length of the agent's report (`The page says the answer
  is 42.`), not of the page (30 characters).
- `wf-ok-ctrlo-2.1.353.txt`: ctrl+o on a run whose fetch failed (plain http server): `● Fetch(Read probe page)`
  (the call's description), then the agent's rows: `Prompt:`, its `Fetch(url: …, prompt: …)` call, the error,
  `Response:` and `Done (1 tool use · 110 tokens · 7s)`. The normal view of that run: `⎿  Not fetched`, dim.
- `wf-two-end-2.1.353.ansi|.txt`, `stub-script-two-pages.json`: the prompt names two addresses and the agent
  fetches both; the second answers 404. Header: the first address of the prompt. Result: `⎿  1 of 2 pages not
  fetched`, dim.
