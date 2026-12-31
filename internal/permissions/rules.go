package permissions

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

func sortStrings(s []string) { sort.Strings(s) }

// Source says where a rule comes from.
type Source string

const (
	// SourceSession is a grant that lasts as long as its session.
	SourceSession Source = "session"
	// SourceWorkspace is a durable grant for a workspace path, shared by
	// every session of that workspace ("don't ask again").
	SourceWorkspace Source = "workspace"
	// SourceConfig is a rule from the daemon configuration file.
	SourceConfig Source = "config"
	// SourceMode marks a decision taken by the permission mode.
	SourceMode Source = "mode"
	// SourceProtected marks the built-in protected and critical paths.
	SourceProtected Source = "protected"
	// SourceDefault is the configured default effect.
	SourceDefault Source = "default"
	// SourceClassifier marks a decision of the auto mode classifier.
	SourceClassifier Source = "classifier"
	// SourcePlugin: a plugin's tool.judge hook decided.
	SourcePlugin Source = "plugin"
)

// PolicyRule is one rule of any source: a tool-name glob, an optional
// resource glob and an effect.
//
// ToolPattern uses path.Match syntax over the tool name. ResourcePattern
// is matched against the call's resource (the path of a file tool, the
// command of Bash): "*" matches any run of characters including
// "/", "?" one character, "\" escapes the next character. An empty
// ResourcePattern matches every resource.
type PolicyRule struct {
	ID              string
	Source          Source
	ToolPattern     string
	ResourcePattern string
	Effect          Effect
	// ToolEffects, when set, restricts the rule to tools declaring at
	// least one of these effect classes (configuration rules only).
	ToolEffects []string
	// Match selects how ResourcePattern is matched: "" (the glob described
	// above), MatchPath (gitignore-style file rule) or MatchDomain (host
	// of a URL). Settings rules only.
	Match string
	// Text is a settings rule as written ("Bash(npm run *)"); Scope the
	// settings scope it comes from (user, project, local, managed) and
	// File that scope's file.
	Text  string
	Scope string
	File  string
	// NotInEffect marks a rule listed but ignored: under
	// allowManagedPermissionRulesOnly, a rule of a settings file other
	// than the managed one, and an allow rule given by a grant or the
	// daemon configuration (managedonly.go). It never matches.
	NotInEffect bool
}

// ValidateRule checks the patterns and the effect of a rule.
func ValidateRule(r PolicyRule) error {
	if r.ToolPattern == "" {
		return fmt.Errorf("permissions: tool_pattern is required")
	}
	if len(r.ToolPattern) > 256 || len(r.ResourcePattern) > 4096 {
		return fmt.Errorf("permissions: pattern too long")
	}
	if _, err := path.Match(r.ToolPattern, "probe"); err != nil {
		return fmt.Errorf("%w: %q", ErrBadPattern, r.ToolPattern)
	}
	if strings.ContainsAny(r.ToolPattern+r.ResourcePattern, "\x00") {
		return fmt.Errorf("%w: NUL byte", ErrBadPattern)
	}
	if _, err := ParseEffect(string(r.Effect)); err != nil {
		return err
	}
	return nil
}

// MatchGlob matches s against a resource pattern (see PolicyRule).
func MatchGlob(pattern, s string) bool {
	p, t := []rune(pattern), []rune(s)
	pi, ti := 0, 0
	star, mark := -1, 0
	for ti < len(t) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, ti
			pi++
		case pi < len(p) && p[pi] == '?':
			pi++
			ti++
		case pi < len(p) && p[pi] == '\\' && pi+1 < len(p) && p[pi+1] == t[ti]:
			pi += 2
			ti++
		case pi < len(p) && p[pi] != '\\' && p[pi] == t[ti]:
			pi++
			ti++
		case star >= 0:
			mark++
			pi, ti = star+1, mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// EscapeGlob quotes s so that, used as a resource pattern, it matches
// exactly s.
func EscapeGlob(s string) string {
	if !strings.ContainsAny(s, `*?\`) {
		return s
	}
	var b strings.Builder
	for _, c := range s {
		if c == '*' || c == '?' || c == '\\' {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// literalPattern reports whether a resource pattern has no wildcard (it
// names exactly one resource).
func literalPattern(p string) bool {
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '*', '?':
			return false
		}
	}
	return p != ""
}

// rankPattern ranks a pattern for specificity: a pattern without
// wildcards is exact and beats every glob; globs rank by their number of
// literal characters.
func rankPattern(p string) (exact bool, literals int) {
	exact = true
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '*', '?':
			exact = false
		case '[':
			exact = false
			for i < len(p) && p[i] != ']' {
				i++
			}
		case '\\':
			if i+1 < len(p) {
				i++
				literals++
			}
		default:
			literals++
		}
	}
	return exact, literals
}

func effectRank(e Effect) int {
	switch e {
	case Deny:
		return 3
	case Ask:
		return 2
	}
	return 1
}

// Query describes one tool call for policy evaluation.
type Query struct {
	Tool     string
	Resource string
	// Input is the call's input (a JSON object) for an MCP tool (the
	// parameter rules read it, mcpparam.go) and for the worktree tools
	// (worktree.go). Empty for other tools.
	Input json.RawMessage
	// WorktreeLoss says what work an ExitWorktree call throws away
	// ("" for none and for other tools).
	WorktreeLoss string
	// UntrustedRepo is the repository an EnterWorktree call's path
	// belongs to, when the user has not trusted it (worktree.go).
	UntrustedRepo string
	// HostPrompts: an SDK host answers the prompts
	// (--permission-prompt-tool stdio).
	HostPrompts bool
	// MCPSkill is set on a Skill call of a skill an MCP server serves
	// (OWN-045, mcp_skill.go).
	MCPSkill *tools.MCPSkill
	// SkillAsks names the skill of a Skill call that asks (skill.go).
	SkillAsks string
	// SkillForks: the Skill call loads a skill that runs in a subagent
	// ("context: fork"), which auto mode reviews (automode.go).
	SkillForks bool
	// SkillNames are every name of the skill a Skill call loads and
	// SkillCanonical its folder's name (skill_names.go).
	SkillNames     []string
	SkillCanonical string
	// Effects are the tool's declared effect classes (EffectClass*).
	Effects []string
	Mode    Mode
	// WorkspaceRoot is the session's workspace path; Home the user's home
	// directory (critical-path checks).
	WorkspaceRoot string
	Home          string
	// Cwd is the directory the session's shell commands start in ("" =
	// WorkspaceRoot): relative path arguments of a command are taken
	// from it (outside.go).
	Cwd string
	// Daemon lists the daemon's own paths (nil: none). Writes there are
	// denied in every mode (daemonstate.go).
	Daemon *DaemonState
	// WorkingDirs are the session's working directories as the tool
	// reported them (the workspace root, then its additional roots);
	// empty means WorkspaceRoot alone. Path is the file path a file tool
	// call touches (nil for other tools). See outside.go.
	WorkingDirs []string
	Path        *tools.PathInfo
	// ClassifyAllShell (auto mode, auto_mode.classify_all_shell): no
	// allow rule answers for a shell command; every command that is not
	// read-only goes to the classifier.
	ClassifyAllShell bool
	// PlanAuto: plan mode sends what it would ask about to the auto mode
	// classifier (Claude Code's useAutoModeDuringPlan).
	PlanAuto bool
	// PlanFile is the session's plan file: Read, Write and Edit of it are
	// allowed in every mode (planfile.go).
	PlanFile string
	// MemoryDirs are the session's memory directories: Read, Write and
	// Edit below them are allowed in every mode (planfile.go).
	MemoryDirs []string
	// MemoryAgentDir is the memory directory of a memory-agent session
	// (auto-dream): a plain rm of its .md files is allowed
	// (memoryagent.go).
	MemoryAgentDir string
	// BlockOutsideReads: the file tools refuse reads outside the working
	// directories (permissions.blockReadsOutsideWorkingDirectories in a
	// settings file; BlockSource names its scope). OutsideReadsAnswered
	// (auto mode): the choice about such reads was made
	// (outside_reads.go).
	BlockOutsideReads    bool
	BlockSource          string
	OutsideReadsAnswered bool
	// BlockOutsideWrites: the file tools refuse writes outside the
	// working directories and to settings files
	// (permissions.blockWritesOutsideWorkingDirectories); Session holds
	// the session's own files it lets through and the settings files
	// (outside_writes.go).
	BlockOutsideWrites bool
	Session            SessionPaths
	// DenyInsteadOfPrompting: a call that would prompt is denied at once
	// (permissions.denyInsteadOfPrompting, noprompt.go).
	DenyInsteadOfPrompting bool
	// DenyByPrintMode, NoApprovalSurface and Child choose the words of
	// such a refusal (SettingsView; noprompt.go).
	DenyByPrintMode   bool
	NoApprovalSurface bool
	Child             bool
	// PrintMode: the session is a print-mode (-p) session (entrypoint
	// sdk-cli): a call refused for want of a prompt tells the model the
	// reason alone, as Claude Code's print mode does.
	PrintMode bool
	// Subagent: the session is a subagent's (Kind subagent): its blocked
	// calls get no after-turn card (aftercard.go).
	Subagent bool
	// ManagedRulesOnly: only managed settings add allow rules
	// (allowManagedPermissionRulesOnly): no "don't ask again" option is
	// offered (managedonly.go).
	ManagedRulesOnly bool
	// WebFetchAllowSkipAsk: permissions.webFetchAllowRulesSkipAsk of the
	// managed settings: a WebFetch(domain:…) allow rule answers before
	// the ask rules (webfetch_skipask.go).
	WebFetchAllowSkipAsk bool
	// HookScripts are the files the session's PreToolUse and
	// PermissionRequest hooks run (absolute paths): in auto mode an edit
	// of one goes to the classifier (hookscripts.go).
	HookScripts []string
	// ToolLabel is the tool's name as its prompt shows it, when it is
	// not derived from Tool ("demo — Echo Text" for an MCP tool with a
	// title).
	ToolLabel string
	// BypassStarted: PlanWithoutPrompts of the session (it started with
	// bypassPermissions available or has been in it, and the model did
	// not enter plan mode): plan mode does not ask either, as in Claude
	// Code.
	BypassStarted bool
	// NoLocalRules: the project's local settings file is not loaded for
	// the session: no answer that saves a rule there is offered.
	NoLocalRules bool
	// GitTopUntrusted is the repository top folder of a git status,
	// diff or log outside auto mode when only a folder inside the
	// repository is trusted: the command is not run as read-only
	// (gittrust.go, Claude Code 2.1.349).
	GitTopUntrusted string
	// AutoAvailable: the session may switch to auto mode (it is not
	// disabled and a classifier is installed): a shell prompt offers
	// "Yes, and switch to auto mode".
	AutoAvailable bool
}

// RuleSet holds the rule layers consulted for a query.
type RuleSet struct {
	Session   []PolicyRule
	Workspace []PolicyRule
	// Settings are the rules of the settings files (every scope merged).
	// Unlike the other layers they are evaluated in the fixed order deny,
	// ask, allow, whatever their specificity (see Evaluate).
	Settings []PolicyRule
	Config   []PolicyRule
	Default  Effect
}

// All returns every rule, most significant layer first.
func (rs RuleSet) All() []PolicyRule {
	out := make([]PolicyRule, 0, len(rs.Session)+len(rs.Workspace)+len(rs.Settings)+len(rs.Config))
	out = append(out, rs.Session...)
	out = append(out, rs.Workspace...)
	out = append(out, rs.Settings...)
	return append(out, rs.Config...)
}

// Verdict is the outcome of a policy evaluation.
type Verdict struct {
	Effect Effect
	Reason string
	// Source and RuleID name what decided.
	Source Source
	RuleID string
	// Risk grades the request; Floor is non-empty when the request always
	// asks (protected or critical path).
	Risk  Risk
	Floor string
	// Classify is set on an Ask verdict that the auto mode classifier
	// answers in place of the user (automode.go). It is never set for a
	// protected or critical path, an ask rule the user wrote, or
	// EnterPlanMode: those prompt in every mode.
	Classify bool
	// ClassifyFirst is set on the Ask verdict of an ask rule the user
	// wrote that matches a recursive delete in auto mode: where a
	// blocked command can be allowed (the after-turn card), the
	// classifier sees the command first and its block stands; the
	// rule's prompt opens when the classifier allows the command, and
	// for the retry the user allowed on the card (Claude Code 2.1.352,
	// D352-55).
	ClassifyFirst bool
	// blockOnly: autoCheck decides only by a block of the classifier;
	// without a verdict the prompt follows (ClassifyFirst).
	blockOnly bool
	// AutoBlock is set on an Ask verdict whose prompt waits only
	// AutoBlockWindow: the refusal the model gets when nobody answers
	// (the prompt after a run of classifier blocks, the confirmation of
	// a critical removal).
	AutoBlock string
	// OutsideReads marks the one-time choice about reads outside the
	// working directories in auto mode (outside_reads.go).
	OutsideReads bool
	// Unsandboxed marks the question of a shell call that asked to run
	// outside the sandbox (dangerouslyDisableSandbox): its prompt is
	// titled "Bash command · unsandboxed", as Claude Code 2.1.351's.
	Unsandboxed bool
	// Denial is what the model is told about a Deny verdict, when that is
	// not worded from Reason (shelldeny.go).
	Denial string
	// UserAsk is set on an Ask verdict of an ask rule the user wrote.
	UserAsk bool
	// XargsHint is set on an Ask verdict of a shell command that runs,
	// through xargs, a program an allow rule allows when run directly:
	// what the model is told when nobody is asked (XargsNotCovered).
	XargsHint string
	// autoBlocked runs when the window ended without an answer.
	autoBlocked func()
}

// Decision converts the verdict to the engine's Decision type.
func (v Verdict) Decision() Decision { return Decision{Effect: v.Effect, Reason: v.Reason} }

// normalizePathResource returns the candidate spellings of a path
// resource: as given, and cleaned relative to the workspace root.
func normalizePathResource(root, resource string) []string {
	out := []string{resource}
	if resource == "" || strings.ContainsAny(resource, " \t\n") {
		return out
	}
	r := resource
	if filepath.IsAbs(r) && root != "" {
		if rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(r)); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			r = rel
		}
	}
	if c := path.Clean(filepath.ToSlash(r)); c != resource {
		out = append(out, c)
	}
	return out
}

// matchCommand matches one command text against a pattern. A pattern
// ending in " *" also matches the bare command ("npm test *" matches
// "npm test").
func matchCommand(pattern, cmd string) bool {
	if MatchGlob(pattern, cmd) {
		return true
	}
	if strings.HasSuffix(pattern, " *") && !strings.HasSuffix(pattern, `\ *`) {
		return MatchGlob(strings.TrimSuffix(pattern, " *"), cmd)
	}
	return false
}

// ruleMatches reports whether r covers q.
//
// Shell commands are matched per simple command, with wrappers (timeout,
// nohup, time, nice) stripped; an allow rule does not see through xargs
// (Claude Code 2.1.347, stripRuleWrappers). An allow rule covers a compound command
// only when every part matches it and nothing in the command is
// unreadable or redirected to a file; an ask or deny rule applies as soon
// as the whole command or any part of it matches.
func ruleMatches(r PolicyRule, q Query) bool {
	if r.NotInEffect || r.Match == MatchNone {
		return false
	}
	if ok, err := path.Match(r.ToolPattern, q.Tool); err != nil || !ok {
		return false
	}
	if len(r.ToolEffects) > 0 {
		hit := false
		for _, e := range r.ToolEffects {
			hit = hit || hasClass(q.Effects, e)
		}
		if !hit {
			return false
		}
	}
	if r.ResourcePattern == "" || (r.ResourcePattern == "*" && r.Match == "") {
		return true
	}
	if q.Tool == SkillTool && r.Match == "" && q.MCPSkill == nil {
		return matchSkillRule(r, q)
	}
	switch r.Match {
	case MatchParam:
		return matchParamRule(r.ResourcePattern, q.Input)
	case MatchPath:
		if q.Path == nil {
			if searchTools[q.Tool] {
				return false // the resource is a pattern or a query
			}
			if r.Effect != Allow {
				return MatchDenyPathRule(r.ResourcePattern, absResource(q.WorkspaceRoot, q.Resource))
			}
			return MatchPathRule(r.ResourcePattern, q.WorkspaceRoot, q.Resource)
		}
		// Every spelling (as written, where links land): an allow rule
		// must cover all of them, an ask or deny rule any of them.
		return matchSpellings(r, pathSpellings(q), func(p string) bool {
			if r.Effect != Allow {
				return MatchDenyPathRule(r.ResourcePattern, p)
			}
			return MatchPathRule(r.ResourcePattern, "", p)
		})
	case MatchDomain:
		return MatchDomainRule(r.ResourcePattern, q.Resource)
	}
	if !isShellTool(q.Effects) {
		hit := false
		cands := normalizePathResource(q.WorkspaceRoot, q.Resource)
		if q.Resource != "" && !filepath.IsAbs(q.Resource) && q.WorkspaceRoot != "" && !strings.ContainsAny(q.Resource, " \t\n") {
			// The absolute form too, so a rule written for an absolute
			// directory ("/srv/data/*") covers "../data/x".
			cands = append(cands, filepath.ToSlash(filepath.Join(q.WorkspaceRoot, q.Resource)))
		}
		for _, cand := range cands {
			if MatchGlob(r.ResourcePattern, cand) {
				hit = true
				break
			}
		}
		if !resourceIsPath(q) {
			return hit
		}
		glob := func(p string) bool {
			if MatchGlob(r.ResourcePattern, p) {
				return true
			}
			rel := relToWorkingDir([]string{filepath.Clean(q.WorkspaceRoot)}, p)
			return q.WorkspaceRoot != "" && rel != p && MatchGlob(r.ResourcePattern, filepath.ToSlash(rel))
		}
		if r.Effect == Allow {
			// The link target must be covered too.
			return (hit || glob(q.Path.Abs)) && (q.Path.Real == q.Path.Abs || glob(q.Path.Real))
		}
		return hit || matchSpellings(r, pathSpellings(q), glob)
	}
	cmd := strings.TrimSpace(q.Resource)
	if literalPattern(r.ResourcePattern) {
		return MatchGlob(r.ResourcePattern, cmd)
	}
	p := parseShell(cmd)
	if r.Effect != Allow {
		if matchCommand(r.ResourcePattern, cmd) {
			return true
		}
		for _, seg := range p.Segments {
			if matchCommand(r.ResourcePattern, strings.Join(stripWrappers(seg), " ")) {
				return true
			}
		}
		return false
	}
	// A command that starts with VAR=value is matched as written: only a
	// rule that names the assignment covers it ("FOO=1 npm test *", the
	// rule Claude Code's prompt offers for it).
	if (p.Opaque && !p.AssignOnly) || len(p.Redirects) > 0 || len(p.Segments) == 0 {
		return false
	}
	for _, seg := range p.Segments {
		if !matchCommand(r.ResourcePattern, strings.Join(stripRuleWrappers(seg), " ")) {
			return false
		}
	}
	return true
}

// partsAllowed is the allow answer for a compound shell command that no
// single rule covers: each of its commands is either a read-only command
// that runs without asking or one an allow rule on a command matches.
// Claude Code 2.1.358 (live): after "Yes, and allow access to /etc and
// exit 3 commands" saved Read(//etc/**) and Bash(exit 3), `ls /etc; exit
// 3` and `cat /etc/hostname; exit 3` run without asking; after "Yes, and
// don't ask again for make test * and make install * commands", `make
// test && make install` does. It returns a rule that matched a command.
// A command line with a variable, a substitution, a redirection, a
// background job or a `cd` is not read this way: it asks.
func partsAllowed(q Query, rs RuleSet, floor string) *PolicyRule {
	if !isShellTool(q.Effects) {
		return nil
	}
	p := parseShell(strings.TrimSpace(q.Resource))
	if p.Opaque || p.Background || len(p.Redirects) > 0 || len(p.Inputs) > 0 || len(p.Segments) < 2 {
		return nil
	}
	var list []string
	for _, seg := range p.Segments {
		if len(seg) == 0 || seg[0] == "cd" || seg[0] == "pushd" || seg[0] == "popd" {
			return nil
		}
		list = append(list, strings.Join(seg, " "))
	}
	return listAllowed(q, rs, floor, list)
}

// docMissingReason is the refusal of a here-document's text used as
// anything but a message (Claude Code 2.1.358, live, where a rule would
// allow the command).
const docMissingReason = "Part of this command comes from a $(cat <<…) here-document and would be missing if cat failed, so the command can't be checked before it runs. Write that text into the command itself."

// nestedAllowed is partsAllowed for a command line with an if, a loop, a
// here-document or a substitution in quotes (shellReader.commands); why
// is set when only the place of a text keeps it from running.
func nestedAllowed(q Query, rs RuleSet, floor string) (r *PolicyRule, why string) {
	if !isShellTool(q.Effects) || floor != "" || uncheckedReason(q).text != "" {
		return nil, ""
	}
	list, misplaced := readShell(q.Resource).commands(q.Resource)
	if len(list) == 0 {
		return nil, ""
	}
	for _, cmd := range list {
		pq := q
		pq.Resource = cmd
		if shellOutsideReason(pq, rs) != "" || writesWildcard(pq) || runsWithOptions(cmd, "cp") || runsWithOptions(cmd, "mv") || findAction(cmd) != "" ||
			criticalFloor(pq) != "" || uncheckedReason(pq).text != "" {
			return nil, ""
		}
	}
	if r = listAllowed(q, rs, floor, list); r != nil && misplaced {
		return nil, docMissingReason
	}
	return r, ""
}

// listAllowed is partsAllowed for the commands of list.
func listAllowed(q Query, rs RuleSet, floor string, list []string) *PolicyRule {
	var last *PolicyRule
	for _, cmd := range list {
		pq := q
		pq.Resource = cmd
		if pp := parseShell(pq.Resource); pp.Opaque || pp.Background || len(pp.Redirects) > 0 || len(pp.Inputs) > 0 || len(pp.Segments) != 1 {
			return nil // quoted text that reads as more than one command
		}
		// A deny or ask rule that names this command alone ("Bash(exit
		// 3)" does not match the whole line) leaves the line asking.
		for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace, rs.Settings} {
			if bestMatch(layer, pq, func(r PolicyRule) bool { return r.Effect != Allow }) != nil {
				return nil
			}
		}
		// The daemon configuration's rules too: a deny rule, or an ask
		// rule that names a command. Its ask rule on the whole tool is
		// the default an allow rule on a command answers, as it does
		// for that command alone.
		if bestMatch(rs.Config, pq, func(r PolicyRule) bool {
			return r.Effect == Deny || (r.Effect != Allow && r.ResourcePattern != "" && r.ResourcePattern != "*")
		}) != nil {
			return nil
		}
		if readOnlyShellCall(pq, rs, floor) {
			continue
		}
		r := commandAllowRule(pq, rs)
		if r == nil {
			return nil
		}
		last = r
	}
	return last
}

// commandAllowRule returns an allow rule on a command ("Bash(make test
// *)", not a rule on the whole tool) of a grant or of the settings that
// matches the one command of q.
func commandAllowRule(q Query, rs RuleSet) *PolicyRule {
	for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace, rs.Settings} {
		for i := range layer {
			r := &layer[i]
			if r.Effect == Allow && r.Match == "" && r.ResourcePattern != "" && r.ResourcePattern != "*" && ruleMatches(*r, q) {
				return r
			}
		}
	}
	return nil
}

// matchSpellings applies match to the spellings of a path: an allow
// rule must match all of them, an ask or deny rule one.
func matchSpellings(r PolicyRule, spellings []string, match func(string) bool) bool {
	if len(spellings) == 0 {
		return false
	}
	for _, p := range spellings {
		ok := match(p)
		if ok && r.Effect != Allow {
			return true
		}
		if !ok && r.Effect == Allow {
			return false
		}
	}
	return r.Effect == Allow
}

// searchTools take a pattern or a query as their resource and a
// directory as their path.
var searchTools = map[string]bool{"Glob": true, "Grep": true}

// bestMatch returns the winning rule of one layer: the most specific tool
// pattern, then the most specific resource pattern, then the most
// restrictive effect.
func bestMatch(rules []PolicyRule, q Query, only func(PolicyRule) bool) *PolicyRule {
	var best *PolicyRule
	var bKey [5]int
	for i := range rules {
		r := &rules[i]
		if only != nil && !only(*r) {
			continue
		}
		if !ruleMatches(*r, q) {
			continue
		}
		te, tl := rankPattern(r.ToolPattern)
		re, rl := rankPattern(r.ResourcePattern)
		if r.ResourcePattern == "" {
			re = false
		}
		key := [5]int{b2i(te), tl, b2i(re), rl, effectRank(r.Effect)}
		if best == nil || keyLess(bKey, key) {
			best, bKey = r, key
		}
	}
	return best
}

// firstMatch returns the first rule of the given effect that covers q.
func firstMatch(rules []PolicyRule, q Query, effect Effect) *PolicyRule {
	for i := range rules {
		if rules[i].Effect == effect && ruleMatches(rules[i], q) {
			return &rules[i]
		}
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func keyLess(a, b [5]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// shellAllowRule returns the allow rule somebody wrote (a session,
// workspace or settings rule) that matches a shell command, if any.
func shellAllowRule(q Query, rs RuleSet) *PolicyRule {
	if !isShellTool(q.Effects) {
		return nil
	}
	for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace, rs.Settings} {
		for i := range layer {
			if r := &layer[i]; r.Effect == Allow && ruleMatches(*r, q) {
				return r
			}
		}
	}
	return nil
}

func ruleLabel(r *PolicyRule) string {
	if r.Text != "" {
		if r.Scope != "" {
			return fmt.Sprintf("%s settings rule %s", r.Scope, r.Text)
		}
		return "settings rule " + r.Text
	}
	// An effect-scoped rule ("write-effect tools ask") is named by its
	// effects: its tool pattern is usually "*", which reads as "every tool".
	subject := fmt.Sprintf("%q", r.ToolPattern)
	if len(r.ToolEffects) > 0 {
		effects := strings.Join(r.ToolEffects, "/") + "-effect tools"
		if r.ToolPattern == "" || r.ToolPattern == "*" {
			subject = "for " + effects
		} else {
			subject = fmt.Sprintf("%q for %s", r.ToolPattern, effects)
		}
	}
	if r.ResourcePattern == "" {
		return fmt.Sprintf("%s rule %s", r.Source, subject)
	}
	return fmt.Sprintf("%s rule %s on %q", r.Source, subject, r.ResourcePattern)
}

// Evaluate classifies a tool call. The order is explicit and independent
// of the order rules were written in:
//
//  1. an explicit deny rule from any source (session, workspace,
//     settings, config);
//  2. plan mode denies tools that write or execute (a read-only shell
//     command continues below);
//  3. an ask rule of the settings files: it asks in every mode, and no
//     grant or allow rule silences it;
//  4. the other modes: bypassPermissions allows, acceptEdits allows file
//     edits and workspace file commands; auto allows what acceptEdits
//     allows and read-only shell commands, ignores the allow rules that
//     would let arbitrary code past the classifier, and marks the "ask"
//     outcomes of the steps below for the classifier (Verdict.Classify);
//  5. session grants;
//  6. workspace grants;
//  7. allow rules of the settings files;
//  8. configuration rules (the daemon config file);
//  9. the configured default effect.
//
// Within the session, workspace and configuration layers the most
// specific matching rule wins (exact tool name over glob, more literal
// characters over fewer, then resource specificity), ties going to the
// most restrictive effect. Settings rules have no specificity: deny beats
// ask beats allow, as in Claude Code.
//
// Two adjustments apply to the result: a request on a protected or
// critical path is never allowed without asking unless an allow rule names
// exactly that resource (Verdict.Floor), and dontAsk turns every remaining
// "ask" into a denial.
func Evaluate(q Query, rs RuleSet) Verdict {
	floor := floorOf(q)
	// A link that leads outside or to a protected path (links.go).
	var link linkAsk
	if q.Mode != ModeBypass && criticalFloor(q) == "" {
		if link = linkAskOf(q, rs); link.text != "" {
			floor = link.text
		}
	}
	// A background job among commands that only read (background.go).
	job := ""
	if floor == "" {
		job = backgroundFloor(q)
		floor = job
	}
	v := Verdict{Risk: riskOf(q, floor), Floor: floor}
	set := func(e Effect, src Source, id, reason string) Verdict {
		v.Effect, v.Source, v.RuleID, v.Reason = e, src, id, reason
		return v
	}

	// 0. the daemon's own state: never written by a tool, whatever the
	// mode and the rules say.
	if why := daemonStateOf(q); why != "" {
		return set(Deny, SourceProtected, "", why)
	}

	// 1. explicit deny, anywhere.
	isDeny := func(r PolicyRule) bool { return r.Effect == Deny }
	for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace, rs.Settings, rs.Config} {
		if r := bestMatch(layer, q, isDeny); r != nil {
			v.Denial = fileDenial(q, r)
			if isShellTool(q.Effects) && r.ResourcePattern != "" {
				v.Denial = commandDenied(q, strings.TrimSpace(q.Resource), func(part string) bool {
					pq := q
					pq.Resource = part
					return bestMatch(layer, pq, isDeny) != nil
				})
			}
			return set(Deny, r.Source, r.ID, "denied by "+ruleLabel(r))
		}
	}
	// Read and Edit deny rules on the files a shell command names, and
	// Read deny rules on a file to edit (shelldeny.go).
	for _, deny := range []func(Query, RuleSet) (*PolicyRule, string){shellDenial, editUnderReadDeny} {
		if r, text := deny(q, rs); r != nil {
			v.Denial = text
			return set(Deny, r.Source, r.ID, "denied by "+ruleLabel(r))
		}
	}

	// A file tool does not write through a link that is the file itself
	// (links.go).
	if why := leafLinkRefusal(q); why != "" {
		v.Denial = why
		return set(Deny, SourceProtected, "", why)
	}

	// The write block: the file tools refuse a write outside the working
	// directories, or to a settings file, in every mode; no allow rule
	// lifts it (outside_writes.go).
	if q.BlockOutsideWrites {
		if why := blockedWriteReason(q); why != "" {
			return set(Deny, SourceSettings, "", why)
		}
	}

	// The session's plan file: the model's own, in every mode.
	if planFileCall(q) {
		return set(Allow, SourceMode, "", "plan file")
	}
	// The memory directory: the model keeps its memory there.
	if memoryFileCall(q) {
		return set(Allow, SourceDefault, "", "memory directory")
	}
	if q.MemoryAgentDir != "" && isShellTool(q.Effects) && MemoryAgentRemoval(q.Resource, q.MemoryAgentDir) {
		return set(Allow, SourceDefault, "", "memory agent: removal of memory files")
	}

	// The interaction tools are the question itself.
	if interactionTools[q.Tool] {
		return set(Allow, SourceDefault, "", "user interaction")
	}

	// EnterPlanMode: the user decides, whatever the rules (below,
	// after finish is defined).
	enterPlan := q.Tool == EnterPlanModeTool
	if enterPlan && q.Mode == ModePlan {
		return set(Allow, SourceMode, "", "already in plan mode")
	}

	// exactAllow: an allow rule naming exactly this resource lifts a floor.
	exactAllow := func() *PolicyRule {
		return bestMatch(rs.All(), q, func(r PolicyRule) bool {
			if r.Match == MatchPath {
				return r.Effect == Allow && exactPathRule(r, q)
			}
			return r.Effect == Allow && r.Match == "" && literalPattern(r.ResourcePattern)
		})
	}
	// A command that ends inside "…" or `…`, or with a lone backslash,
	// asks with "Parse error" unless a rule allows the whole tool
	// (Claude Code 2.1.358, live: not Bash(echo:*), not acceptEdits, not
	// the read-only commands; unreadable.go).
	unparsed := q.Mode != ModeBypass && isShellTool(q.Effects) && parseError(q.Resource) &&
		bestMatch(rs.All(), q, func(r PolicyRule) bool {
			return r.Effect == Allow && (r.ResourcePattern == "" || r.ResourcePattern == "*")
		}) == nil
	finish := func(e Effect, src Source, id, reason string) Verdict {
		if e == Allow && floor != "" {
			// A critical removal "cannot be auto-allowed by permission
			// rules" (Claude Code 2.1.348): no rule lifts it.
			if r := exactAllow(); r != nil && link.text == "" && job == "" && criticalFloor(q) == "" {
				return set(Allow, r.Source, r.ID, "allowed by "+ruleLabel(r))
			}
			e, src, id, reason = Ask, SourceProtected, "", floor
		}
		if unparsed && floor == "" {
			switch {
			case e == Allow:
				e, src, id, reason = Ask, SourceDefault, "", ParseErrorText
			case e == Ask && src != SourceSettings && src != SourcePlugin:
				reason = ParseErrorText
			}
		}
		// The protected-path check comes before the working-directory
		// and default asks, as Claude Code's safety check does: its text
		// is the ask's (an ask rule of the settings keeps its own).
		if e == Ask && floor != "" && src != SourceProtected && src != SourceSettings && src != SourcePlugin {
			src, reason = SourceProtected, floor
		}
		if e == Ask && q.Mode == ModeDontAsk {
			if floor != "" {
				return set(Deny, SourceMode, "", dontAskReason+" ("+floor+")")
			}
			return set(Deny, SourceMode, "", dontAskReason)
		}
		return set(e, src, id, reason)
	}

	if enterPlan {
		return finish(Ask, SourceDefault, "", EnterPlanModePrompt)
	}

	// EnterWorktree's question before it uses a worktree of a repository
	// that is not trusted: trust is the user's, whatever the mode or the
	// rules (Claude Code 2.1.341); dontAsk refuses.
	if q.Tool == WorktreeTrustTool {
		return finish(Ask, SourceDefault, "", WorktreeTrustTitle)
	}

	// The sandbox proxy's question about a host off its lists: the mode
	// decides, never a rule (Claude Code 2.1.337 `Ako`: bypass, and plan
	// mode with bypass available, allow; dontAsk refuses; auto mode has
	// its classifier review the request; else the user is asked). The
	// allow and deny lists were applied by the proxy before it asked.
	if q.Tool == SandboxNetworkTool {
		switch {
		case q.Mode == ModeBypass:
			return set(Allow, SourceMode, "", bypassReason)
		case q.Mode == ModePlan && q.BypassStarted:
			return set(Allow, SourceMode, "", planBypassReason)
		}
		return finish(Ask, SourceDefault, "", SandboxNetworkTitle)
	}

	// A skill an MCP server serves is approved per version (OWN-045).
	if mcpSkillCall(q) {
		return evaluateMCPSkill(q, rs, set, finish)
	}

	// The session moves into a worktree of its own, or back.
	if worktreeUnasked(q, rs, floor) {
		return set(Allow, SourceDefault, "", "worktree of this session")
	}
	if q.Tool == exitWorktreeTool && q.WorktreeLoss != "" && q.Mode != ModeBypass && rs.Default != Deny &&
		bestMatch(rs.All(), q, func(r PolicyRule) bool { return r.Effect == Allow || explicitAsk(&r) }) == nil {
		return finish(Ask, SourceDefault, "", q.WorktreeLoss)
	}

	// Code Mode's REPL call (codemode.go).
	if q.Tool == ReplTool {
		return evaluateRepl(q, rs, set, finish)
	}

	// 2. plan mode. A file edit of a protected path asks first, as
	// Claude Code 2.1.346's safety check comes before its plan-mode
	// refusal (the classifier answers it when plan mode runs auto
	// underneath).
	planProtected := q.Mode == ModePlan && (isFileEditTool(q.Tool) || q.Tool == enterWorktreeTool) && floor != "" && criticalFloor(q) == ""
	if q.Mode == ModePlan && mutates(q.Effects) && !planProtected {
		readOnlyShell := isShellTool(q.Effects) && !hasClass(q.Effects, EffectClassWrite) && ReadOnlyShellCommand(q.Resource)
		if !readOnlyShell {
			v := set(Deny, SourceMode, "", PlanDenyReason(q.Tool))
			v.Denial = planWriteDenial(q)
			return v
		}
	}

	// 3. settings ask rules. Under the managed
	// permissions.webFetchAllowRulesSkipAsk a WebFetch(domain:…) allow
	// rule answers first.
	if r := firstMatch(rs.Settings, q, Ask); r != nil && webFetchAllowSkipsAsk(q, rs) == nil {
		v := finish(Ask, r.Source, r.ID, askRuleReason(r, q.Mode))
		v.UserAsk = v.Effect == Ask
		// Claude Code 2.1.352 (D352-55): auto mode's check sees a
		// recursive delete before the rule's prompt does.
		v.ClassifyFirst = v.UserAsk && q.Mode == ModeAuto && isShellTool(q.Effects) && recursiveRemoval(q.Resource) && criticalFloor(q) == ""
		return v
	}

	// "Yes, and allow sxh to edit files in this project's .sxh folder
	// for this session": the session rule that answer left lifts the
	// protected-path prompt for the edit tools.
	if r := settingsFolderGrant(rs.Session, q); r != nil {
		return set(Allow, r.Source, r.ID, "allowed by "+ruleLabel(r))
	}

	// The read block: the file tools refuse a read outside the working
	// directories in every mode, unless an allow rule names the path.
	if q.BlockOutsideReads && outsideRead(q) && !userConfigRead(q) {
		named := func(r PolicyRule) bool {
			return r.Effect == Allow && r.ResourcePattern != "" && r.ResourcePattern != "*"
		}
		if r := bestMatch(rs.All(), q, named); r == nil {
			return finish(Deny, SourceSettings, "", blockedReadReason(q))
		}
	}

	// 4. the other modes.
	switch q.Mode {
	case ModeBypass:
		return finish(Allow, SourceMode, "", bypassReason)
	case ModePlan:
		// Claude Code: "Session was started with bypass permissions, so
		// plan mode won't ask before most edits or commands." What plan
		// mode denies stays denied; an ask rule asked above.
		if q.BypassStarted {
			return finish(Allow, SourceMode, "", planBypassReason)
		}
	case ModeAcceptEdits, ModeAuto:
		// Edits inside the working directories only, as in Claude Code.
		// Auto mode has the same fast path (Claude Code runs what
		// acceptEdits would allow without a classifier request).
		if (isFileEditTool(q.Tool) && !outsidePath(q)) ||
			(isShellTool(q.Effects) && workspaceFileCommand(q, rs)) {
			// Claude Code 2.1.346: auto mode checks the edits of the
			// scripts that PreToolUse and PermissionRequest hooks run;
			// they go to the classifier below.
			hookScript := q.Mode == ModeAuto && editsHookScript(q) != ""
			if floor == "" && !hookScript {
				// The mode lets it run, and so does an allow rule: the
				// rule is named, as Claude Code 2.1.358 does (live:
				// permission_decision reason_type "rule" for `rm -rf
				// build` in acceptEdits with --allowedTools Bash, and
				// in auto mode with Bash(rm -rf build)). Auto mode
				// does not see the rules that would answer for its
				// classifier (a rule on the whole tool).
				named := rs
				if q.Mode == ModeAuto {
					named = withoutClassifierBypass(rs, q)
				}
				if r := shellAllowRule(q, named); r != nil {
					return finish(Allow, r.Source, r.ID, "matched "+ruleLabel(r))
				}
				if q.Mode == ModeAcceptEdits {
					// The mode lets the redirection write, and a rule
					// names the command before it (live: `echo a >
					// o.txt` under Bash(echo a) is "rule" in
					// acceptEdits; auto mode says "mode").
					if p := parseShell(q.Resource); !p.Opaque && len(p.Redirects) > 0 && len(p.Segments) == 1 {
						if argv := simpleCommand(p.Segments[0]); len(argv) > 0 {
							bare := q
							bare.Resource = strings.Join(argv, " ")
							if r := shellAllowRule(bare, rs); r != nil {
								return finish(Allow, r.Source, r.ID, "matched "+ruleLabel(r))
							}
						}
					}
				}
				if q.Mode == ModeAuto {
					return finish(Allow, SourceMode, "", autoFastReason)
				}
				return finish(Allow, SourceMode, "", acceptReason)
			}
		}
	}
	if q.SkillAsks != "" && q.Tool == SkillTool {
		return evaluateSkill(q, rs, finish)
	}
	// classifiable: the classifier answers in place of the prompt (auto
	// mode, and plan mode with PlanAuto for what plan mode does not deny).
	classifiable := q.Mode == ModeAuto || (q.Mode == ModePlan && q.PlanAuto)
	// A read-only command that names nothing outside the working
	// directories runs without asking in every mode (Claude Code 2.1.339
	// allows it after its deny and ask rules, in default, acceptEdits,
	// plan, dontAsk and auto mode alike), unless an ask rule somebody
	// wrote matches it or the daemon configuration denies by default.
	if readOnlyShellCall(q, rs, floor) {
		reason := readOnlyReason
		if q.Mode == ModeAuto {
			// Told apart from the rest of auto mode's fast path:
			// Claude Code 2.1.358 puts a read-only command down to
			// its commands in auto mode too (live: reason_type
			// subcommandResults).
			reason = tools.AutoReadOnlyReason
			// A rule that is the command itself is named (live:
			// `echo a` under Bash(echo a) is "rule" in auto mode
			// too).
			if r := shellAllowRule(q, withoutClassifierBypass(rs, q)); r != nil && r.Match == "" && literalPattern(r.ResourcePattern) {
				return finish(Allow, r.Source, r.ID, "matched "+ruleLabel(r))
			}
		}
		return finish(Allow, SourceMode, "", reason)
	}
	// A read-only command whose output goes to files that Edit(path) allow
	// rules cover (Claude Code 2.1.354).
	if r := redirectAllowed(q, rs, floor); r != nil {
		return finish(Allow, r.Source, r.ID, "allowed by "+ruleLabel(r))
	}
	if classifiable {
		rs = withoutClassifierBypass(rs, q)
	}

	// 5-8. grants, settings allow rules and configuration rules, layer
	// by layer; 9. the default. A call outside the working directories
	// asks unless a rule that may lift that allowed it (outside.go).
	decide := func(e Effect, src Source, r *PolicyRule, reason string) Verdict {
		id := ""
		if r != nil {
			id = r.ID
		}
		// An ask the user did not write goes to the classifier in auto
		// mode, a protected-path ask included (Claude Code 2.1.346:
		// classifierApprovable); never the removal of a critical path.
		done := func(v Verdict) Verdict {
			if !classifiable {
				return v
			}
			if v.Effect == Allow && (isShellTool(q.Effects) || autoReviewed(q) || (q.Mode == ModeAuto && editsHookScript(q) != "")) && r == nil && src == SourceDefault && !isPreapproved(q) {
				// default_effect "allow" does not answer for a shell
				// command or for starting a subagent, as no rule on the
				// whole tool does (Claude Code reviews Agent and
				// SendMessage calls too).
				v.Effect, v.Reason = Ask, "default policy"
			}
			// Reading outside the working directories stays the user's
			// decision, as in Claude Code.
			readOutside := outsidePath(q) && !mutates(q.Effects)
			// A write through a link that leads away too (Claude Code
			// 2.1.354).
			if v.Effect != Ask || (v.Floor != "" && criticalFloor(q) != "") || link.user || explicitAsk(r) {
				return v
			}
			switch {
			case !readOutside:
				// With permissions.blockReadsOutsideWorkingDirectories
				// too: the classifier decides shell commands, only the
				// file tools refuse outside reads (Claude Code 2.1.349,
				// D349-07).
				v.Classify = true
			case q.Mode == ModeAuto && outsideRead(q):
				// Auto mode reads outside the working directories
				// without asking, once the user made the choice.
				if q.OutsideReadsAnswered {
					v.Effect, v.Source, v.RuleID, v.Reason = Allow, SourceMode, "", autoOutsideReadReason
				} else {
					v.OutsideReads, v.Reason = true, OutsideReadsExplainer
				}
			}
			return v
		}
		if e != Deny && outsidePath(q) && (e != Allow || !liftsOutside(r)) {
			if e == Allow {
				src, id = SourceWorkingDirs, ""
			}
			return done(finish(Ask, src, id, outsideReason(q)))
		}
		// A command naming a path outside asks unless a rule on the
		// whole tool allowed it (Claude Code: a bare Bash allow rule).
		if e == Allow && isShellTool(q.Effects) && (r == nil || (r.ResourcePattern != "" && r.ResourcePattern != "*")) {
			if why := shellOutsideReason(q, rs); why != "" {
				return done(finish(Ask, SourceWorkingDirs, "", why))
			}
			// Nor what a wildcard may change, not even a rule that has
			// the same wildcard (2.1.354, live: docs/cc-parity/captures/
			// cc-2.1.354/write-wildcards).
			if r != nil && src == r.Source && writesWildcard(q) {
				return done(finish(Ask, SourceWorkingDirs, "", wildcardText))
			}
			// No rule on the command allows cp or mv with an option
			// (Claude Code 2.1.354, live: not even one that names it
			// whole; mv 2.1.358).
			for _, name := range []string{"cp", "mv"} {
				if r != nil && src == r.Source && runsWithOptions(q.Resource, name) {
					return done(finish(Ask, SourceWorkingDirs, "", optionsAskText(name)))
				}
			}
			// Nor a find that runs commands or writes files (Claude Code
			// 2.1.358, live: not Bash(find:*), not a rule that names
			// the command whole; unreadable.go).
			if r != nil && src == r.Source {
				if act := findAction(q.Resource); act != "" {
					return done(finish(Ask, SourceWorkingDirs, "", findActionText(act)))
				}
			}
		}
		v := done(finish(e, src, id, reason))
		v.UserAsk = v.Effect == Ask && explicitAsk(r)
		return v
	}
	notDeny := func(r PolicyRule) bool { return r.Effect != Deny }
	for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace} {
		if r := bestMatch(layer, q, notDeny); r != nil {
			return decide(r.Effect, r.Source, r, "matched "+ruleLabel(r))
		}
	}
	if r := firstMatch(rs.Settings, q, Allow); r != nil {
		return decide(Allow, r.Source, r, "matched "+ruleLabel(r))
	}
	if r := unionAllow(q, rs); r != nil {
		return decide(Allow, r.Source, r, "matched "+ruleLabel(r))
	}
	if r := partsAllowed(q, rs, floor); r != nil {
		return decide(Allow, r.Source, r, "matched "+ruleLabel(r)+tools.RulesOfPartsSuffix)
	}
	if r, why := nestedAllowed(q, rs, floor); r != nil {
		return decide(Allow, r.Source, r, "matched "+ruleLabel(r)+tools.RulesOfPartsSuffix)
	} else if why != "" {
		return decide(Ask, SourceWorkingDirs, nil, why)
	}
	// xargsHint: a rule allows the program, but not through xargs
	// (Claude Code 2.1.348): -p and dontAsk tell the model to run it
	// directly.
	xargsHint := func(dv Verdict, asked bool) Verdict {
		if dv.Effect != Allow && asked && (dv.Effect == Ask || dv.Reason == dontAskReason) {
			if prog := xargsAllowedProgram(q, rs); prog != "" {
				dv.XargsHint = XargsNotCovered(prog)
				if dv.Effect == Deny {
					dv.Reason = dv.XargsHint
				}
			}
		}
		return dv
	}
	if r := bestMatch(rs.Config, q, notDeny); r != nil {
		// The daemon's configuration asks about every shell command
		// (its rule "Bash"): the same question as the default's.
		return xargsHint(decide(r.Effect, r.Source, r, "matched "+ruleLabel(r)), r.Effect == Ask)
	}

	// A preapproved resource (WebFetch on a documentation host) is
	// allowed when nothing above decided.
	if isPreapproved(q) {
		return decide(Allow, SourceDefault, nil, "Preapproved host")
	}

	// 9. default.
	def := rs.Default
	if def == "" {
		def = Ask
	}
	return xargsHint(decide(def, SourceDefault, nil, "default policy"), def == Ask)
}

// ConfigBypassStarted is the session config key ("true") of a session
// in which bypassPermissions is available as Claude Code means it: one
// launched with --dangerously-skip-permissions,
// --allow-dangerously-skip-permissions or --permission-mode
// bypassPermissions, or that has been in the mode (in Claude Code a
// session is only ever in the mode when its launch made it available).
const ConfigBypassStarted = "permission_bypass_started"

// ConfigPlanEnteredBy is the session config key of who put the session
// in plan mode, kept only for "model" (the EnterPlanMode tool): Claude
// Code 2.1.337 then does not treat bypassPermissions as available
// (`qDt`: planEnteredBy!==void 0 && plan && available -> available
// false), so plan mode asks and denies as usual. Any other change of
// the mode clears it.
const ConfigPlanEnteredBy = "plan_entered_by"

// ConfigPlanExits counts the session's changes from plan mode to another
// mode. Claude Code 2.1.351 gives its plan_mode_exit reminder on the next
// turn after any such change, also when no turn ran in plan mode (an SDK
// host's set_permission_mode plan, then default; parity scenario
// sdk/control).
const ConfigPlanExits = "plan_exits"

// NotePlanExit counts a change of the mode from plan to another one
// (ConfigPlanExits); prev is the mode before the change.
func NotePlanExit(config map[string]string, prev string, mode Mode, changed map[string]any) {
	if prev != string(ModePlan) || mode == ModePlan {
		return
	}
	n, _ := strconv.Atoi(config[ConfigPlanExits])
	config[ConfigPlanExits] = strconv.Itoa(n + 1)
	changed[ConfigPlanExits] = config[ConfigPlanExits]
}

// PlanWithoutPrompts reports whether plan mode runs without prompts in a
// session with this configuration (Claude Code's `oR` after `qDt`).
func PlanWithoutPrompts(config map[string]string) bool {
	return config[ConfigBypassStarted] == "true" && config[ConfigPlanEnteredBy] == ""
}

// ModeSideEffects applies what a change of the permission mode to mode
// by `by` does to the other keys of config, and records the changed
// keys in changed.
func ModeSideEffects(config map[string]string, mode Mode, by string, changed map[string]any) {
	if mode == ModeBypass && config[ConfigBypassStarted] != "true" {
		config[ConfigBypassStarted] = "true"
		changed[ConfigBypassStarted] = "true"
	}
	switch {
	case mode == ModePlan && by == "model":
		if config[ConfigPlanEnteredBy] != "model" {
			config[ConfigPlanEnteredBy] = "model"
			changed[ConfigPlanEnteredBy] = "model"
		}
	case config[ConfigPlanEnteredBy] != "":
		delete(config, ConfigPlanEnteredBy)
		changed[ConfigPlanEnteredBy] = ""
	}
}

const planBypassReason = "plan mode in a session started with bypass permissions"

// GrantOption is one way an approver may answer a request, offered by the
// daemon with the request (clients never invent rule patterns). The
// options and their labels are Claude Code 2.1.339's (grantoptions.go).
type GrantOption struct {
	// Scope is once, session (the answer lasts the session) or local (the
	// rule is written to the project's local settings file, Claude
	// Code's destination "localSettings").
	Scope string `json:"scope"`
	// Rule is the session rule the grant would add (scope session).
	Rule *RuleSpec `json:"rule,omitempty"`
	// SettingsRules are the rules a local grant writes to
	// permissions.allow of the project's local settings file, in the
	// settings files' syntax ("Bash(npm run *)", "mcp__srv__tool").
	SettingsRules []string `json:"settings_rules,omitempty"`
	// AddDir is the directory a session grant adds to the session's
	// working directories (Claude Code's addDirectories).
	AddDir string `json:"add_dir,omitempty"`
	// ThenMode is the permission mode the session switches to with the
	// approval ("auto": "Yes, and switch to auto mode"; "acceptEdits"
	// with AddDir for a file edit outside the working directories).
	ThenMode string `json:"then_mode,omitempty"`
	// Label is the option as the prompt shows it; Hint is the dimmed
	// text after it ("auto mode handles these prompts for you").
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

// RuleSpec is the wire form of a rule's patterns.
type RuleSpec struct {
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
}

// Grant scopes. ScopeWorkspace grants (kept in the daemon's database)
// are no longer offered with a prompt; permission.rules.add still
// creates them.
const (
	ScopeOnce      = "once"
	ScopeSession   = "session"
	ScopeWorkspace = "workspace"
	ScopeLocal     = "local"
	// ScopeUser: the rule is written to the user settings file (Claude
	// Code's destination "userSettings"; an MCP skill's version rule).
	ScopeUser = "user"
)

// TitleFor returns the human title of an approval prompt: "Bash command",
// "Edit file", "Create file", "Overwrite file", "Read file", "Fetch" or
// "Tool use".
func TitleFor(q Query) string {
	switch {
	case q.Tool == EnterPlanModeTool:
		return "Enter plan mode"
	case q.Tool == SandboxNetworkTool:
		return SandboxNetworkTitle
	case q.Tool == WorktreeTrustTool:
		return WorktreeTrustTitle
	case strings.HasPrefix(q.Tool, "mcp__"):
		// Whatever its effects (Claude Code 2.1.354, live: "Tool use"
		// over "<server> — <Tool> Tool: (MCP)").
		return "Tool use"
	case isShellTool(q.Effects):
		return "Bash command"
	case q.Tool == "Write":
		if q.Resource != "" && (q.WorkspaceRoot != "" || q.Path != nil) {
			p := q.Resource
			if q.Path != nil {
				p = q.Path.Abs
			} else if !filepath.IsAbs(p) {
				p = filepath.Join(q.WorkspaceRoot, p)
			}
			if _, err := os.Lstat(p); err == nil {
				return "Overwrite file"
			}
		}
		return "Create file"
	case isFileEditTool(q.Tool):
		return "Edit file"
	case q.Tool == "WebSearch":
		return "Web Search"
	case hasClass(q.Effects, EffectClassNetwork):
		return "Fetch"
	case len(q.Effects) == 1 && q.Effects[0] == EffectClassRead:
		return "Read file"
	}
	return "Tool use"
}

// PolicyRules returns the engine's compiled configuration rules as policy
// rules (source config, ids "config:<n>").
func (e *Engine) PolicyRules() []PolicyRule {
	rules := e.Rules()
	out := make([]PolicyRule, 0, len(rules))
	for i, r := range rules {
		out = append(out, PolicyRule{ID: ConfigRuleID(i), Source: SourceConfig, ToolPattern: r.Pattern,
			ResourcePattern: r.Resource, Effect: r.Effect, ToolEffects: r.ToolEffects})
	}
	return out
}
