# MCP sign-in from the authenticate tool: the question after the browser (D353-98)

Changelog 2.1.353: an MCP sign-in started from a link Claude gives is
confirmed by the person after the browser step, with No selected; sessions
that cannot ask are sent to `/mcp`.

## How it was made

Offline, with the parity runner (`tests/parity`, scripted Messages API
stand-in, fresh home, no log-in), Claude Code 2.1.353 in tmux (120
columns), `--permission-mode default`, and:

- `oauth-mcp-server.py <port> <log>`: a local MCP server (streamable HTTP,
  one tool `hello`) behind a toy OAuth server on 127.0.0.1 (401 with
  `WWW-Authenticate`, the two `.well-known` documents, `/register`,
  `/authorize` that redirects at once with `code-123`, `/token`). It is
  the project's `.mcp.json` server `osrv` (`enableAllProjectMcpServers`).
- `browser.py`: plays the browser: it waits for the authorize URL in the
  stand-in's recorded requests (the tool result), then opens it and
  follows the redirect to Claude Code's `http://localhost:<port>/callback`.
- `scenario-no.json`: the model calls `mcp__osrv__authenticate`, says
  "Open the link please."; when the question shows, Enter (the variants:
  Up then Enter for Yes, Escape); then the prompt `second try`, where the
  model calls the tool again.
- `scenario-dontask.json`: the same with `--permission-mode dontAsk`.
- `scenario-print.json`: `-p` (2.1.352 and 2.1.353).

Files: `screens-os{no,yes,esc,dont}.txt` (the screens `asked`, `dialog`,
`answered`, `second`), `tool-results-*.txt` (the tool results as the next
request carried them), `callback-page-*.txt` (the text of the page the
browser got), `server-log-*.txt` (the server's requests, cut to 160
characters a line).

## What they show (2.1.353)

- The tool's answer in a session that can ask: `Ask the user to open this
  URL in their browser to authorize the osrv MCP server:\n\n<url>\n\nOnce
  they complete the flow and answer the question Claude Code then shows,
  the server's tools will become available automatically.\n\nIf the
  browser shows a connection error on the redirect page, ask the user to
  paste the full URL from the address bar and call
  `mcp__osrv__complete_authentication` with it.`
- The page the browser gets at the redirect, at once (before any answer):
  title `Claude Code`, heading `Return to Claude Code`, text `Answer the
  question there now to finish signing in. It closes after 5 minutes.`
- The question is a permission card, not a form (screens-osno.txt,
  `dialog`). It shows while the session is idle:

      Tool use
      osrv — Finish Signing In Tool: (MCP)
      ╌╌╌
      server: "http://127.0.0.1:18931"
      ╌╌╌
      About the osrv — Finish Signing In Tool:
      │ Finishes signing in to osrv.
      │ Finish signing in to osrv? Choose Yes only if you just signed in to osrv in your browser and it then said “Return to
      │ Claude Code”. If you didn't sign in, or it showed an error, choose No, because someone else may be trying to
      │ connect osrv to their account.
      Do you want to proceed?
        1. Yes
      ❯ 2. No
      esc to cancel

  `server:` is the origin of the server's URL. No is selected.
- No (Enter) and Escape alike: the transcript gets the notice row
  `∷ The sign-in to osrv didn't finish. Run /mcp to sign in.`; the
  authorization code is never exchanged (server-log-osno.txt has no
  `POST /token`); the `needs authentication` notice stays. The tool, called
  again in the session, starts nothing and answers `The user turned down
  signing in to osrv in this session. Don't start another sign-in. If they
  want to sign in, ask them to run /mcp in this session's terminal.`
- Yes: `POST /token`, the server connects, the notice row
  `∷ Signed in to osrv.`, and the sign-in tools are gone
  (`No such tool available: mcp__osrv__authenticate` for a later call).
- `--permission-mode dontAsk` (a session that cannot ask): the tool starts
  no sign-in (no `/register`, no link) and answers `This session can't
  finish a sign-in for osrv. Ask the user to run /mcp in this session's
  terminal, or `claude mcp login osrv` in their own terminal, and sign in
  there.`, each time.
- `-p`: the sign-in tools are not offered at all, in 2.1.352 and 2.1.353
  alike (`No such tool available: mcp__osrv__authenticate`; the init
  message lists the server as `needs-auth`).

Not captured: two sign-ins at once (`Claude Code got another sign-in
before this one, so it stopped both …`), the five minutes without an
answer (`The sign-in stopped because nobody answered the question in
Claude Code within 5 minutes.`), a second tool call while the question is
open (`The sign-in for <server> is waiting for the user's answer in Claude
Code. Ask them to answer the question there, and do not start another
sign-in.`: composed from the string table), and a sign-in started in
`/mcp`.
