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

## Refusals and fallbacks by agent state (probe 2026-12-13, second run)

`refusals.txt` holds the Skill tool results of eight `-p` runs against a
scripted stand-in for the Messages API (the model's report is
`STUB-TEXT`), with a throw-away config folder and a plugin loaded with
`--plugin-dir`.

- A plugin's skill whose `agent:` names an agent of its own plugin
  (`kit:auditor`) that is not loaded is refused (`is_error`): `Skill
  kit:forky did not run: it needs its plugin's agent 'kit:auditor', which
  is not loaded, and it won't fall back to another agent. Run
  /reload-plugins. …`.
- Every other agent that is not loaded is replaced by `general-purpose`
  with the NOTE: a user's agent whose file does not parse or lacks a
  description, and a plugin skill's agent named without the plugin
  prefix.
- Claude Code loads a plugin's agent files leniently: a file with an
  unclosed YAML value, without frontmatter or without description is
  listed and runs. A plugin agent file deleted or rewritten after startup
  still runs (the definition was read at startup).
- The refusals "the definition of its agent '<x>' is invalid. Fix it and
  start a new session." and "its agent did not load from its plugin" were
  not reached: they are for a plugin agent whose definition is read when
  first used (bundle 2.1.337 `Kut`: `loadDefinition`), a state these
  probes do not produce. `--agents` with an invalid definition stops the
  start (`Error: Invalid --agents configuration:`).

sxh: `forkRefusal` in `internal/extensions/module/skills.go`; test
`TestSkillForkRefusals`. Since gap wave 3 W3-C sxh loads plugin agent
files leniently as Claude Code does (`internal/agents/definition.go`
ParsePluginDefinition; `TestParsePluginDefinitionLenient`), so only a
plugin agent file over the frontmatter limit gets the "definition … is
invalid" text.
