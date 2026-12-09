// Package automodesetup is the engine of /auto-mode-setup ("Teach auto
// mode about your environment"), as Claude Code 2.1.339 has it.
//
// The command has three steps, all of them in this package:
//
//  1. Gather builds the "recon" block: a mechanical scan of the project
//     (docs, git remotes, config files), the user's auto-mode settings,
//     the recent sessions of the project and, when the user opted in,
//     the shell history (command words only) and the other git
//     repositories under the home directory (remote names only).
//  2. Propose sends the recon block to the model with Claude Code's
//     system prompt and reads the JSON proposal: environment entries,
//     optional allow / soft_deny / hard_deny rules, the permissions.allow
//     rules worth removing, and notes.
//  3. Write merges an accepted proposal into autoMode of the user
//     settings ("Add to them" keeps the existing environment entries,
//     "Start fresh" replaces the environment section) and removes the
//     chosen permissions.allow rules.
//
// Nothing here talks to the network except the optional gh calls of the
// repository visibility section, which Claude Code makes too, and the
// model call, which runs on the session's own configured model.
//
// The texts (section titles, markers, error reasons, the system prompt)
// are Claude Code's, with the project's usual substitutions
// (docs/differences-from-cc.md §9): ~/.claude is ~/.sxh, .claude/ is
// .sxh/, "Claude Code" is "sxh".
package automodesetup
