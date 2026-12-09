# AGENTS.md

Guidance for AI agents and contributors working in this repository (sxh: a
headless Go coding-agent daemon `sxh-daemon`, CLI `sxh`, SDK `pkg/client`, and the
`sxh` terminal client being built to Claude Code parity).

## Working rules (from the project owner)

These rules apply to every human or AI contributor, including subagents.

### Git and worktrees

- Parallel work happens in **git worktrees**, one branch per implementer
  (for example `worktree-agent-<id>`). Two implementers never own the same
  file at the same time; ownership is listed in `docs/tui/plan.md` §4.
- Every agent and subagent **always commits and pushes often** (owner
  instruction, 2026-12-06): commit every logical step, work in progress
  included, and push right after each commit, at least every ~15 minutes
  of work. Never leave work uncommitted or unpushed while continuing.
  Implementers push their worktree branch: `git push -u origin HEAD`
  after the first commit, then `git push` after every commit. Never
  force-push.
- Implementers never push to or merge into `main`. The integration owner
  reviews each branch, merges it into `main`, runs the full checks, and
  **commits and pushes `main` to the remote regularly**.
- For every merge into `main`, the integration owner must:
  1. Increment the project version, keeping `VERSION` and the default in
     `internal/version/version.go` in sync. Use the next appropriate semantic
     version and ensure the corresponding `v<version>` tag does not exist.
  2. Run the acceptance checks, commit the version increment on `main`, and
     push `main` to the remote.
  3. Tag the resulting commit as `v<version>` and push that tag to `origin`
     (for example, `git tag v0.1.1` and `git push origin v0.1.1`). Never move
     or force-push an existing tag.
  4. Check that `.github/workflows/release.yml` succeeds and publishes the
     GitHub release; investigate and report any failure. The tag push triggers
     builds for Linux and macOS on amd64 and arm64.
- The local clone uses `core.fileMode=false`; file permission bits are not
  part of commits.

### Progress log

- `PROGRESS.md` at the repository root is the running progress log. Update
  it periodically (at least at every merge or milestone), commit it, and push
  it to the remote.
- Each entry gives the date and time, what landed (branches, commits),
  what is in flight, test results, and blockers or decisions.

### Answers to the owner

- Every answer to the owner goes both in the chat and in `ANSWERS.md` at
  the repository root (owner instruction, 2026-12-03). Add a new entry at
  the top with the date and time, the owner's question (quoted or briefly
  restated), and the answer as given in the chat. Commit it and push it
  with the next push of `main`.
- This applies to the integration owner, who talks to the owner.
  Subagents report to the integration owner, not to `ANSWERS.md`.

### Implementation agents

- Implementation subagents run on the **Fable** model; when Fable is
  rate-limited they are relaunched on **Opus 5.5** (owner instruction,
  2026-12-02), taking over the stopped agent's worktree and branch.
  Research and review agents are not bound by this rule.
- Every implementation brief includes the git rules above and the
  acceptance checks below.

### Acceptance checks

- `gofmt -l .` prints nothing; `go vet ./...`, `go build ./...` and
  `go test ./...` pass.
- Implementers test only what they edit (owner instructions,
  2026-12-07 and 2026-12-09): the specific tests covering the code they
  edited (`go test ./<pkg> -run '<Tests>'`), not whole packages, plus
  `-run` on the end-to-end scenarios of their feature and only the goldens
  whose screens they changed. They never run the full
  `go test ./...` or the whole `tests/tui` suite, and they cancel any such
  long run. The full suite runs only in CI (owner instruction,
  2026-12-09): before tagging a merge into `main`, the integration owner
  runs gofmt, vet, build and the tests of the packages the merge
  changed. The release workflow's verify job runs `go test ./...`, and
  a verify failure is fixed in the next version.
- **A passing CI means sxh is production ready** (owner decision,
  2026-12-09). The `ci` workflow runs the full suite with no short mode:
  unit and integration tests in four shards, the race detector,
  coverage, the terminal end-to-end scenarios on the pty and tmux
  backends, and macOS. A release is built only when `ci` passed on the
  tagged commit. The release workflow reuses the result of the `ci` run
  the push to `main` started on that commit, instead of running it
  again. It runs `ci` itself only when there is no result, for example
  when GitHub cancelled the run for lack of runners.
- **Nothing runs twice** (owner instruction, 2026-12-09). Locally, run
  only what writing the code needs: gofmt, vet, build, and the tests of
  the code being changed. Verification is CI's job: a branch's `ci` run
  before its merge, and `main`'s `ci` run after it, which the release
  reuses.
  Hence:
  - a failing or flaky test is fixed at its cause (product or test),
    never skipped, retried away or hidden behind `-short`;
  - `ci` on `main` stays green; a red `main` is fixed before the next
    merge;
  - anything production needs that CI does not check is a gap in CI,
    to be closed with a test.
- Implementers finish the job (owner instruction, 2026-12-07): every
  difference from Claude Code found in their area is implemented; a final
  report has no "left different" list except explicit owner decisions.
- New protocol methods and events are documented (`docs/protocol.md` or
  `docs/protocol/<area>.md`) and advertised in `runtime.capabilities`.
- `docs/tui/traceability.json` and `docs/tui/traceability.md`
  (`python3 scripts/gen-traceability.py`) record the requirement IDs a
  change implements, with tests.

### Project map

- Plan, decisions and ownership: `docs/tui/plan.md`.
- Deliberate differences from Claude Code (owner decisions): `docs/differences-from-cc.md`.
- Everything learned about Claude Code 2.1.337 (facts by area, how to research it): `docs/cc-parity/KNOWLEDGE.md`.
- Research inputs: `docs/tui/research/` (requirements, backend audit, TUI
  design, test plan) and `docs/cc-parity/` (the Claude Code study, copied
  from a Rust-era project: its "sxh today" columns do not describe this Go
  repository).
- Live LLM testing: OpenAI-compatible gateway `http://localhost:4000/v1`,
  model `gpt-6-luna` (any dummy API key). End-to-end terminal tests use **tmux**
  as a first-class backend (`make tui-e2e-tmux`), with
  `tmux -S <short private socket path>` (`tmux -L` fails on this machine);
  a `creack/pty` + `x/vt` backend runs the same scenarios faster and is
  the guarantee when tmux is missing: tmux scenarios skip cleanly (or fail
  only when `SXH_E2E_REQUIRE_TMUX=1`), and the TUI never depends on tmux.
