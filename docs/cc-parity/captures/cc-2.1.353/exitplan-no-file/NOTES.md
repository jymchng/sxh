# ExitPlanMode with no plan file (D352-34)

Claude Code 2.1.353, parity harness (stub API, SDK mode with
`--permission-prompt-tool stdio`, `--permission-mode plan`), 2026-12-20.
One scripted ExitPlanMode call per run, no plan file written before it.
No file is kept: the results are below.

- input `{}`: the approval is asked (`can_use_tool` for ExitPlanMode).
- input `{"allowedPrompts":[]}`: the approval is asked.
- input `{"plan":"# Plan\n1. step"}`: no approval; the tool result is an
  error: `<tool_use_error>The user was not shown your plan: this tool shows them the plan file, not a plan in its input, and there is no file at <home>/.claude/plans/<slug>.md. Write the whole plan to that file, then call this tool again. If you can't write files, give the plan in your reply, then call this tool with no input.</tool_use_error>`

So the call is refused only when its input carries a plan and the plan
file does not exist. A plan in the input is never shown or saved.

sxh before: a `plan` in the input was saved as the plan file and shown.
