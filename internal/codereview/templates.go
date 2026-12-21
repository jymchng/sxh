package codereview

import (
	"strconv"
	"strings"
)

// The review recipes of Claude Code 2.1.337's /code-review skill, word for
// word (bundle chunk of the code-review skill, offsets 51161..84551 and
// 84877..96776 of that chunk: oo, F, oe, le, q, V, no, ne, ce, z, the
// angles Ys..Xs, the output contracts yo/wo, the cells at, bo, ko, Co,
// lt, Ao, xo, Po, ni, No and dt). Go raw strings cannot hold a backtick:
// the texts write it "‵" and x() puts it back.

// x puts back the backticks of a raw string.
func x(s string) string { return strings.ReplaceAll(s, "‵", "`") }

const (
	reportTool = "ReportFindings"
	agentTool  = "Agent"
)

// limit is a findings limit: "all", or a whole number above zero.
type limit string

const limitAll limit = "all"

func (l limit) all() bool { return l == limitAll }
func (l limit) n() int    { n, _ := strconv.Atoi(string(l)); return n }

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func lim(n int) limit { return limit(strconv.Itoa(n)) }

// D: "≤4 findings" / "all findings".
func dLabel(e limit) string {
	if e.all() {
		return "all findings"
	}
	return "≤" + string(e) + " " + plural(e.n(), "finding", "findings")
}

// fe: "at most **4 findings**" / "**every finding**".
func feLabel(e limit) string {
	if e.all() {
		return "**every finding**"
	}
	return "at most **" + string(e) + " " + plural(e.n(), "finding", "findings") + "**"
}

var (
	tOO = x(`If there are
uncommitted changes, or the range diff is empty, also run ‵git diff HEAD‵ and
include the working-tree changes in scope — the review often runs before the
commit. If a PR number, branch name, or file path was passed as an argument,
review that target instead. Treat this diff as the review scope.
`)
	tF = x(`## Phase 0 — Gather the diff

Run ‵git diff @{upstream}...HEAD‵ (or ‵git diff main...HEAD‵ / ‵git diff HEAD~1‵
if there's no upstream) to get the unified diff under review. `) + tOO
	tOE = x(`## Phase 0 — Gather the diff

Unless a review target is named above, run ‵git diff origin/HEAD...HEAD‵ by
itself, exactly as written, to get the unified diff under review: the whole branch
against the default branch. Only if that fails, or it and ‵git diff HEAD‵ both
print nothing, run ‵git diff main...HEAD‵, with the default branch's name in place
of ‵main‵ if it has another (‵git branch -a‵ lists the branches), or
‵git diff HEAD~1‵ if you can't tell the base. Three forms need permission, so
never write them: ‵@{upstream}‵ or ‵@{u}‵ next to ‵..‵ or ‵...‵, commands
grouped in parentheses, and shell variables such as ‵$?‵. `) + tOO
	tLE = `Flag new code that re-implements something the codebase
already has — Grep shared/utility modules and files adjacent to the change,
and name the existing helper to call instead.
`
	tQ = `### Simplification

Flag unnecessary complexity the diff adds: redundant or derivable state,
copy-paste with slight variation, deep nesting, dead code left behind. Name
the simpler form that does the same job.
`
	tV = `### Efficiency

Flag wasted work the diff introduces: redundant computation or repeated I/O,
independent operations run sequentially, blocking work added to startup or
hot paths. Also flag long-lived objects built from closures or captured
environments — they keep the entire enclosing scope alive for the object's
lifetime (a memory leak when that scope holds large values); prefer a
class/struct that copies only the fields it needs. Name the cheaper
alternative.
`
	tNO = `Only flag a violation when you can quote the exact rule and the exact line
that breaks it — no style preferences, no vague "spirit of the doc"
inferences. In the finding, name the CLAUDE.md path and quote the rule so the
report can cite it. If no CLAUDE.md applies, return nothing for this angle.
`
	tNE = `### Conventions (CLAUDE.md)

Find the CLAUDE.md files that govern the changed code: the user-level
~/.claude/CLAUDE.md, the repo-root CLAUDE.md, plus any CLAUDE.md or
CLAUDE.local.md in a directory that is an ancestor of a changed file (a
directory's CLAUDE.md only applies to files at or below it). Read each one
that exists, then check the diff for clear violations of the rules they state.

` + tNO
	tCE = x(`### Conventions (CLAUDE.md)

Find the CLAUDE.md files that govern the changed code: the repo-root CLAUDE.md,
plus any CLAUDE.md or CLAUDE.local.md in a directory that is an ancestor of a
changed file (a directory's CLAUDE.md only applies to files at or below it).
Search for them in a command of its own, not on the ‵git diff‵ line, with every
pattern quoted. Read each one that exists. The user-level ~/.claude/CLAUDE.md
governs too, but take it only from your context, where the session puts it if it
exists: if it isn't shown there, skip it, and never search for it, list it or
read it. Then check the diff for clear violations of the rules these files state.

`) + tNO
	tZ = `### Altitude

Check that each change fixes the root cause at the right depth rather than
patching a symptom with a fragile bandaid. Special cases layered on shared
infrastructure are a sign the fix isn't deep enough — prefer the simpler, more
general change to the underlying mechanism over adding special cases, and name
that change.
`
	tYs = x(`### Angle A — line-by-line diff scan

Read every hunk in the diff, line by line. Then Read the enclosing function for
each hunk — bugs in unchanged lines of a touched function are in scope (the PR
re-exposes or fails to fix them). For every line ask: what input, state, timing,
or platform makes this line wrong? Look for inverted/wrong conditions,
off-by-one, null/undefined deref, missing ‵await‵, falsy-zero checks,
wrong-variable copy-paste, error swallowed in catch, unescaped regex metachars.
`)
	tVs = `### Angle B — removed-behavior auditor

For every line the diff DELETES or replaces, name the invariant or behavior it
enforced, then search the new code for where that invariant is re-established.
If you can't find it, that's a candidate: a removed guard, a dropped error
path, a narrowed validation, a deleted test that was covering a real case.
`
	tKs = `### Angle C — cross-file tracer

For each function the diff changes, find its callers (Grep for the symbol) and
check whether the change breaks any call site: a new precondition, a changed
return shape, a new exception, a timing/ordering dependency. Also check callees:
does a parallel change in the same PR make a call unsafe?
`
	tZs = x(`### Angle D — language-pitfall specialist

Scan for the classic pitfalls of the diff's language/framework — for example:
JS falsy-zero, ‵==‵ coercion, closure-captured loop var; Python mutable default
args, late-binding closures; Go nil-map write, range-var capture; SQL injection;
timezone/DST drift; float equality. Flag any instance the diff introduces.
`)
	tXs = x(`### Angle E — wrapper/proxy correctness

When the PR adds or modifies a type that wraps another (cache, proxy, decorator,
adapter): check that every method routes to the wrapped instance and not back
through a registry/session/global — e.g. a caching provider holding a
‵delegate‵ field that resolves IDs via ‵session.get(...)‵ instead of
‵delegate.get(...)‵ will re-enter the cache or recurse. Also check that the
wrapper forwards all the methods the callers actually use.
`)
	tIt = "If the " + agentTool + " tool is not available in your current tool set, do not error — perform each angle (and each verification) yourself, sequentially, in this context."
	tCo = tYs + "\n" + tVs + "\n" + tKs
	tHo = tCo + "\n" + tZs + "\n" + tXs
	tUo = `### Reuse

The angles above hunt for bugs; this one and the next two hunt for cleanup in
the changed code. ` + tLE
	tZ2 = "Cleanup, altitude, and conventions candidates use the same\n`file`/`line`/`summary` shape; in `failure_scenario`, state the concrete\ncost (what is duplicated, wasted, harder to maintain, or which CLAUDE.md rule\nis broken) instead of a crash. Correctness bugs always outrank cleanup,\naltitude, and conventions findings when the output cap forces a cut.\n"
	tJs = `- **CONFIRMED** — can name the inputs/state that trigger it and the wrong
  output or crash. Quote the line.
- **PLAUSIBLE** — mechanism is real, trigger is uncertain (timing, env,
  config). State what would confirm it.
- **REFUTED** — factually wrong (code doesn't say that) or guarded elsewhere.
  Quote the line that proves it.`
	tQs = `**PLAUSIBLE by default** — do not refute a candidate for being "speculative" or
"depends on runtime state" when the state is realistic: concurrency races,
nil/undefined on a rare-but-reachable path (error handler, cold cache, missing
optional field), falsy-zero treated as missing, off-by-one on a boundary the
code does not exclude, retry storms / partial failures, regex/allowlist that
lost an anchor. These are PLAUSIBLE.

**REFUTED** only when constructible from the code: factually wrong (quote the
actual line); provably impossible (type/constant/invariant — show it); already
handled in this diff (cite the guard); or pure style with no observable effect.`
	tPo = `## Phase 2 — Verify (1-vote, 3-state)

Dedup candidates that point at the same line/mechanism, keeping the one with
the most concrete failure scenario. For each remaining candidate, run **one
verifier** via the ` + agentTool + ` tool: give it the diff, the relevant
file(s), and the candidate, and have it return exactly one of:

` + tJs + `

Keep candidates where the vote is CONFIRMED or PLAUSIBLE.
`
	tZsVerify = `## Phase 2 — Verify (1-vote, recall-biased)

Dedup near-duplicates (same defect, same location, same reason → keep one). For
each remaining candidate, run **one verifier** via the ` + agentTool + ` tool:
give it the diff, the relevant file(s), and the candidate; it returns exactly
one of **CONFIRMED / PLAUSIBLE / REFUTED**.

` + tQs + `

Keep **CONFIRMED and PLAUSIBLE**. Drop REFUTED.
`
	tMo = x(`moved/extracted code that dropped a guard
or anchor; second-tier footguns (dataclass default evaluated once, ‵hash()‵
non-determinism, lock-scope shrink, predicate methods with side effects);
setup/teardown asymmetry in tests; config defaults flipped.`)
	tEi = `## Phase 3 — Sweep for gaps

Run **one more finder** as a fresh reviewer who has the verified list. Re-read
the diff and enclosing functions looking ONLY for defects not already listed.
Do not re-derive or re-confirm anything already there — the job is gaps. Focus
on what the first pass tends to miss: ` + tMo + `

Surface **up to 8 additional candidates**, each naming a defect not already on
the list. If nothing new, return an empty sweep — do not pad.
`
	tFo = "Then give each finding, the sweep's too, its `severity`, as Output defines it.\n"
	tGo = "Every object carries every key shown above. Its `severity` is one of:\n\n- `important`: a bug that should be fixed before merging because this change\n  adds it or makes it worse. If someone can hit it, a rare trigger does not\n  lower the severity.\n- `nit`: a minor issue, worth fixing but not blocking: a broken CLAUDE.md rule,\n  or a bug that harms nobody, such as a misleading log line.\n- `pre_existing`: a bug that exists in the codebase but that this change did\n  not introduce. A bug in unchanged lines is `pre_existing` if the change only\n  fails to fix it, and `important` if the change re-exposes it.\n\nA severity only labels and orders a finding: never drop one for its severity.\nWhen the limit forces a cut, cut the lowest-ranked first. Most severe means\n`important`, then `pre_existing`, then `nit`.\n\nWrite each `summary` in two or three short sentences. Start with the problem as\na user of the code would see it. Next say where it happens and what sets it\noff. End with \"Fix:\" and the change to make, or what to check if you are not\nsure.\n\nBeyond Phase 2's dedup, if the same mistake is repeated in several places,\nreport it once and name the other places in its `summary`. Different mistakes\nstay separate findings, even when one change would fix them all.\n"
	tAo = "`important` (a bug that this change adds or makes worse, even if the trigger is rare), `pre_existing` (a bug that was there before this change) or `nit` (a bug that harms nobody). That is also the order, most severe first. Report a mistake repeated in several places once, and name the other places."
	tPe = tCo + "\n" + tUo + "\n" + tQ + "\n" + tV + "\n" + tZ + "\n" + tNE
	tTi = `The ` + agentTool + ` tool isn't available in this context, so the usual
multi-agent fan-out and subagent verify pass can't run. Work through every
angle below yourself, in this same context, in one pass — do not skip angles
for lack of fan-out. Re-check each candidate against the diff before keeping
it; drop anything you can't back up with a concrete failure scenario.
`
	tOi = `
State clearly in your summary that this was a single-pass review done without
the ` + agentTool + ` tool, not the full multi-agent fan-out, so whoever reads
it isn't misled about what actually ran.
`
	tRo = tHo + "\n" + tUo + "\n" + tQ + "\n" + tV + "\n" + tZ + "\n" + tNE
	tLo = tHo + "\n" + tCE
	tTo = `### Reuse

The angles above hunt for bugs; this one and the next two hunt for cleanup in
the changed code. Flag new code that re-implements something the codebase
already has — Grep shared/utility modules and files adjacent to the change,
and name the existing helper to call instead.
`
	tDe   = tYs + "\n" + tVs + "\n" + tKs
	tLoDE = tZs + "\n" + tXs
	tDo   = x(`Take one more pass (same context — no subagent) as a fresh reviewer who has the deduplicated list. Re-read
the diff and enclosing functions looking ONLY for defects not already listed.
Do not re-derive or re-confirm anything already there — the job is gaps. Focus
on what the first pass tends to miss: moved/extracted code that dropped a guard
or anchor; second-tier footguns (dataclass default evaluated once, ‵hash()‵
non-determinism, lock-scope shrink, predicate methods with side effects);
setup/teardown asymmetry in tests; config defaults flipped.

Surface **up to 8 additional candidates**, each naming a defect not already on
the list. If nothing new, return nothing from this phase — do not pad.
`)
)

// ge: the conventions note of the bugs-only recipes.
func tGe(e string) string {
	return x(`Conventions candidates use ` + e + ` ‵file‵/‵line‵/‵summary‵ shape; in
‵failure_scenario‵, state which CLAUDE.md rule is broken instead of a crash.
Correctness bugs always outrank conventions findings when the output cap
forces a cut.
`)
}

// outputOpts are the options of an output contract (yo, wo).
type outputOpts struct {
	severity   bool
	categories string
}

// we: severity, categories correctness and conventions.
var tWe = &outputOpts{severity: true, categories: "`correctness`, `conventions`"}

// outputFn is an output contract: yo (a JSON array in the reply) or wo
// (the ReportFindings call).
type outputFn func(e limit, o *outputOpts) string

// yo: the JSON array the text review returns.
func outputJSON(e limit, o *outputOpts) string {
	sev := o != nil && o.severity
	var b strings.Builder
	b.WriteString("## Output\n\nReturn findings as a JSON array ")
	if e.all() {
		b.WriteString("with one object for every finding that survives, no maximum")
	} else {
		b.WriteString("of at most " + string(e) + " " + plural(e.n(), "object", "objects"))
	}
	b.WriteString(":\n\n```json\n[\n  {\n    \"file\": \"path/to/file.ext\",\n    \"line\": 123,\n    \"summary\": \"")
	if sev {
		b.WriteString("the problem, where it happens and what sets it off. Fix: the change to make")
	} else {
		b.WriteString("one-sentence statement of the bug")
	}
	b.WriteString("\",\n    \"failure_scenario\": \"concrete inputs/state → wrong output/crash\"")
	if sev {
		b.WriteString(",\n    \"severity\": \"one of: important, nit, pre_existing\"")
	}
	b.WriteString("\n  }\n]\n```\n\n")
	if sev {
		b.WriteString(tGo + "\n")
	}
	b.WriteString("Ranked most-severe first. ")
	if e.all() {
		b.WriteString("Keep every finding that survives. There is no maximum.")
	} else {
		b.WriteString("If more than " + string(e) + " survive, keep the " + string(e) + " most\nsevere.")
	}
	b.WriteString(" If nothing survives verification, return `[]`. Do not call the\n" + reportTool + " tool even if it is available - this review's\noutput contract is the JSON block above.\n")
	return b.String()
}

// wo: the ReportFindings call of an inline review.
func outputTool(e limit, o *outputOpts) string {
	sev := o != nil && o.severity
	cats := "`correctness`, `simplification`, `efficiency`,\n`reuse`, `altitude`, `conventions`"
	if o != nil && o.categories != "" {
		cats = o.categories
	}
	var b strings.Builder
	b.WriteString("## Output\n\nCall the " + reportTool + " tool once to report this review's results\nwith `{level, findings}`. `findings` is ")
	if e.all() {
		b.WriteString("every finding that survives, no maximum,")
	} else {
		b.WriteString("at most " + string(e) + " " + plural(e.n(), "entry", "entries"))
	}
	b.WriteString(" ranked\nmost-severe first; each entry has `file`, `line`, `summary`,\n`short_summary` — the claim compressed to ≤60 characters, no rationale\nor consequence clause — `failure_scenario`, ")
	if sev {
		b.WriteString("`severity`, ")
	}
	b.WriteString("and `category` — a short kebab-case slug for the angle\nthat produced it (" + cats + ", or a more specific slug like\n`test-coverage` when one fits better) — plus `verdict` when a verify pass\nproduced one. ")
	if e.all() {
		b.WriteString("Keep every finding that survives. There is no maximum.")
	} else {
		b.WriteString("If more than " + string(e) + " survive, keep the " + string(e) + " most severe.")
	}
	b.WriteString(" If\nnothing survives verification, call it with an empty array. Do not also print\nthe findings as text, and do not create or publish an artifact of the review -\nthe tool call is the report.\n")
	if sev {
		b.WriteString("\n" + tGo)
	}
	return b.String()
}

// at: the low cells ("low", and "bugs-low-v1" with bugs).
func cellLow(tool bool, o limit, bugs bool) string {
	if o == "" {
		o = "4"
	}
	var b strings.Builder
	b.WriteString("`low effort → 1 diff pass")
	if bugs {
		b.WriteString(" (bugs)")
	}
	b.WriteString(" → no verify → " + dLabel(o) + "`\n\n## Turn 1 — read\n\nOne tool call: read the unified diff (`git diff ")
	if bugs {
		b.WriteString("origin/HEAD")
	} else {
		b.WriteString("@{upstream}")
	}
	b.WriteString("...HEAD; git diff HEAD`\nto cover both committed and uncommitted changes, or `git diff main...HEAD` /\nthe target passed as an argument). Skip test/fixture\nhunks (`test/`, `spec/`, `__tests__/`, `*_test.*`, `*.test.*`,\n`fixtures/`, `testdata/`) — test-file changes are not reviewed at this level.\nNo subagents, no full-file reads.\n\n## Turn 2 — findings\n\nFlag runtime-correctness bugs visible from the hunk alone: inverted/wrong\ncondition, off-by-one, null/undefined deref where adjacent lines show the value\ncan be absent, removed guard, falsy-zero check, missing `await`,\nwrong-variable copy-paste, error swallowed in a catch that should propagate.")
	if !bugs {
		b.WriteString("\nAlso flag — still from the hunk alone — new code that duplicates an existing\nhelper visible in the diff context, and dead code the diff leaves behind.")
	}
	b.WriteString("\n\nDo **not** flag style, naming, perf, missing tests, or anything outside the\nhunk.\n\n")
	if tool {
		b.WriteString("Report " + feLabel(o) + ", most-severe first, in one\n" + reportTool + " call with `{level, findings}` — each entry has\n`file`, `line`, `summary`, `short_summary` (≤60 characters), ")
		if bugs {
			b.WriteString("`severity`, ")
		}
		b.WriteString("and\n`failure_scenario`.")
		if bugs {
			b.WriteString(" Every entry's `severity` is one of " + tAo + " End each `summary` with \"Fix:\" and the change to make, or what to check if you are not sure.")
		}
		b.WriteString(" If nothing qualifies, call it with an empty findings\narray. Do not also print the findings as text.\n")
	} else {
		b.WriteString("Output " + feLabel(o) + ", most-severe first, one line each:\n`path/to/file.ext:123 — ")
		if bugs {
			b.WriteString("important|pre_existing|nit — ")
		}
		b.WriteString("what's wrong and the concrete failure")
		if bugs {
			b.WriteString(". Fix: the change to make, or what to check if you are not sure")
		}
		b.WriteString("`.")
		if bugs {
			b.WriteString(" Every line carries one of those three words: " + tAo)
		}
		b.WriteString(" If nothing\nqualifies, output exactly `(none)`. Do not call the\n" + reportTool + " tool even if it is available.\n")
	}
	return b.String()
}

// bo: the "low-sonnet5" cell.
func cellLowSonnet5(tool bool) string {
	head := "`low effort → 1 diff pass → no verify → ≥min(files,4) findings`\n\n## Turn 1 — read\n\nOne tool call: read the unified diff (`git diff @{upstream}...HEAD; git diff HEAD`\nto cover both committed and uncommitted changes, or `git diff main...HEAD` /\nthe target passed as an argument). Skip test/fixture\nhunks (`test/`, `spec/`, `__tests__/`, `*_test.*`, `*.test.*`,\n`fixtures/`, `testdata/`) — test-file changes are not reviewed at this level.\nNo subagents, no full-file reads.\n\n## Turn 2 — findings\n\nFlag runtime-correctness bugs visible from the hunk alone: inverted/wrong\ncondition, off-by-one, null/undefined deref where adjacent lines show the value\ncan be absent, removed guard, falsy-zero check, missing `await`,\nwrong-variable copy-paste, error swallowed in a catch that should propagate.\nAlso flag — still from the hunk alone — new code that duplicates an existing\nhelper visible in the diff context, and dead code the diff leaves behind.\n\nDo **not** flag style, naming, perf, missing tests, or anything outside the\nhunk.\n\n"
	if tool {
		return head + "Target **min(files_changed, 4) findings**, most-severe first, reported\nin one " + reportTool + " call with `{level, findings}` — each\nentry has `file`, `line`, `summary`, `short_summary` (≤60 characters),\nand `failure_scenario`. If you have fewer, do one more pass focused on the\nlargest changed file and on any **removed** code blocks. Call it with an\nempty findings array only if the diff is trivially correct after that pass.\nDo not also print the findings as text.\n"
	}
	return head + "Target **min(files_changed, 4) findings**, most-severe first, one\nline each: `path/to/file.ext:123 — what's wrong and the concrete failure`.\nIf you have fewer, do one more pass focused on the largest changed file\nand on any **removed** code blocks. Output `(none)` only if the diff is\ntrivially correct after that pass.\n"
}

// rt: a recipe run without the Agent tool, in one pass.
type inlineRecipe struct {
	tag, leadIn string
	angleCount  int
	angles      string
	cap         limit
	output      outputFn
	sweepFocus  string
	bugsOnly    bool
}

func (r inlineRecipe) render() string {
	w := ""
	if r.sweepFocus != "" {
		w = "\n## Phase 3 — Sweep for gaps\n\nTake one more pass yourself (same context, no subagent) as a fresh reviewer\nwho has the deduplicated list. Re-read the diff and enclosing functions\nlooking ONLY for defects not already listed: " + r.sweepFocus + "\n"
	}
	phase0, short, note := tF, "one-line", tZ2
	var oo *outputOpts
	if r.bugsOnly {
		phase0, short, note, oo = tOE, "short", tGe("the same"), tWe
	}
	fo := ""
	if r.bugsOnly {
		fo = tFo + "\n"
	}
	n := strconv.Itoa(r.angleCount)
	return "`" + r.tag + "`\n\n" + r.leadIn + "\n\n" + tTi + "\n" + phase0 +
		"## Phase 1 — Find candidates (" + n + " angles, single pass)\n\nWork through **" + n + " angles** yourself, in sequence, in this same\ncontext — do not spawn subagents. Each surfaces candidate findings with\n`file`, `line`, a " + short + " `summary`, and a concrete `failure_scenario`.\n\n" +
		r.angles + "\n" + note + "\n## Phase 2 — Dedup and self-check (no subagent verify)\n\nDedup near-duplicates (same defect, same location, same reason → keep one).\nRe-check each remaining candidate yourself against the diff before keeping it.\n" +
		w + "\n" + fo + r.output(r.cap, oo) + tOi
}

const (
	leadPrecisionMedium = "You are reviewing for **precision** at medium effort: every finding you surface\nshould be one a maintainer would act on."
	leadRecallHigh      = "You are reviewing for **recall** at high effort: catch every real bug a careful\nreviewer would catch in one sitting. At this level, catching real bugs matters\nmore than avoiding false positives. Err on the side of surfacing."
)

// ko: the "medium" cell.
func cellMedium(out outputFn, agent bool, n limit) string {
	if n == "" {
		n = "8"
	}
	if !agent {
		return inlineRecipe{tag: "medium effort → " + agentTool + " tool unavailable → single-pass inline → " + dLabel(n),
			leadIn: leadPrecisionMedium, angleCount: 8, angles: tPe, cap: n, output: out}.render()
	}
	return "`medium effort → 3+5 angles × 6 candidates → 1-vote verify → " + dLabel(n) + "`\n\n" + leadPrecisionMedium + "\n\n" + tF +
		"\n## Phase 1 — Find candidates (3 correctness angles + 3 cleanup angles + 1 altitude angle + 1 conventions angle, up to 6 each)\n\nRun **8 independent finder angles** via the " + agentTool + " tool. Each\nsurfaces **up to 6 candidate findings** with `file`, `line`, a one-line\n`summary`, and a concrete `failure_scenario`. " + tIt + "\n\n" +
		tPe + "\n" + tZ2 + "\nPass every candidate with a nameable failure scenario through — finders that\nsilently drop half-believed candidates bypass the verify step and are the\ndominant cause of misses.\n\n" + tPo + "\n" + out(n, nil)
}

// Co: the "high" cell.
func cellHigh(out outputFn, agent bool, n limit) string {
	if n == "" {
		n = "10"
	}
	if !agent {
		return inlineRecipe{tag: "high effort → " + agentTool + " tool unavailable → single-pass inline → " + dLabel(n),
			leadIn: leadRecallHigh, angleCount: 8, angles: tPe, cap: n, output: out}.render()
	}
	return "`high effort → 3+5 angles × 6 candidates → 1-vote verify (recall-biased) → " + dLabel(n) + "`\n\n" + leadRecallHigh + "\n\n" + tF +
		"\n## Phase 1 — Find candidates (3 correctness angles + 3 cleanup angles + 1 altitude angle + 1 conventions angle, up to 6 each)\n\nRun **8 independent finder angles** via the " + agentTool + " tool. Each\nsurfaces **up to 6 candidate findings** with `file`, `line`, a one-line\n`summary`, and a concrete `failure_scenario`. " + tIt + "\n\n" +
		tPe + "\n" + tZ2 + "\nPass every candidate with a nameable failure scenario through — finders that\nsilently drop half-believed candidates bypass the verify step and are the\ndominant cause of misses.\n\n" + tZsVerify + "\n" + out(n, nil)
}

// lt: the "xhigh" and "max" cells (bugs: "bugs-conventions-max-v1").
func cellRecall(level string, bugs bool, out outputFn, agent bool, h limit) string {
	if h == "" {
		h = "15"
	}
	effortWord := "extra-high"
	if level == "max" {
		effortWord = "maximum"
	}
	lead := "You are reviewing for **recall** at " + effortWord + " effort: catch every real bug. At\nthis level, catching real bugs matters more than avoiding false positives — a\nmissed bug ships. Err on the side of surfacing."
	angles, count := tRo, 10
	if bugs {
		angles, count = tLo, 6
	}
	if !agent {
		return inlineRecipe{tag: level + " effort → " + agentTool + " tool unavailable → single-pass inline → " + dLabel(h),
			leadIn: lead, angleCount: count, angles: angles, cap: h, output: out, sweepFocus: tMo, bugsOnly: bugs}.render()
	}
	split, phase0, extra, note := "5+5", tF, "3 cleanup angles + 1 altitude angle + ", tZ2
	var oo *outputOpts
	fo := ""
	if bugs {
		split, phase0, extra, note, oo, fo = "5+1", tOE, "", tGe("the output's"), tWe, tFo+"\n"
	}
	return "`" + level + " effort → " + split + " angles × 8 candidates → 1-vote verify → sweep → " + dLabel(h) + "`\n\n" + lead + "\n\n" + phase0 +
		"\n## Phase 1 — Find candidates (5 correctness angles + " + extra + "1 conventions angle, up to 8 each)\n\nRun **" + strconv.Itoa(count) + " independent finder angles** via the " + agentTool + " tool. Each\nsurfaces **up to 8 candidate findings**. Do NOT let one angle's conclusions\nsuppress another's — if two angles flag the same line for different reasons,\nrecord both. " + tIt + "\n\n" +
		angles + "\n" + note + "\n" + tPo + "\nThis is recall mode — a single non-REFUTED vote carries the finding. Do NOT\ndrop on uncertainty.\n\n" + tEi + "\n" + fo + out(h, oo)
}

// Ao: the "o48-low-v1" cell.
func cellO48Low(tool bool, o limit) string {
	if o == "" {
		o = "8"
	}
	n := 4
	if !o.all() {
		n = min(4, o.n())
	}
	ns := strconv.Itoa(n)
	head := "`low effort → 1 diff pass → no verify → " + dLabel(o) + "`\n\n## Turn 1 — read\n\nOne tool call: read the unified diff (`git diff @{upstream}...HEAD; git diff HEAD`\nto cover both committed and uncommitted changes, or `git diff main...HEAD` /\nthe target passed as an argument). No subagents, no full-file reads.\n\n## Turn 2 — findings\n\nFlag runtime-correctness bugs visible from the hunk alone: inverted/wrong\ncondition, off-by-one, null/undefined deref where adjacent lines show the value\ncan be absent, removed guard, falsy-zero check, missing `await`,\nwrong-variable copy-paste, error swallowed in a catch that should propagate.\nAlso flag — still from the hunk alone — new code that duplicates an existing\nhelper visible in the diff context, and dead code the diff leaves behind.\n\nDo **not** flag style, naming, perf, missing tests, or anything outside the\nhunk.\n\n"
	if tool {
		return head + "Report " + feLabel(o) + ", most-severe first, in one\n" + reportTool + " call with `{level, findings}` — each entry has\n`file`, `line`, `summary`, `short_summary` (≤60 characters), and\n`failure_scenario`.\nTarget at least min(files_changed, " + ns + ") findings — if you see fewer, widen to other hunks in the same diff before stopping. If fewer than " + ns + " genuine findings exist, report what you have. Do not also print the findings as text.\n"
	}
	return head + "Output " + feLabel(o) + ", most-severe first, one line each:\n`path/to/file.ext:123 — what's wrong and the concrete failure`.\nTarget at least min(files_changed, " + ns + ") findings — if you see fewer, widen to other hunks in the same diff before stopping. If fewer than " + ns + " genuine findings exist, emit what you have.\n"
}

// Le: an output contract with a floor of half the limit.
func withFloor(out outputFn, ceiling int) func(n limit, o *outputOpts) string {
	return func(n limit, o *outputOpts) string {
		c := ceiling
		if !n.all() {
			c = min(n.n(), ceiling)
		}
		h := max(1, c/2)
		s := out(n, o)
		s = strings.Replace(s, "## Output\n", "## Output\n\nTarget **at least "+strconv.Itoa(h)+" "+plural(h, "finding", "findings")+"**. If fewer genuine findings exist, emit what you have — do not invent to hit the floor.\n", 1)
		return strings.ReplaceAll(s, "nothing survives verification", "nothing survives")
	}
}

// xo: the "o48-med-v1" and "o48-high-v1" cells.
func cellO48Inline(tag, lead string, def int, out outputFn, h limit) string {
	if h == "" {
		h = lim(def)
	}
	return "`" + tag + " → " + dLabel(h) + "`\n\n" + lead + "\n\n" + tF +
		"\n## Phase 1 — Find candidates (3 correctness angles + 3 cleanup angles + 1 altitude angle + 1 conventions angle, up to 6 each)\n\nRun **8 independent finder angles** in sequence yourself, in THIS context — do NOT spawn subagents for them. Each\nsurfaces **up to 6 candidate findings** with `file`, `line`, a one-line\n`summary`, and a concrete `failure_scenario`.\n\n" +
		tDe + "\n" + tTo + "\n" + tQ + "\n" + tV + "\n" + tZ + "\n" + tNE + "\n" + tZ2 +
		"\nPass every candidate with a nameable failure scenario through — finders that\nsilently drop half-believed candidates are the dominant cause of misses.\n\n## Phase 2 — Dedup only (no verify)\n\nPool all candidates. Dedup near-duplicates only (same defect, same location, same reason → keep one). Do NOT run verifiers; do NOT re-judge. Sort by severity.\n\n" +
		withFloor(out, def)(h, nil)
}

func cellO48Med(out outputFn, h limit) string {
	return cellO48Inline("medium effort → 8 inline angles → dedup (no verify)",
		"You are reviewing for **correctness bugs**: surface every plausible bug. At this\nlevel, catching real bugs matters more than avoiding false positives — err on\nthe side of surfacing.", 8, out, h)
}

func cellO48High(out outputFn, h limit) string {
	return cellO48Inline("high effort → 8 inline angles → dedup (no verify)", leadRecallHigh, 10, out, h)
}

// Po: the "bugs-conventions-v1" cell.
func cellBugsConventions(out outputFn, o limit) string {
	if o == "" {
		o = "10"
	}
	return "`high effort → 4 inline angles (bugs + conventions) → dedup (no verify) → " + dLabel(o) + "`\n\n" + leadRecallHigh + "\n\n" + tOE +
		"\n## Phase 1 — Find candidates (3 correctness angles + 1 conventions angle, up to 6 each)\n\nRun **4 independent finder angles** in sequence yourself, in THIS context — do NOT spawn subagents for them. Each\nsurfaces **up to 6 candidate findings** with `file`, `line`, a short\n`summary`, and a concrete `failure_scenario`.\n\n" +
		tDe + "\n" + tCE + "\n" + tGe("the same") +
		"\nPass every candidate with a nameable failure scenario through — finders that\nsilently drop half-believed candidates are the dominant cause of misses.\n\n## Phase 2 — Dedup only (no verify)\n\nPool all candidates. Dedup near-duplicates only (same defect, same location, same reason → keep one). Do NOT run verifiers; do NOT re-judge. Give each finding that is left its `severity`, as Output defines it. Sort by severity.\n\n" +
		withFloor(out, 10)(o, tWe)
}

const leadRecallXhigh = "You are reviewing for **recall** at extra-high effort: catch every real bug. At\nthis level, catching real bugs matters more than avoiding false positives — a\nmissed bug ships. Err on the side of surfacing."

// ni: the "o48-xhigh-v1" cell.
func cellO48Xhigh(out outputFn, o limit) string {
	if o == "" {
		o = "15"
	}
	return "`xhigh effort → 10 inline angles → dedup (no verify) → sweep → " + dLabel(o) + "`\n\n" + leadRecallXhigh + "\n\n" + tF +
		"\n## Phase 1 — Find candidates (5 correctness angles + 3 cleanup angles + 1 altitude angle + 1 conventions angle, up to 8 each)\n\nRun **10 independent finder angles** in sequence yourself, in THIS context — do NOT spawn subagents for them. Each\nsurfaces **up to 8 candidate findings**. Do NOT let one angle's conclusions\nsuppress another's — if two angles flag the same line for different reasons,\nrecord both.\n\n" +
		tDe + "\n" + tLoDE + "\n" + tTo + "\n" + tQ + "\n" + tV + "\n" + tZ + "\n" + tNE + "\n" + tZ2 +
		"\n## Phase 2 — Dedup only (no verify)\n\nPool all candidates. Dedup near-duplicates only (same defect, same location, same reason → keep one). Do NOT run verifiers; do NOT re-judge. Sort by severity. Do NOT drop on uncertainty.\n\n## Phase 3 — Sweep for gaps\n\n" +
		tDo + "\n" + withFloor(out, 15)(o, nil)
}

// No: the "bugs-conventions-xhigh-v1" cell.
func cellBugsConventionsXhigh(out outputFn, o limit) string {
	if o == "" {
		o = "15"
	}
	return "`xhigh effort → 6 inline angles (bugs + conventions) → dedup (no verify) → sweep → " + dLabel(o) + "`\n\n" + leadRecallXhigh + "\n\n" + tOE +
		"\n## Phase 1 — Find candidates (5 correctness angles + 1 conventions angle, up to 8 each)\n\nRun **6 independent finder angles** in sequence yourself, in THIS context — do NOT spawn subagents for them. Each\nsurfaces **up to 8 candidate findings**. Do NOT let one angle's conclusions\nsuppress another's — if two angles flag the same line for different reasons,\nrecord both.\n\n" +
		tDe + "\n" + tLoDE + "\n" + tCE + "\n" + tGe("the output's") +
		"\nPass every candidate with a nameable failure scenario through — finders that\nsilently drop half-believed candidates are the dominant cause of misses.\n\n## Phase 2 — Dedup only (no verify)\n\nPool all candidates. Dedup near-duplicates only (same defect, same location, same reason → keep one). Do NOT run verifiers; do NOT re-judge. Sort by severity. Do NOT drop on uncertainty.\n\n## Phase 3 — Sweep for gaps\n\n" +
		tDo + "\nThen give each finding, the sweep's too, its `severity`, as Output defines it.\n\n" + withFloor(out, 15)(o, tWe)
}

// dt: the "o5-bmin" cell (always the ReportFindings call).
func cellMinimal(tool bool, e limit) string {
	if e == "" {
		e = "15"
	}
	submit := "every finding"
	if !e.all() {
		submit = "at most " + string(e) + " " + plural(e.n(), "finding", "findings")
	}
	// A review that reports in its reply gives one line per finding
	// (live 2.1.351 and 2.1.353, `claude -p` on claude-opus-5).
	how, after := "in your final reply, one line each, `file:line — severity — comment`", ""
	if tool {
		how = "via the " + reportTool + " tool, filling its fields as defined"
		after = "\nAfter the tool call, also restate the findings in your final reply — one line each, `file:line — summary` — so they stay visible in sessions that do not render tool output.\n"
	}
	return "`minimal prompt → single careful diff pass → " + dLabel(e) + "`\n\nYou are reviewing a pull request for real bugs. Run `git diff @{upstream}...HEAD` (or `git diff main...HEAD` / `git diff HEAD~1`\nif there's no upstream) to get the unified diff under review. If there are\nuncommitted changes, or the range diff is empty, also run `git diff HEAD` and\ninclude the working-tree changes in scope — the review often runs before the\ncommit. If a PR number, branch name, or file path was passed as an argument,\nreview that target instead. Treat this diff as the review scope.\n\nReview the diff as a careful senior engineer would: read every hunk, open the surrounding files for context as needed (Read, Grep, git log/blame/show), and hunt for correctness issues — wrong or inverted conditions, off-by-one, null/undefined dereference, missing `await`, dropped error handling, removed guards or validations, broken callers of changed functions, races. Prefer real failure modes over style; every finding needs a concrete scenario in which the code misbehaves.\n\nWhen you are done, submit " + submit + " " + how + " — for each: the file path and start line, a severity, and a comment that states the issue and the concrete scenario in which the code misbehaves. Quality over quantity: include everything you genuinely believe is a real issue, and nothing you don't.\n" + after

}
