# /code-review prompts of Claude Code 2.1.346 (S346-24, D346-25)

Captured 2026-12-13 from `claude -p "/code-review <args>" --model <model>`
against a local stand-in for the Messages API (isolated home, dummy key,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`), in a small git repository
with one changed file. The prompt is the first user text of the forked
review request. 66 prompts; their SHA-256 and lengths are the fixture
`internal/codereview/testdata/captures-2.1.346.json`
(`TestPromptsOfClaudeCode346`), and seven are here in full.

What changed since 2.1.337/2.1.339:

1. **One recipe table for all models but Opus 5.** `claude-sonnet-5` and
   `claude-opus-4-8` now get the default prompts at every level
   (`sonnet-5-low.txt`, `opus-4-8-medium.txt` are the Fable texts). Their
   own recipes are gone from the binary: "You are reviewing for
   **correctness bugs**", "Run **10 independent finder angles** … in THIS
   context — do NOT spawn subagents", "(min 2, max 8) — scale your
   investigation depth to the diff size" count 0 in the 2.1.346 strings.
   The review of `claude-sonnet-5` at low runs at effort low (2.1.337:
   medium). `claude-opus-5` keeps its minimal prompt at medium and high
   (`opus-5-medium.txt`) and gets the default prompts at low, xhigh and
   max (`opus-5-xhigh.txt`). `claude-opus-5-5`, Fable and Haiku: default,
   as before.
2. **A target that is not a pull or merge request is read in place**
   (`medium-master.txt`): after `Review target: …` comes a section "If
   that target is a branch, tag, commit or range that is not checked out
   here, read it in place through git, …" with five rules (fetch once
   with the default branch; diff against the remote's default branch,
   and `git fetch --unshallow` when a shallow clone has no merge base,
   which is the changelog's D346-25; `git show <sha>:<path>` and `git
   grep`; write the SHA out in every command; no copy of the target). It
   is sent for a branch, a path, a commit, a range, with `--comment`, and
   at every level and model. It is **not** sent with `--fix`
   (`high-fix-master.txt`), for a pull request number or URL, or without
   a target.
3. **Read deny rules** (`medium-master-read-deny.txt`; the project's
   settings denied `Read(./secrets/**)`, `Read(~/.ssh/**)` and
   `Bash(curl:*)`): the section is followed by `Read deny rules cover
   these paths, so do not read them through git either, and tell any
   subagent the same: "./secrets/**", "~/.ssh/**"`. Only with that
   section; only the Read rules.
4. **The skill's description** in the skill list reads "…for correctness
   bugs (plus, from medium up on most models, broken CLAUDE.md rules; for
   cleanups, see /simplify) at the effort level given first…".
5. Unchanged: the default prompts themselves at every level, the pull
   request section, `--comment`, `--fix`, `--max-findings`, the notices.
   `CLAUDE_CODE_REPORT_FINDINGS=1` changed nothing under `-p` (the text
   recipes were sent).

Not /code-review: the strings "Verify in batches unless the user asks
for more depth.", "One verifier per reviewer, not per finding",
"Adversarial verify: use one agent per review dimension or batch of
findings" and "Treat a missing verdict as unverified, not refuted" are
in the Workflow tool's authoring reference of the 2.1.346 binary
(beside "# Workflow authoring reference"), which sxh does not have.
