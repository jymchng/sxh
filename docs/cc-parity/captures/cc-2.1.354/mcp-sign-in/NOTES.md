# mcp login: no terminal, and a web page for an answer (D354-67, D354-68)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

`sign-in-server.py` is an MCP server that needs a sign-in; the first part of
its path says how client registration answers (`html403`: HTTP 403 with an
HTML page). `login.txt`: `claude mcp login <server>` without a terminal,
`mcp list`, `mcp get`, then the login in a pseudo-terminal.

- Without a terminal only the refusal is printed (`… this isn't an
  interactive terminal. …`), not `Starting authentication`, and no request
  is made: the stored sign-in stays.
- An HTML page, by its content type or its first bytes: `Sign-in unavailable
  (HTTP 403). Check your proxy or firewall, or ask the server's owner.`
  (also 401, 404); `…, or try again later.` for 429, 500, 502; with status
  200 `Sign-in returned a web page. Check your proxy, and the URL and any
  API key in this server's config.`
- Anything else: `Dynamic Client Registration rejected (HTTP 403): <body>`.
- The command puts `SDK auth failed: ` in front of all of them.
- A web page from the token endpoint is still shown raw (`Invalid OAuth
  error response: … Raw body: <!DOCTYPE html>…`); sxh gives it the texts
  above.
