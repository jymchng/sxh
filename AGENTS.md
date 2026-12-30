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
  force-push. Agents always commit and push their worktree branch
  regularly to the remote (owner instruction, 2026-12-09), so no work
  is lost if this machine goes down.
- **Clean stale worktrees, always** (owner instructions, 2026-12-12).
  **A worktree may be deleted ONLY when all of its changes have been
  pushed and merged into the remote `dev` branch.** Check after
  `git fetch origin`. All of these must hold:
  - no agent is working in it;
  - it has no uncommitted or untracked changes (`git status --porcelain`
    prints nothing);
  - its branch has no unpushed commit (`git rev-list @{u}..HEAD` is
    empty);
  - every commit of its branch is in `origin/dev`
    (`git merge-base --is-ancestor <branch> origin/dev` succeeds;
    `git cherry origin/dev <branch>` listing no `+` is not enough);
  - its Claude Code findings are recorded.

  Then the integration owner removes it, at every merge and every
  release: `git worktree remove <path>`, then `git branch -d <branch>`
  (the remote branch stays as history). Also clean up its tmux sessions,
  daemons and scratch directories.

  A worktree whose work is not merged into remote `dev` is never
  deleted, even when its work is recorded as dropped or redone
  elsewhere. First commit and push its changes to its branch and record
  its findings. Then merge what is wanted; for the rest, record why it
  is dropped and keep the worktree until it is merged or the owner says
  otherwise (`REQUIREMENTS.md`, `PROGRESS.md`).
- Implementers never push to or merge into `main` or `dev`. The
  integration owner reviews each branch, merges it, runs the checks, and
  **commits and pushes to the remote regularly**.
- **The `dev` branch** (owner instruction, 2026-12-09) sits before
  `main` and has no CI (`ci` runs on pushes to `main` only). It holds
  the integration owner's commits so that none is only on this machine
  if it goes down. **Every commit to `dev` must be pushed to
  `origin/dev` immediately** (owner instruction, 2026-12-20): merges,
  fixes, version increments and work in progress alike, each pushed
  right after it is made, before any other step (tests, the next
  merge, launching agents). A local `dev` is never ahead of
  `origin/dev`; check with `git rev-list --count origin/dev..dev`
  (it must print 0) before you start work and after every commit. If
  `origin/dev` moved meanwhile, merge it at once (never force-push)
  and push. `main` only moves forward to `dev`
  (`git push origin dev:main`, always a fast-forward) when a commit is
  to be checked by `ci` and released. While `main`'s `ci` runs, commits
  go to `dev` only.
- **Always release finished work without asking the owner** (owner
  instructions, 2026-12-25 and 2026-12-30): once it is on `dev` and the
  local checks pass, the integration owner goes through the steps below
  to a published release and reports it, never asking "shall I release?".
- For every merge into `main`, the integration owner must:
  1. Increment the project version, keeping `VERSION` and the default in
     `internal/version/version.go` in sync. Use the next appropriate semantic
     version and ensure the corresponding `v<version>` tag does not exist.
  2. Run the acceptance checks, commit the version increment, push it to
     `dev`, then move `main` to it (`git push origin dev:main`).
  3. Wait for the `ci` run of that push of `main` to pass (owner instruction,
     2026-12-09). Tag only a commit whose `ci` passed: tag it as
     `v<version>` and push that tag to `origin` (for example,
     `git tag v0.1.1` and `git push origin v0.1.1`). If `ci` fails, fix the
     cause on `main` first; the version is tagged on the fixed commit.
     Keep `main` quiet until then (owner, 2026-12-09): `ci` cancels a
     running check of `main` when a newer push arrives, and the gate
     refuses a cancelled run, so nothing is pushed to `main` between the
     release commit's push and its tag.
     Such commits are pushed to `dev` meanwhile, and reach `main` after
     the tag.
  4. Check that `.github/workflows/release.yml` succeeds and publishes the
     GitHub release. The tag push triggers it. It does not run `ci` again:
     its gate (`scripts/release-gate.sh`) checks that `ci` passed on `main`
     for the tagged commit, with no failed attempt behind a re-run, then it
     builds for Linux and macOS on amd64 and arm64 (owner decision,
     2026-12-09).
  5. If the release workflow fails (owner instruction, 2026-12-09): delete
     the tag on `origin` and locally, and the GitHub release if one was
     made (`gh release delete v<version> --cleanup-tag`). Fix the cause on
     `main`, wait for its `ci` to pass, and tag the same version again on
     the fixed commit. Never force-push a tag over another commit: delete
     it first. A published release whose workflow succeeded is never
     deleted or moved.
- The local clone uses `core.fileMode=false`; file permission bits are not
  part of commits.

### Workspace files that are not in git

`ANSWERS.md`, `PROGRESS.md` and `REQUIREMENTS.md` exist in the
development workspace, at the root of the main checkout
(`/root/golang_projects/sxh`), but they are **NOT committed to git**
(owner instruction, 2026-12-19). `.gitignore` lists them. Every agent
reads them before starting work and keeps them up to date as described
below:

- `REQUIREMENTS.md`: every instruction the owner has given, with its
  `OWN-` ID and status, until it is done (see "Owner instructions").
- `PROGRESS.md`: the running work log: what landed, what is in flight,
  test results, blockers and decisions (see "Progress log").
- `ANSWERS.md`: every answer given to the owner, newest first (see
  "Answers to the owner").

Rules for these files:

- Edit them in place in the main checkout; agents working in a worktree
  read and write them by their absolute path there, not a copy in the
  worktree. Never `git add` them, and never commit or push them.
- They are the only copy: back them up before any operation that could
  touch untracked files (`git clean`, re-cloning, moving the checkout).
  Their history up to 2026-12-19 is still in git, at the parent of the
  commit that untracked them (`git log --diff-filter=D -- ANSWERS.md`).

### Progress log

- `PROGRESS.md` (workspace only, not in git) is the running progress
  log. Update it periodically, at least at every merge or milestone.
- Each entry gives the date and time, what landed (branches, commits),
  what is in flight, test results, and blockers or decisions.

### Answers to the owner

- Every answer to the owner goes both in the chat and in `ANSWERS.md` at
  the repository root (owner instruction, 2026-12-03). Add a new entry at
  the top with the date and time, the owner's question (quoted or briefly
  restated), and the answer as given in the chat. The file is not in
  git (see "Workspace files that are not in git").
- This applies to the integration owner, who talks to the owner.
  Subagents report to the integration owner, not to `ANSWERS.md`.

### Owner instructions

- Every instruction the owner gives is recorded in `REQUIREMENTS.md`
  (workspace only, not in git) and tracked until it is done (owner instruction,
  2026-12-12). One-off work and standing rules alike get a row: its
  `OWN-NNN` (rules `OWN-Rn`) ID, the date, the instruction (quoted or
  briefly restated), its status (`standing`, `open`, `in progress`,
  `done`, `superseded`) and where it shows (commit, release, file).
- Add the row when the instruction arrives, before starting the work.
  Update its status when the work that changes it lands (name the
  commit, release or file in its "where" column).
- The integration owner keeps the file. Subagents report to the
  integration owner, and their briefs name the `OWN-` IDs they serve.

### Implementation agents

- Implementation subagents run on the **Fable** model; when Fable is
  rate-limited they are relaunched on the current **Opus** (owner
  instructions, 2026-12-02 and 2026-12-22), taking over the stopped agent's worktree and branch.
  Research and review agents are not bound by this rule.
- Every implementation brief includes the git rules above and the
  acceptance checks below.

### Claude Code findings and research

- Always write down in the repository everything learned about Claude
  Code (owner instruction, 2026-12-12). This covers what it does, how it
  was found (bundle symbol or string, live capture, docs), what sxh did
  before, what changed, and which test covers it, including where sxh
  already matched. A finding that lives only in a chat, an agent report
  or a scratch directory is lost.
- Where: the fact, one per line, in the area file under
  `docs/cc-parity/knowledge/` (entry point `docs/cc-parity/KNOWLEDGE.md`);
  slash commands also in `docs/cc-parity/commands-audit.md`; live
  captures under `docs/cc-parity/captures/cc-<version>/<topic>/` with a
  `NOTES.md` or `notes.txt` saying how each was made (home path and host
  name scrubbed to same-length placeholders, no keys or e-mail
  addresses); studies in `docs/cc-parity/` or `docs/tui/research/`.
  Deliberate differences go in `docs/differences-from-cc.md`.
- This applies to the integration owner and to every agent, research,
  review and implementation alike. Every brief repeats it, and a branch
  is not merged until its findings are recorded.

### Acceptance checks

- `gofmt -l .` prints nothing; `go vet ./...`, `go build ./...` and
  `go test ./...` pass.
- Implementers test only what they edit (owner instructions,
  2026-12-07 and 2026-12-09): the specific tests covering the code they
  edited (`go test ./<pkg> -run '<Tests>'`), not whole packages, plus
  `-run` on the end-to-end scenarios of their feature and only the goldens
  whose screens they changed. They never run the full
  `go test ./...` or the whole `tests/tui` suite, and they cancel any such
  long run. They never start the `ci` workflow on their branch either
  (owner instruction, 2026-12-09): the full suite runs once, in `ci` on
  `main` after the merge. Before merging, the integration owner runs
  gofmt, vet, build and the tests of the code the merge changed.
- **A passing CI means sxh is production ready** (owner decision,
  2026-12-09). The `ci` workflow runs the full suite with no short mode:
  unit and integration tests in four shards, the race detector,
  coverage, the terminal end-to-end scenarios on the pty and tmux
  backends, and macOS. It runs once per change: on the push of `main`
  after a merge. A version is tagged only on a commit whose `ci` passed,
  and the release workflow builds nothing unless its gate confirms that
  (owner decisions, 2026-12-09).
- **No local re-runs of CI's work** (owner instruction, 2026-12-09).
  Locally, run only what writing the code needs: gofmt, vet, build, and
  the tests of the code being changed and the new tests. Verification
  is CI's job: one `ci` run on `main` after each merge, which the
  release gate then requires. Hence:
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
