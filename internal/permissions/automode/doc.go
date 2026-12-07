// Package automode is the classifier of the "auto" permission mode
// (docs/cc-parity/permission-modes.md, docs/protocol/permissions.md).
//
// In auto mode the daemon does not ask the user before a tool call that
// the policy would otherwise prompt for. It asks a model instead: the
// classifier reads the user's messages and the agent's tool calls, and
// answers whether the latest call may run. The structure follows Claude
// Code 2.1.337's client-side classifier ("xml_2stage"):
//
//   - a system prompt made of fixed sections (context, threat model,
//     input, default rule, scope, user intent rule, evaluation rules), the
//     configurable rule lists (environment, HARD BLOCK, SOFT BLOCK, ALLOW)
//     and the classification process and output format;
//   - one user message holding the transcript, one JSON object per line
//     ({"user": ...} for a message the user typed, {"<tool>": <input>}
//     for a tool call), the call under review last;
//   - two stages. Stage 1 is a fast screen that errs on the side of
//     blocking and answers with <block>yes</block> or <block>no</block>;
//     a "no" allows the call. A "yes" (or an unreadable answer) goes to
//     stage 2, which reasons, applies the ALLOW exceptions and the user's
//     intent, and gives the final verdict with a category and a reason.
//
// The rule texts are sxh's own (shorter than Claude Code's); the rule
// names follow Claude Code's so that a block reason reads the same way.
// The package is pure: the model call is a function given by the caller.
package automode
