// Package shellenv decides how the daemon runs shell commands on the
// user's machine, at parity with Claude Code's Bash tool:
//
//   - [Detect] picks the user's shell ($SHELL when it is bash or zsh, else
//     bash, else /bin/sh), so bash syntax works where /bin/sh is dash.
//   - [Snapshotter] runs the user's interactive shell once, bounded by a
//     timeout, and captures its functions, aliases, shell options and
//     changed environment (PATH, NVM_DIR, ...) into a file that every
//     command sources first. A slow or broken rc file costs one timeout
//     and then commands run without a snapshot.
//   - [Prepare] wraps a command so that the shell reports its final
//     working directory; [Prepared.Finish] reads it back and confines it
//     to the session's roots. The caller persists the result, which makes
//     "cd" carry over to the next command while environment variables do
//     not.
//   - [FilterClientEnv] vets the environment a client passes at session
//     creation (the launch environment): an allow-list, with the
//     variables that change what an approved command executes refused.
//
// The package keeps no session state and knows nothing about sessions,
// permissions or events; internal/application owns those.
package shellenv
