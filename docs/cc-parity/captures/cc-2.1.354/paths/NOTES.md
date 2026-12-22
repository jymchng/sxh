# Links and file rules on shell commands, file tools and @-mentions (OWN-105, 2026-12-22)

Claude Code 2.1.354 offline: a new `HOME` and `CLAUDE_CONFIG_DIR`, a dummy
API key, `ANTHROPIC_BASE_URL` on the parity stub, `HTTPS_PROXY` on a dead
port. The stub answers each request with the next tool call of a list;
`-p --input-format stream-json --permission-prompt-tool stdio` answers
every question with a denial. `B/w` is the project, `B/out` a folder beside
it. The home path is replaced by one of the same length.

Each line: `ASK` (a `can_use_tool` request, its `decision_reason`), `ERR`
(refused or failed, the result) or `RUN` (the result), the call, and what it
changed on disk. The project is set up again after a change; that races with
the next call now and then ("No such file or directory", or a `RUN` without
`CHANGED`: such lines show nothing about the permission check). In auto mode
"Auto mode could not evaluate this action" and "N consecutive actions were
blocked" mean that the call went to the classifier, which the stub does not
answer; an `ASK` with another reason went to the user directly. Settings with
`plain` runs (`-p` alone) show what the model is told.

- `links-commands.txt`: file commands through links, by mode and rule; also
  wildcards, `..`, options and brace expansions.
- `deny-rules.txt`: Read, Edit and Write deny and ask rules against shell
  commands and file tools.
- `file-tools.txt`: Read, Write and Edit through links.
- `mentions.txt`: @-mentions through links, with rules, in
  bypassPermissions, with an additional directory. A `None` target is a path
  named without making a link.
- `mention-names.txt`: which names of a link's target get the note about a
  secret, tried one by one.
