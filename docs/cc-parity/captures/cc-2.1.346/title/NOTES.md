# The session title request (D345-30)

A terminal session, first prompt "the retry queue in checkout.go drops
jobs after a timeout, can you look at why".

- `title-request.json`: the title request (model claude-haiku-5-5, no
  tools, `output_config.format` json_schema `{title}` with effort
  `medium`, max_tokens 128000). The system text is the 2.1.346 prompt:
  it adds "Name the goal, not the step of the moment (running tests,
  lint, a pull request, merge conflicts)." and ends "Capitalize the first
  letter of a new title.". The user text starts with the marker line
  `<tools-used-before-summary>unreadable-tools-used-before-summary</tools-used-before-summary>`,
  then `<session>…</session>` and the language line.
- `main-request.json`: the main call beside it.
- **Re-titling:** the session went on for nine more messages, a
  `/compact` and a `--continue` in a new process. No second title
  request was sent, and no request carried `<current_title>`. The
  paragraph "When <current_title> is given, …" and the work-safe
  paragraph of the binary are not sent by a session with default flags.
