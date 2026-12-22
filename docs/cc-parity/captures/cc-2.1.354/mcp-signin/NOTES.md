# MCP sign-in from the authenticate tool: the browser finishes it (D354-127)

Changelog 2.1.354: "Changed MCP sign-ins that Claude starts to finish
from your browser again, without the second question in Claude Code that
2.1.353 added". The 2.1.353 captures are in
[cc-2.1.353/mcp-signin-confirm](../../cc-2.1.353/mcp-signin-confirm/NOTES.md).

## How it was made

2026-12-22, offline, with the parity runner (`tests/parity`, scripted
Messages API stand-in, new home, no login), Claude Code 2.1.354 in tmux
(120 columns).

- The OAuth and MCP server `oauth-mcp-server.py` and the browser
  `browser.py` are those of the 2.1.353 capture. For "refused by the
  server" its `/authorize` redirects with `error=access_denied`.
- `scenarios.py` writes the scenarios. `osdef`, `osdont`, `osauto`,
  `osplan`: the model calls `authenticate`, the browser opens the link,
  then the prompt `second try` calls the server's own tool. `oscomp`
  calls `authenticate` twice.
- `osw*`, `ox*` (no browser): `callback-proxy.py` stands between Claude
  Code and the Messages API; it opens the link, does not follow the
  redirect, and puts the redirect's URL in the scripted call of
  `complete_authentication`, as a person on another machine would paste it.
- `osp`, `osdk`: `-p` with stream-json output, and the SDK protocol with
  `--permission-prompt-tool stdio`.

Files: `tool-results.txt` (every call and result, by run),
`screens-browser.txt`, `screens-paste.txt`, `callback-pages.txt` (styles
and drawing cut). The home path is a same-length placeholder.

## What they show

- **The browser step finishes the sign-in.** `authenticate` answers
  `… Once they complete the flow, the server's tools will become available
  automatically. …`; at the redirect the page says `Authentication
  successful`, Claude Code exchanges the code (`POST /token`) and
  connects. No question and no notice row; the `needs authentication`
  notice goes. The same in default, plan, auto and dontAsk mode. A second
  call within three minutes hands out the same link (`A sign-in for osrv
  that started earlier is still in progress, …`).
- **A pasted URL is approved by a person.** `complete_authentication` asks
  with `No` selected, then `Yes`, no numbers and no rule, also in
  bypassPermissions, auto and plan mode and with an allow rule for the
  tool. Yes finishes the sign-in (`Authentication complete for osrv. The
  server's tools should now be available.`); No stops the turn. A URL
  without a code, or with another state, is refused before the question.
  2.1.337's source has the same (`requiresUserInteraction`,
  `suppressesAlwaysAllowRule`, `defaultToNo`), so this is older than
  2.1.353; the line `Finishes signing in to osrv.` came with 2.1.353.
- **A session that cannot ask** (dontAsk mode,
  `permissions.denyInsteadOfPrompting`) starts the sign-in, but takes no
  pasted URL: both tools say so and name `/mcp`, over SSH too.
- **`-p`** offers no sign-in tools, as in 2.1.352 and 2.1.353.
- The page's title is `Claude Code` in both outcomes; the successful page
  closes itself after 1.5 s.

2.1.353's texts (`and answer the question Claude Code then shows`, `This
session can't finish a sign-in for`, `Claude Code got another sign-in
before this one`) are still in the string tables of 2.1.354 and 2.1.355.
No probe reached them; what would turn them on is not known (the code is
bytecode). The colours of the card were not captured.
