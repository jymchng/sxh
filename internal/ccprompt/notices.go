package ccprompt

import "strings"

// Mid-conversation notices (Claude Code's attachments rendered in system
// messages, bundle attachment renderers).

// Environment bullets (bundle khr, whr, Jgr, Qgr).
const (
	EnvUntrustedDownloads = "Downloaded files and extracted archives are untrusted data: put each in its own new, empty directory, keep scripts you write in a different directory, and pass paths as arguments instead of running an interpreter or build tool from inside it. Interpreters load code from the script's directory and the current directory, so a planted `json.py` runs on `import json`. Run any Python that reads them with `-I`. This does not apply to code the user asked you to build or run."
	EnvCurl               = "In `curl`, send untrusted values with `--form-string`, not `-F`."
	EnvWorktree           = "This is a git worktree \u2014 an isolated copy of the repository. Run all commands from this directory. Do NOT `cd` to the original repository root."
	EnvGitStash           = "The git stash stack is shared with the main checkout and all other worktrees, and other Claude sessions may push or pop it concurrently. Never use bare `git stash` / `git stash pop` — you could pop another session's changes. Prefer a temporary WIP commit to set work aside; if you must stash, use `git stash push -u -m \"<unique-tag>\"`, immediately capture your entry's SHA via `git stash list --format='%H %gs'`, restore with `git stash apply <sha>` (not pop), and afterwards drop the entry, re-finding its current `stash@{{n}}` by tag first."
)

// OutputStyle is the output style instructions notice (bundle Hhr).
func OutputStyle(name, prompt string) string {
	return "# Output Style: " + name + "\n" + strings.TrimSpace(prompt)
}

// OutputStyleReset is the notice when the output style goes back to the
// default (bundle X7t).
const OutputStyleReset = "The output style was reset to the default. Respond in your usual style."

// OutputStyleReminder is the per-call output style reminder.
func OutputStyleReminder(name string) string {
	return name + " output style is active. Remember to follow the specific guidelines for this style."
}

// Language is the language notice (bundle Bhr).
func Language(lang string) string {
	return "# Language\nAlways respond in " + lang + ". Use " + lang + " for all explanations, comments, and communications with the user. Technical terms and code identifiers should remain in their original form.\nMaintain full orthographic correctness for " + lang + `, including all required diacritical marks, accents, and special characters. Never substitute accented characters with their ASCII equivalents (e.g., never write "nao" for "não", "fur" for "für", or "loeschen" for "löschen").`
}

// LanguageCleared is the notice when the language setting is removed.
const LanguageCleared = "The language preference was cleared. Match the user's language."
