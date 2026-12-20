# Claude Code 2.1.353 and sxh: `/btw` side by side (OWN-092)

Probe of 2026-12-20 (agent btw). Claude Code 2.1.353 and sxh (branch
`worktree-agent-btw` before its changes, v0.1.108) ran offline in tmux
(`tmux -S <private socket>`, `capture-pane -e`), at 120×40 and 80×24,
each with a scratch HOME under `/var/tmp/btwp/r/<run>/home` (not a real
home), `CLAUDE_CONFIG_DIR` in it, a dummy API key, the parity stub
(`tests/parity/cmd/parity-stub`) as `ANTHROPIC_BASE_URL` with
`stub-script.json`, `HTTPS_PROXY` to a dead local port and
`NO_PROXY=127.0.0.1,localhost`. The same keys were sent to both
programs. 2.1.351 and 2.1.352 ran the same script once more, to see what
changed between the three versions. Paths under `/var/tmp/btwp` are
scratch paths; no capture holds a home path, a host name, a key or an
e-mail address.

The stub answers by a word of the question: `codeword` a Markdown
answer (heading, bold, italic, inline code, a list, a Go code block, a
table), `longlist` 40 paragraphs, `failme` HTTP 400, `emptyq` an empty
text, `usetool` a `Read` tool call, `overload` HTTP 529 (a few times),
`slowq` a text streamed in 30-byte pieces 1.5 s apart, `slowmain` a main
turn that takes 25 s.

| File | What |
|---|---|
| cc-120-idle-answer.ansi, cc-80-first-answer.ansi | the pane with the Markdown answer: bold, italic, highlighted code at the answer's indent, the table as a box |
| sx-before-120-idle-answer.ansi, sx-before-80-first-answer.ansi | sxh before: `**bold**` shown plain, `*emphasis*` with its stars, the code block dim and indented 2 more, the table as typed |
| cc-120-long-top.ansi, cc-120-long-scrolled.ansi | a long answer, then ↓ and PgDn: `↑`/`↓` in the last column; the `▔` rule right under the conversation's last row |
| sx-before-120-long-top.ansi | sxh before: a blank row between the conversation's last row and the rule |
| cc-120-model-pane-rule.ansi, sx-before-120-model-pane-rule.ansi | the same row for the `/model` pane: no blank row in Claude Code, one in sxh |
| cc-120-browse-tab.ansi, cc-120-copied.ansi | Tab browses the earlier question; `c`: `Copied to clipboard` |
| cc-120-error.ansi, sx-before-120-error.ansi | a 400: Claude Code's answer is `(API error: 400 stub says no)` in the terminal's colour, with `c to copy` and no `f to fork`; sxh showed `Side question failed: internal error: …` in the error colour |
| cc-120-empty.ansi, sx-before-120-empty.ansi | an empty reply: `✘ No response received`, both in the error colour (211); sxh showed it dim, without `✘` |
| cc-120-tool-call.ansi, cc-2.1.351-tool-call.ansi, cc-2.1.352-tool-call.ansi, sx-before-120-tool-call.ansi | a reply that is a tool call: 2.1.352 and 2.1.353 `(Side questions can't run tools. Claude tried to call Read instead of answering directly. Try rephrasing or ask in the main conversation.)`; 2.1.351 `(The model tried to call Read instead of answering directly. Try rephrasing or ask in the main conversation.)`; sxh `No response received` |
| cc-120-retry.ansi, sx-120-retry.ansi | a 529: `* API overloaded · retrying in 1s · attempt 2/10` (glyph and label 220, the rest 248); the same in sxh |
| cc-120-stream-1…4.ansi, sx-before-120-stream-1…4.ansi | a slowly streamed answer, 1.6 s apart: Claude Code keeps `Answering…` (glyph 231, label in the terminal's colour) until the whole answer is there; sxh showed the text as it came, with a dim glyph row |
| cc-120-midturn.ansi | a side question while the main turn runs: spinner and tip rows right above the rule |
| cc-120-midturn-turn-ended.ansi, sx-before-120-midturn-turn-ended.ansi | the pane after the main turn ended under it |
| cc-120-fork-midturn-forking.ansi, cc-120-fork-midturn-notice.ansi, sx-before-120-fork-midturn.ansi | `f` on a question asked while a turn ran (the turn had ended): `Forking…`, then a dim notice on the notifications row, `⑂ forked what-is-the (5bb7)`, and no record in the conversation (no request of the session carries it); the agent row says `what-is-the  what is the codeword`. sxh recorded `❯ /btw` / `⎿ ⑂ forked what is the codeword (b6d9)`; its row said `fork` |
| cc-120-fork-idle-record.ansi | `f` on a question asked while idle: the record `❯ /btw what is the codeword` / `⎿ ⑂ forked what-is-the (c9f8)` |
| cc-120-fork-while-turn-runs.ansi | `f` while the main turn still runs: the pane closes, the fork starts, the notice `⑂ forked what-is-the-2 (ce19)` (a second fork of the same name gets a number) |
| cc-80-slash-menu.ansi, cc-80-bare-usage.ansi | the `/` menu row (`Ask a side question without interrupting Claude`; sxh says "the model", a product-name difference) and bare `/btw`: `Usage: /btw <your question>` |
| cc-btw-request.json, sx-before-btw-request.json | the side question's request (system and tools shortened): Claude Code sends the conversation's request (thinking, output_config, context_management, safeguards, the betas with `fallback-credit` and without `afk-mode`) with a last user message of two blocks, the instruction block ending in a blank line and the question as typed |
| cc-btw-fork-request.json, sx-before-btw-fork-request.json | the fork's first request: directive, the side answer, then the pick-up reminder. Claude Code's fork has the parent's 13 tools and no hand-back reminder; sxh's has 9 tools, `SubagentHandback` and its reminder (not changed here: the agents' area) |
| stub-script.json | the stub's script |

Findings (Claude Code 2.1.353 unless said; the same in 2.1.351 and
2.1.352 except the tool-call text):

- Layout, widths, box height, scrolling keys (↑ ↓ Ctrl+P Ctrl+N PgUp
  PgDn Home End, the wheel), Tab / Shift+Tab / `[` / `]` browsing, `x`,
  `c`, Esc / Enter / Space, typed letters dropped, the footer texts and
  the retry row are as recorded for 2.1.341 (knowledge/14-tui.md); sxh
  matched all of them at 120×40 and 80×24.
- The answer is drawn by the Markdown component of the transcript.
- No partial answer is shown: `Answering…` until the answer is whole.
- A failed request, and a reply that is a tool call, become a text in
  brackets that can be copied but not forked and is not listed among the
  earlier questions; nor is an empty reply.
- The fork's name is the first three words of the question, lowercased,
  letters, digits and dashes only, at most 24 characters (`Why?? is 2+2
  = 4 in /tmp/x.go` → `why-is-22`, `internationalization considerations
  matter` → `internationalization-con`, `a` → `a`); its description is
  the question.
- A session whose only content is a local command's record (`/btw` →
  `Usage: …`) can fork a side question in Claude Code; sxh answered
  `Nothing to fork yet. Send a message first.` until there was a prompt
  or a reply.
- 2.1.352 and 2.1.353 hold a second instruction text ("You are a
  separate instance, answering beside the conversation above … you can
  read and search files in the working folders", in the bundle since
  2.1.347); the request captured offline uses the older text ("You have
  NO tools available"), so the newer one is behind a switch that is off
  here.
- Not part of `/btw`, seen on the way: 2.1.353's folder trust dialog
  says `Trust this folder?` / `Files here can run code without asking.`
  (2.1.351 and 2.1.352: `Accessing workspace:` …).

## After the change (2026-12-20)

`sx-after-*.ansi` are sxh built from this branch, driven by the same
keys as the `cc-*` captures of the same name (120×40: answer, err,
empty, tool, st1 = 2.5 s into a slow answer, forkidle, midfork; 80×24:
answer, fork). The plain text of each equals Claude Code's, except:
the spinner's frame and verb, the tip, the fork's id, `finished · 1s`
against `0s`, and one word of wrapping in the auto-mode notice above
the pane (not /btw). In colour, one difference is left in the answer:
the fenced Go block's `Println` is yellow in sxh and uncoloured in
Claude Code (the transcript's highlighter, the same as in the
conversation, not the pane).
The `/btw` request of that build has the same `anthropic-beta` header,
the same top-level keys (`context_management`, `max_tokens`, `messages`,
`metadata`, `model`, `output_config`, `safeguards`, `stream`, `system`,
`thinking`, `tools`), the same values of `thinking`, `output_config`,
`context_management` and `max_tokens`, 13 tools, and the same two text
blocks in the last user message as `cc-btw-request.json`.
