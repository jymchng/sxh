// Package codereview is Claude Code 2.1.337's /code-review and /simplify
// skills (bundled skills; docs/cc-parity/code-review.md): the parsing of
// the typed arguments, the review recipe of each model family and effort
// level, the output contract (the ReportFindings call or a JSON array in
// the reply), the target, --fix, --comment and --max-findings sections,
// the notice of a reused level, and the formatting of a forked review's
// JSON result. The package is pure: the caller gives the environment
// (Env) and keeps the remembered level and limit.
package codereview

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Names of the skills.
const (
	Name         = "code-review"
	Alias        = "review"
	SimplifyName = "simplify"
)

// Levels are the effort levels, least first (Claude Code el).
var Levels = []string{"low", "medium", "high", "xhigh", "max"}

// MaxFindingsCap is the most findings a ReportFindings review reports
// (Claude Code $e).
const MaxFindingsCap = 32

// IsLevel reports whether s is an effort level.
func IsLevel(s string) bool {
	for _, l := range Levels {
		if l == s {
			return true
		}
	}
	return false
}

// ParseLevel reads a typed level (Claude Code TV): case and spaces do
// not matter and "med" is medium.
func ParseLevel(s string) string {
	o := strings.ToLower(strings.TrimSpace(s))
	if o == "med" {
		o = "medium"
	}
	if IsLevel(o) {
		return o
	}
	return ""
}

// Description is the skill's description (Claude Code Ai, without the
// ultra parts: the cloud review is not available in sxh), in the words
// of 2.1.346's skill list.
const Description = "Review the current diff, or a PR number/branch/path target, for correctness bugs (plus, from medium up on most models, broken CLAUDE.md rules; for cleanups, see /simplify) at the effort level given first, before any target (low|medium|high|xhigh|max: from few high-confidence findings to many, some uncertain); with no level given, it reuses the level you typed last. Pass --comment to post findings as inline PR comments, or --fix to apply them to the working tree after the review. Pass --max-findings <n> to report up to n findings, or --max-findings all for every finding. The choice stays until you pass --max-findings default."

// WhenToUse is the skill's when_to_use (Claude Code xi).
// 2.1.352 adds the --stack sentence (D352-01), which the skill
// listing shows after it.
const WhenToUse = "Use the max level only when the user, or instructions such as CLAUDE.md or a skill, explicitly ask for it, never on your own judgment: it is the costliest level and starts many reviewer subagents. Pass --stack when asked to review a whole stack of branches."

// ArgumentHint is the skill's argument hint (Claude Code Ii; 2.1.353's
// init message).
const ArgumentHint = "[low|medium|high|xhigh|max] [--fix] [--comment] [<pr#>|<branch>|<path>] [--include-nits] [--include-pre-existing] [--stack] [--max-findings <n>|all]"

// MenuDescription is the line of the "/" menu.
const MenuDescription = "Review the current diff or a PR for bugs"

// Args are the typed arguments (Claude Code Ne).
type Args struct {
	Explicit     string // the level typed first ("" = none)
	Target       string
	Comment, Fix bool
	Post         bool
	Unrecognized string // a first word that looks like a level but is not one
	Ultra        bool   // "ultra" first: the cloud review, which falls back to a local max review
	// MaxFindings is "" (not typed), "all", "default" or a number.
	MaxFindings        string
	MaxFindingsIgnored bool
	// IncludeNits and IncludePreExisting are --include-nits and
	// --include-pre-existing: they lift the filter of a review on Fable
	// or Opus 5.5+ below max (Claude Code 2.1.349, secondlook.go).
	IncludeNits, IncludePreExisting bool
	// Stack is --stack (Claude Code 2.1.352, stack.go): the checked-out
	// branch and those it is stacked on are reviewed in one run.
	Stack bool
}

var levelLike = regexp.MustCompile(`(?i)^(low|med|hig|xhi|max)[a-z]*$`)

// maxFindingsMatch is one match of Claude Code's Bo
// (/(^|\s)--max-findings(?:(?:\s*=\s*|\s+)(?!--)(\S+)|\s*=\S*)?(?=\s|$)/g):
// the span after the leading space and the value (hasValue false when
// the group did not take one).
type maxFindingsMatch struct {
	start, end int
	value      string
	hasValue   bool
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func scanMaxFindings(s string) []maxFindingsMatch {
	const flag = "--max-findings"
	var out []maxFindingsMatch
	i := 0
	for i < len(s) {
		j := strings.Index(s[i:], flag)
		if j < 0 {
			break
		}
		p := i + j
		if p > 0 && !isSpace(s[p-1]) {
			i = p + 1
			continue
		}
		q := p + len(flag)
		end, val, has, ok := -1, "", false, false
		valueAt := func(k int) (int, bool) { // (?!--)(\S+)
			if k >= len(s) || isSpace(s[k]) || strings.HasPrefix(s[k:], "--") {
				return 0, false
			}
			e := k
			for e < len(s) && !isSpace(s[e]) {
				e++
			}
			return e, true
		}
		// \s*=\s* then the value
		k := q
		for k < len(s) && isSpace(s[k]) {
			k++
		}
		if k < len(s) && s[k] == '=' {
			k2 := k + 1
			for k2 < len(s) && isSpace(s[k2]) {
				k2++
			}
			if e, good := valueAt(k2); good {
				end, val, has, ok = e, s[k2:e], true, true
			}
		}
		// \s+ then the value
		if !ok && q < len(s) && isSpace(s[q]) {
			k2 := q
			for k2 < len(s) && isSpace(s[k2]) {
				k2++
			}
			if e, good := valueAt(k2); good {
				end, val, has, ok = e, s[k2:e], true, true
			}
		}
		// \s*=\S*
		if !ok && k < len(s) && s[k] == '=' {
			e := k + 1
			for e < len(s) && !isSpace(s[e]) {
				e++
			}
			end, ok = e, true
		}
		// nothing more: the flag must end there
		if !ok && (q == len(s) || isSpace(s[q])) {
			end, ok = q, true
		}
		if !ok {
			i = p + 1
			continue
		}
		out = append(out, maxFindingsMatch{start: p, end: end, value: val, hasValue: has})
		i = max(end, p+1)
	}
	return out
}

// stripFlags is Claude Code st: the first word, the flags found and the
// rest with them removed.
func stripFlags(e string, flags []string) (first string, found map[string]bool, rest string) {
	n := strings.TrimSpace(e)
	if f := strings.Fields(n); len(f) > 0 && !isSpace(n[0]) {
		first = f[0]
	}
	found = map[string]bool{}
	u := n
	for _, f := range flags {
		tok := "--" + f
		fields := strings.Fields(u)
		var kept []string
		hit := false
		for _, t := range fields {
			if t == tok {
				hit = true
				continue
			}
			kept = append(kept, t)
		}
		if hit {
			found[f] = true
			u = strings.Join(kept, " ")
		}
	}
	return first, found, u
}

// cleanTarget is Claude Code ct: the target's first word loses its
// backticks and a leading "#".
func cleanTarget(words []string) string {
	if len(words) == 0 {
		return ""
	}
	first := strings.TrimPrefix(strings.ReplaceAll(words[0], "`", ""), "#")
	out := []string{}
	for _, w := range append([]string{first}, words[1:]...) {
		if w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// ParseArgs reads the typed arguments (Claude Code Ne).
func ParseArgs(e string) Args {
	rawFirst, _, _ := stripFlags(e, nil)
	matches := scanMaxFindings(e)
	stripped := e
	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		stripped = stripped[:m.start] + stripped[m.end:]
	}
	_, flags, rest := stripFlags(stripped, []string{"comment", "fix", "post", "no-post", "include-nits", "include-pre-existing", "stack"})
	a := Args{Comment: flags["comment"], Fix: flags["fix"], Post: flags["post"],
		IncludeNits: flags["include-nits"], IncludePreExisting: flags["include-pre-existing"], Stack: flags["stack"]}
	if len(matches) > 0 {
		m := matches[len(matches)-1]
		w := strings.ToLower(m.value)
		switch {
		case w == "all" || w == "default":
			a.MaxFindings = w
		case isDigits(w):
			if n, err := strconv.ParseFloat(w, 64); err == nil && n > 0 && n <= 9007199254740991 {
				a.MaxFindings = strconv.FormatInt(int64(n), 10)
			}
		}
		a.MaxFindingsIgnored = a.MaxFindings == ""
	}
	words := strings.Fields(rest)
	first := ""
	if len(words) > 0 {
		first = words[0]
	}
	if strings.ToLower(rawFirst) == "ultra" {
		a.Ultra = true
		a.Target = cleanTarget(tail(words))
		return a
	}
	if strings.ToLower(first) != "ultra" {
		if lv := ParseLevel(first); lv != "" {
			a.Explicit = lv
			a.Target = cleanTarget(tail(words))
			return a
		}
	}
	if levelLike.MatchString(first) {
		a.Unrecognized = first
	}
	a.Target = cleanTarget(words)
	return a
}

func tail(w []string) []string {
	if len(w) == 0 {
		return nil
	}
	return w[1:]
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Cell is one recipe of a model family and level (Claude Code te).
type Cell struct {
	ID string
	// ModelEffort is the reasoning effort of the review: "" uses the
	// level itself.
	ModelEffort      string
	FinderBudgetHint bool
	MeasuredExternal bool
}

// Family names: the families with their own recipes; every other
// model, Claude Code's or not, is "default".
const (
	FamilyDefault  = "default"
	FamilySonnet5  = "claude-sonnet-5"
	FamilyOpus48   = "claude-opus-4-8"
	FamilyOpus5    = "claude-opus-5"
	defaultFamilyS = FamilyDefault
)

var cells = map[string]map[string]Cell{
	FamilyDefault: {
		"low":    {ID: "bugs-low-v1"},
		"medium": {ID: "bugs-conventions-v1", MeasuredExternal: true},
		"high":   {ID: "bugs-conventions-v1", MeasuredExternal: true},
		"xhigh":  {ID: "bugs-conventions-xhigh-v1", MeasuredExternal: true},
		"max":    {ID: "bugs-conventions-max-v1"},
	},
	// Claude Code 2.1.346 (live, 2026-12-13): claude-sonnet-5 and
	// claude-opus-4-8 run the default recipes (their own, with the "10
	// independent finder angles" and "correctness bugs" texts, are gone
	// from the binary), and claude-opus-5 keeps only its minimal prompt
	// at medium and high.
	FamilyOpus5: {
		"low":    {ID: "bugs-low-v1"},
		"medium": {ID: "o5-bmin", MeasuredExternal: true},
		"high":   {ID: "o5-bmin", MeasuredExternal: true},
		"xhigh":  {ID: "bugs-conventions-xhigh-v1", MeasuredExternal: true},
		"max":    {ID: "bugs-conventions-max-v1"},
	},
}

var dateSuffix = regexp.MustCompile(`-\d{8}$`)

// Family is the recipe family of a model (Claude Code Me): the model's
// canonical name when it has recipes of its own, "default" otherwise.
func Family(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.IndexByte(m, '['); i >= 0 {
		m = m[:i]
	}
	m = strings.TrimPrefix(m, "anthropic/")
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	m = strings.TrimPrefix(m, "us.anthropic.")
	m = strings.TrimPrefix(m, "anthropic.")
	m = dateSuffix.ReplaceAllString(m, "")
	m = strings.TrimSuffix(m, "-v1:0")
	m = strings.TrimSuffix(m, "@latest")
	if _, ok := cells[m]; ok {
		return m
	}
	return FamilyDefault
}

// CellOf is the recipe of a family and level.
func CellOf(family, level string) Cell {
	f, ok := cells[family]
	if !ok {
		f = cells[FamilyDefault]
	}
	return f[level]
}

// ReviewEffort is the reasoning effort a review at level runs with
// (Claude Code ut).
func ReviewEffort(family, level string) string {
	c := CellOf(family, level)
	if c.ModelEffort != "" {
		return c.ModelEffort
	}
	return level
}

// Mode is how the review reports (Claude Code pt): "" in a reply (the
// text recipe, run in a forked subagent), "spawn" with the ReportFindings
// call, inline in the conversation (CLAUDE_CODE_REPORT_FINDINGS).
// Claude Code's "offer" and "message" modes belong to claude.ai and the
// desktop app.
const (
	ModeText  = ""
	ModeSpawn = "spawn"
)

// Env is what a review prompt depends on besides the arguments.
type Env struct {
	// Model is the session's model; SessionEffort its effective
	// reasoning effort ("" when the model has none: the review runs at
	// medium, as Claude Code's does).
	Model         string
	SessionEffort string
	// Mode is ModeText or ModeSpawn.
	Mode string
	// Agent is true when the Agent tool is available to the review.
	Agent bool
	// LastLevel and LastMaxFindings are what the user typed last
	// (codeReviewLastEffort, codeReviewLastMaxFindings).
	LastLevel       string
	LastMaxFindings string
	// RemoteHost is the host of the repository's origin remote ("" when
	// unknown).
	RemoteHost string
	// DiffLines counts the changed lines of a range ("" for
	// @{upstream}...HEAD), for the finder budget; ok false when git
	// cannot tell.
	DiffLines func(rangeSpec string) (n int, ok bool)
	// ReadDenyPaths are the paths of the Read deny rules in effect, as
	// the rules write them, for the note under a target that is read
	// through git.
	ReadDenyPaths []string
	// ReviewMD is the REVIEW.md section of the review (reviewmd.go), ""
	// when there is none; willRunAsFork tells how the review reports.
	ReviewMD func(target string, willRunAsFork bool) string
	// Terminal is a session a terminal draws (not -p): Claude Code
	// names mistyped flags and what --stack found there only (2.1.349,
	// 2.1.352). The filter of findings applies under -p too since
	// 2.1.352 (D352-54).
	Terminal bool
	// Stack is what DetectStack found of the checked-out branch's stack,
	// nil when nothing.
	Stack *Stack
}

// lastLevel is Claude Code wt: the level typed last, when none is typed.
func (a Args) lastLevel(env Env) string {
	if a.Explicit == "" && !a.Ultra && IsLevel(env.LastLevel) {
		return env.LastLevel
	}
	return ""
}

// Level is the level a review runs at (Claude Code Vo): "max" for ultra,
// the typed level, the one typed last, else the session's effort.
func (a Args) Level(env Env) string {
	h := ""
	switch {
	case a.Ultra:
		h = "max"
	case a.Explicit != "":
		h = a.Explicit
	default:
		h = a.lastLevel(env)
	}
	f := h
	if f == "" {
		f = env.SessionEffort
	}
	switch {
	case f == "":
		return "medium"
	case IsLevel(f):
		return f
	}
	return "high"
}

// findingsLimit is Claude Code qo.
type findingsLimit struct {
	asked, stated limit
	reused        bool
}

func (a Args) findingsLimit(env Env, cell string, tool bool) findingsLimit {
	h := env.LastMaxFindings
	reusable := h == "all" || (isDigits(h) && h != "0")
	reused := a.MaxFindings == "" && cell != "low-sonnet5" && reusable
	var f limit
	switch {
	case reused:
		f = limit(h)
	case a.MaxFindings == "default":
	default:
		f = limit(a.MaxFindings)
	}
	w := f
	if cell == "low-sonnet5" {
		w = ""
	} else if (tool || cell == "o5-bmin") && (f.all() || (f != "" && f.n() > MaxFindingsCap)) {
		w = lim(MaxFindingsCap)
	}
	return findingsLimit{asked: f, stated: w, reused: reused}
}

// limitNotice is Claude Code Yo; who is "you" or "the user".
func (l findingsLimit) notice(ignored bool, who string) string {
	var u []string
	if ignored {
		s := "`--max-findings` was ignored: type a whole number above zero, `all`, or `default` after it."
		if !l.reused {
			s += " Using the usual limit."
		}
		u = append(u, s)
	}
	f := fmt.Sprintf("This review reports at most %d findings, so the limit is %d here.", MaxFindingsCap, MaxFindingsCap)
	switch {
	case l.asked != "" && l.stated == "":
		u = append(u, "`--max-findings` does not change this review: low effort here has no maximum.")
	case l.stated != l.asked:
		if l.reused {
			w := "The user"
			if who == "you" {
				w = "You"
			}
			u = append(u, w+" set `--max-findings "+string(l.asked)+"` last time. "+f)
		} else {
			u = append(u, f)
		}
	case l.reused && l.asked != "":
		if l.asked.all() {
			u = append(u, "Reporting every finding, as "+who+" chose last time with `--max-findings all`.")
		} else {
			u = append(u, "Reporting up to "+string(l.asked)+" "+plural(l.asked.n(), "finding", "findings")+", the limit "+who+" set last time with `--max-findings`.")
		}
	}
	return strings.Join(u, " ")
}

// cellText is Claude Code di.
func cellText(cell string, out outputFn, agent, tool bool, stated limit) string {
	switch cell {
	case "low":
		return cellLow(tool, stated, false)
	case "bugs-low-v1":
		return cellLow(tool, stated, true)
	case "low-sonnet5":
		return cellLowSonnet5(tool)
	case "medium":
		return cellMedium(out, agent, stated)
	case "high":
		return cellHigh(out, agent, stated)
	case "xhigh":
		return cellRecall("xhigh", false, out, agent, stated)
	case "max":
		return cellRecall("max", false, out, agent, stated)
	case "bugs-conventions-max-v1":
		return cellRecall("max", true, out, agent, stated)
	case "o48-low-v1":
		return cellO48Low(tool, stated)
	case "o48-med-v1":
		return cellO48Med(out, stated)
	case "o48-high-v1":
		return cellO48High(out, stated)
	case "o48-xhigh-v1":
		return cellO48Xhigh(out, stated)
	case "bugs-conventions-v1":
		return cellBugsConventions(out, stated)
	case "bugs-conventions-xhigh-v1":
		return cellBugsConventionsXhigh(out, stated)
	case "o5-bmin":
		return cellMinimal(tool, stated)
	}
	return ""
}

const severityInWords = "Open each finding's text with its severity in words, never with an emoji:\n\"Important:\", \"Pre-existing (not from this change, not blocking):\" or \"Nit (optional):\"."

// githubComment is Claude Code mi.
func githubComment(bugs bool) string {
	sev := ""
	if bugs {
		sev = " " + severityInWords
	}
	return "\n\n## Posting to GitHub (--comment)\n\nThe `--comment` flag was passed. After producing the findings list, if the\nreview target is a GitHub PR, post each finding as an inline PR comment via\n`mcp__github_inline_comment__create_inline_comment` (one call per finding;\ninclude a suggestion block only when it fully fixes the issue)." + sev + " If that tool\nis not available in this session, fall back to `gh api` (repos/{owner}/{repo}/pulls/{pr}/comments)\nor print the findings instead. If the target is not a PR, print the findings\nto the terminal and note that `--comment` was ignored.\n"
}

// gitlabComment is Claude Code fi.
func gitlabComment(target string, bugs bool) string {
	n, s := gitlabIID(target), gitlabProject(target)
	h := ""
	if s != "" {
		h = " -R " + s
	}
	cmd := "glab mr note"
	if n != "" {
		cmd += " " + n
	}
	cmd += h + ` -m "<body>"`
	where := ""
	if s == "" {
		where = " from inside that project's checkout"
	}
	sev := ""
	if bugs {
		sev = " " + severityInWords
	}
	return "\n\n## Posting to GitLab (--comment)\n\nThe `--comment` flag was passed. After producing the findings list, if the\nreview target is a GitLab merge request, post the findings as one general MR\nnote via `" + cmd + "`" + where + "\n(every finding with its file:line, the issue, and the suggested fix)." + sev + " glab has no single verb for line-anchored\ncomments; those require `glab api projects/:id/merge_requests/:iid/discussions`,\nso post the general note unless the user asks for inline threads. If glab is\nnot available in this session, print the findings instead. If the target is\nnot an MR, print the findings to the terminal and note that `--comment` was\nignored.\n"
}

const reReport = "call " + reportTool + " again with the same findings, each\ncarrying an `outcome`: `fixed`, `no_change_needed` (the finding was wrong or\nalready handled), or `skipped` (real but not applied). Do not repeat the\nfindings as text"

// fixedLater is Claude Code gi.
const fixedLater = "\n\n## If findings are fixed later\n\nWhenever reported findings get fixed later in this session - the user asks you\nto fix them, or later work fixes them incidentally - you MUST " + reReport + ".\nMake that call immediately after the fixes land, before any prose summary; the\nhost UI's per-finding status updates only from it, and without it the findings\nstay marked unresolved.\n"

// applyFixes is Claude Code ki.
func applyFixes(tool, bugs, hides bool) string {
	n := "Finish with a brief summary of what was fixed\nand what was skipped."
	if tool {
		n = "Then " + reReport + "; after the call, give one line per skipped finding saying why."
	}
	kind := " — correctness bugs and reuse/simplification/efficiency cleanups alike"
	if bugs {
		kind = ", whatever its kind or severity"
	}
	if hides {
		// A review whose minor findings are hidden fixes the shown ones
		// (2.1.353, live).
		kind = ""
	}
	return "\n\n## Applying fixes (--fix)\n\nThe `--fix` flag was passed. After producing the findings list, apply the\nfindings to the working tree instead of stopping at the report: fix each one\ndirectly" + kind + ".\nSkip any finding whose fix would change intended behavior, require changes well\noutside the reviewed diff, or that you judge to be a false positive — note the\nskip rather than arguing with it. " + n + "\n"
}

// preamble is Claude Code Di: what to tell the user about the level.
func preamble(a Args, gitlab bool, last, level string, fork bool) string {
	b := ""
	switch {
	case a.Comment && gitlab:
		b = "when the target is a GitLab merge request, your `--comment` is what posts the findings as one general MR note via glab"
	case a.Comment:
		b = "when the target is a GitHub PR, your `--comment` is what posts the findings as inline PR comments"
	case gitlab:
		b = "this local review will not post to GitLab; `--comment` is the flag that posts local findings as a general MR note"
	default:
		b = "this local review will not post to GitHub; `--comment` is the flag that posts local findings as inline PR comments"
	}
	k := func(e string) string {
		if a.Post {
			return e + "(The typed `--post` applies only to the `/code-review ultra` cloud review and was ignored — " + b + ". Tell the user this in one short line.)\n\n"
		}
		return e
	}
	if a.Ultra {
		// The cloud review is not available here (Claude Code without
		// claude.ai access and without ultrareview).
		if a.Fix {
			return k("(Running a local " + level + "-effort review and applying its findings.)\n\n")
		}
		return k("(ultra (cloud review) isn't available in this environment — see https://code.claude.com/docs/en/ultrareview. Falling back to a local " + level + "-effort review.)\n\n")
	}
	const typing = "typing a level (for example `/code-review high`) changes it"
	tell := func(e string) string {
		if fork {
			return "(" + e + " Open your report with one short line telling the user this, and that " + typing + "; that opening line reaches them with the findings.)\n\n"
		}
		return "(" + e + " Tell the user this in one short line as you begin, including that " + typing + ".)\n\n"
	}
	if a.Unrecognized != "" {
		e := `Ignoring unrecognized effort "` + a.Unrecognized + `"; valid: ` + strings.Join(Levels, ", ") + ". Using " + level
		if last == level {
			e += ", the level the user typed last time"
		}
		e += "."
		if last != "" {
			return k(tell(e))
		}
		return k("(" + e + ")\n\n")
	}
	if last != "" {
		e := "reusing " + last + ", the level the user typed last time"
		if level != last {
			e += "; running at " + level + " here"
		}
		return k(tell("No effort level given — " + e + "."))
	}
	return k("")
}

// finderBudget is Claude Code Pi.
func finderBudget(env Env, family, level, target string) string {
	if !CellOf(family, level).FinderBudgetHint || env.DiffLines == nil {
		return ""
	}
	spec := ""
	if target != "" {
		spec = RangeTarget(target)
		if spec == "" {
			return ""
		}
	}
	h, ok := env.DiffLines(spec)
	if !ok || h <= 0 {
		return ""
	}
	u := max(2, min(8, int(math.Ceil(float64(h)/150))))
	if target == "" {
		return fmt.Sprintf("The committed diff (@{upstream}...HEAD) is about %d lines. Uncommitted changes aren't counted here, so treat this as a floor — start with about %d finder subagents (min 2, max 8) and scale up if Phase 0 finds additional working-tree scope.\n\n", h, u)
	}
	return fmt.Sprintf("This diff is about %d lines. Spawn about %d finder subagents (min 2, max 8) — scale your investigation depth to the diff size rather than using a fixed large fleet.\n\n", h, u)
}

var describeSuffix = regexp.MustCompile(`(?i)-g[0-9a-f]+[~^@\d-]*$`)

// RangeTarget is Claude Code ht: the target when it is a revision range
// ("a...b" or "a..b"), "" otherwise.
func RangeTarget(e string) string {
	if len(e) > 256 || describeSuffix.MatchString(e) {
		return ""
	}
	word := func(s string, i int) int { // [@\w](?:[@\w/~^-]|\.(?!\.))*
		if i >= len(s) || !isWordAt(s[i]) {
			return -1
		}
		i++
		for i < len(s) {
			c := s[i]
			switch {
			case isWordAt(c) || c == '/' || c == '~' || c == '^' || c == '-':
				i++
			case c == '.' && (i+1 >= len(s) || s[i+1] != '.'):
				i++
			default:
				return i
			}
		}
		return i
	}
	i := word(e, 0)
	if i < 0 || !strings.HasPrefix(e[i:], "..") {
		return ""
	}
	i += 2
	if i < len(e) && e[i] == '.' {
		i++
	}
	j := word(e, i)
	if j != len(e) {
		return ""
	}
	return e
}

func isWordAt(c byte) bool {
	return c == '@' || c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// Prompt is the review prompt (Claude Code Ri).
func Prompt(arguments string, env Env) string {
	a := ParseArgs(arguments)
	last := a.lastLevel(env)
	level := a.Level(env)
	family := Family(env.Model)
	cell := CellOf(family, level)
	tool := env.Mode == ModeSpawn
	fork := !tool
	out := outputJSON
	if tool {
		out = outputTool
	}
	l := a.findingsLimit(env, cell.ID, tool)
	ke := cell.ID == "o5-bmin"
	bugs := strings.HasPrefix(cell.ID, "bugs-")
	he := ""
	if tool && bugs {
		he = "\nIn every " + reportTool + " call for this review, set `level` to `" + level + "`.\n"
	}
	first := firstWord(a.Target)
	gitlab := IsGitLabTarget(first, env.RemoteHost)
	se := preamble(a, gitlab, last, level, fork)
	ie := l.notice(a.MaxFindingsIgnored, "the user")
	qn := ""
	if ie != "" {
		ee := ""
		if l.reused {
			ee = "passing `--max-findings default` goes back to the usual limit"
		}
		if fork {
			qn = "(" + ie + " Open your report with one short line telling the user this"
			if ee != "" {
				qn += ", and that " + ee
			}
			qn += "; that opening line reaches them with the findings.)\n\n"
		} else {
			qn = "(" + ie + " Tell the user this in one short line as you begin"
			if ee != "" {
				qn += ", including that " + ee
			}
			qn += ".)\n\n"
		}
	}
	tt := ""
	if env.ReviewMD != nil {
		tt = env.ReviewMD(a.Target, fork)
	}
	we := ""
	if env.Agent {
		we = finderBudget(env, family, level, a.Target)
	}
	vn, prTarget := "", false
	whole := a.wholeStack(env)
	if a.Stack && env.Terminal && !a.Ultra {
		// Claude Code 2.1.352 (D352-01): what --stack came to.
		qn += a.stackNote(env, fork, !lineCells[cell.ID] && !ke)
	}
	if whole {
		vn = env.Stack.whole(l.asked == "")
	} else if st := env.Stack; st != nil && st.Parent != "" && a.Target == "" && !a.Ultra {
		// Claude Code 2.1.347 (D347-62): one layer of a stack.
		if env.Terminal {
			qn += st.notice(fork)
		}
		vn = st.target(env.Terminal)
	} else if a.Target != "" {
		vn = "Review target: `" + a.Target + "`\n\n"
		if t, ok := targetOf(first, gitlab, env.RemoteHost); ok {
			prTarget = true
			vn += t.section(a.Comment, a.Fix, fork)
		} else if !a.Fix {
			vn += targetInPlace + readDenyNote(env.ReadDenyPaths)
		}
	}
	var b strings.Builder
	b.WriteString(a.unknownFlagsNote(env, fork) + se + qn + vn + we)
	b.WriteString(cellText(cell.ID, out, env.Agent, tool, l.stated))
	b.WriteString(a.filterSection(env, prTarget))
	b.WriteString(he + tt)
	hides := a.hides(env)
	if a.Comment {
		switch {
		case whole && gitlab:
			b.WriteString(gitlabStackComment(bugs))
		case whole:
			b.WriteString(githubStackComment(bugs))
		case gitlab:
			b.WriteString(gitlabComment(first, bugs))
		default:
			b.WriteString(githubComment(bugs))
		}
	}
	if a.Fix {
		b.WriteString(applyFixes(tool, bugs, hides))
	}
	if hides && (a.Comment || a.Fix) {
		b.WriteString(a.hiddenNote())
	}
	if tool && !ke {
		b.WriteString(fixedLater)
	}
	return b.String()
}

func firstWord(s string) string {
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i]
	}
	return s
}

// Notice is what the user is told when the review reuses the level they
// typed last (Claude Code Ho's notice, shown as a system notice after
// the command); "" when a level was typed or none is remembered.
func Notice(arguments string, env Env) string {
	a := ParseArgs(arguments)
	flags := ""
	if env.Terminal {
		flags = a.unknownFlagsText()
	}
	s := a.lastLevel(env)
	if s == "" {
		return flags
	}
	h := a.Level(env)
	family := Family(env.Model)
	l := a.findingsLimit(env, CellOf(family, h).ID, env.Mode == ModeSpawn)
	g := l.notice(a.MaxFindingsIgnored, "you")
	out := ""
	if flags != "" {
		out = flags + " "
	}
	if a.Unrecognized != "" {
		out += `Ignoring unrecognized effort "` + a.Unrecognized + `"; valid: ` + strings.Join(Levels, ", ") + ". "
	}
	out += "Reusing " + s + " effort, the level you typed last time"
	if h != s {
		out += "; running at " + h + " here"
	}
	out += ". Type a level like `/code-review high` to change it."
	if g != "" {
		out += " " + g
		if l.reused {
			out += " Pass `--max-findings default` to go back to the usual limit."
		}
	}
	return out
}

// Effort is the reasoning effort the review runs with (Claude Code
// getEffort, then getDefaultEffort): the typed level's, else the
// remembered level's; "" keeps the session's.
func Effort(arguments string, env Env) string {
	a := ParseArgs(arguments)
	family := Family(env.Model)
	if a.Explicit != "" {
		return ReviewEffort(family, a.Explicit)
	}
	if s := a.lastLevel(env); s != "" {
		return ReviewEffort(family, s)
	}
	return ""
}

// Remember is what typing the arguments changes in the remembered state
// (Claude Code onUserTypedArgs): the level typed, and the findings
// limit ("" clears it, for "default"). setLevel/setMax are false when the
// arguments leave them as they are.
func Remember(arguments string) (level string, setLevel bool, maxFindings string, setMax bool) {
	a := ParseArgs(arguments)
	if a.Explicit != "" {
		level, setLevel = a.Explicit, true
	}
	if a.MaxFindings != "" {
		setMax = true
		if a.MaxFindings != "default" {
			maxFindings = a.MaxFindings
		}
	}
	return
}
