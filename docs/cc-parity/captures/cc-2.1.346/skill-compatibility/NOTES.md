# The `compatibility` frontmatter key in a local session (2.1.346)

Probe 2026-12-13, Claude Code 2.1.346, `-p` against a scripted stand-in
for the Messages API. The project skill `vpn` has
`compatibility: Needs the corporate VPN and the wikictl tool installed on
your computer.` (and `license`, `metadata`).

- `request-after-skill.messages.json`: the messages after the Skill call
  in the next request. The tool result is `Launching skill: vpn` and the
  skill content is `Base directory for this skill: …` and the body.
  There is **no `compatibility:` line and no note** about it, in the
  result, in the content or anywhere else in the request (searched every
  recorded request). The same holds with `CLAUDE_CODE_REMOTE=1`, and with
  `CLAUDE_CODE_REMOTE=true CLAUDE_CODE_ENTRYPOINT=remote`.

The strings `compatibility: ` and "The result of this Skill call holds the
skill's `compatibility` line, which the skill's author wrote. …" are in the
2.1.346 binary (strings only, no readable code), so the line exists but a
session on the person's own computer does not get it. What turns it on
(a server flag, or a hosted session) could not be read.

sxh: the key is read and listed (`extensions.Skill.Compatibility`,
`skills.list` `compatibility`); the Skill result has no line, as probed.
