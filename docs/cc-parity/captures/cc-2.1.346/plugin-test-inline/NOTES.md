# `claude plugin test` with `test(name, { plugins })`

Taken 2026-12-13 with Claude Code 2.1.346, a throw-away HOME and no
network use (`claude plugin test <plugin>`).

- `register.ts`: the plugin under test (`tally`), which appends `+tally`
  to a tool result.
- `inline.test.ts`: five tests with inline plugins.
- `cc-plugin-test.txt`: the output (the plugin's path reads `<plugin>`).
  The two `Expected: "X"` / `"Y"` failures are deliberate: they print the
  value received.

## Findings

- Inline plugins load beside the plugin under test. Result of the chain
  with `beside` (tier left out, so `user`) and `org` (tier `prepend`):
  `core+beside+tally+org`. So an inline plugin of the same tier sits
  beneath the plugin under test, and `prepend` is outermost.
- Without `plugins` the plugin is alone: `core+tally`.
- An inline `register` is loaded from its source text: it closes over
  nothing of the test file. A hook that reads a test-file variable is
  skipped, and the report adds `the engine reported:` /
  `closer's tool.call hook was skipped: closer: outer is not defined`.
- A list entry that is not `{ name, tier?, register }` fails the test with
  `TypeError: test(name, { plugins }): each is { name, tier?, register(on) { ... } }`.
- A name loaded twice (also the name of the plugin under test) fails it
  with `HooksError: test(name, { plugins }): tally is loaded twice`.
