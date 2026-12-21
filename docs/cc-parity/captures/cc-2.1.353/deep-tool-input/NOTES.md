# A tool call with very deeply nested input (Claude Code 2.1.353, row D353-26)

Made 2026-12-21: `claude -p "parity deep: go" --allowedTools Bash`
offline against a local stub whose first answer is a Bash call with
extra members that nest objects (`{"a":{"a":…{"x":1}}}`) and arrays
(`[[…[1]…]]`) to chosen depths; the second request shows how the call's
input is replayed.

- A top-level member of the input whose objects and arrays nest 121
  levels deep (or less) is replayed as it is; one that nests 122 levels
  or more is replayed as a string holding its JSON text
  (`JSON.stringify`, no spaces). Objects and arrays count alike, and a
  member that reaches the depth through other members
  (`{"k":{"deep":…}}`) becomes a string as a whole.
- 2.1.352 replays every member unchanged.
- The call's result (the tool refuses the unknown member) is
  `<tool_use_error>InputValidationError: Bash failed due to the
  following issue:\nAn unexpected parameter `deep` was provided</tool_use_error>`.
