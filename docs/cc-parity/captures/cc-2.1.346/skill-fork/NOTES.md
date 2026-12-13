# Forked skills: an agent that is not loaded, and the maxTurns stop (2.1.346)

Probe 2026-12-13, Claude Code 2.1.346, `-p --output-format stream-json
--verbose` against a scripted stand-in for the Messages API, throw-away
config folder. Session ids and agent ids are zeroed.

- `missing-agent.stream.json`: the skill's frontmatter says
  `context: fork` and `agent: nosuchagent`, and no such agent exists.
  The skill runs on `general-purpose`. The Skill result is
  `Skill "forkmissing" completed (forked execution).`, a blank line,
  `Result:`, then `NOTE: the agent 'nosuchagent' that this skill names is
  not loaded. The skill uses 'general-purpose' instead, with that agent's
  tools and instructions.` and the agent's report.
- `max-turns.stream.json`: the skill's agent has `maxTurns: 1` and the
  model answers its first request with a tool call. The Skill result's
  report is `NOTE: this agent stopped at its 1-turn limit before
  finishing. It was still calling tools and had produced no report.`
  The bundle has the other ending for an agent that had written text:
  `The text below is PARTIAL output; treat it as incomplete.`
  The result opens with `<tools-used-before-summary>Bash</tools-used-before-summary>`
  (`toolsUsedLine` of the tool's result: the tools the subagent called
  that the conversation's requests did not name yet).

sxh: the result format and the missing-agent note are in
`internal/extensions/module/skills.go` (forkedSkillResult,
agentNotLoaded); test `TestSkillForkResultAndMissingAgent`. The maxTurns
note is the subagent's own report (package P4, the agent loop).
