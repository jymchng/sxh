package permissions

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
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
)

// PolicyRule is one rule of any source: a tool-name glob, an optional
// resource glob and an effect.
//
// ToolPattern uses path.Match syntax over the tool name. ResourcePattern
// is matched against the call's resource (the path of a file tool, the
// command of execute_shell): "*" matches any run of characters including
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
	// Effects are the tool's declared effect classes (EffectClass*).
	Effects []string
	Mode    Mode
	// WorkspaceRoot is the session's workspace path; Home the user's home
	// directory (critical-path checks).
	WorkspaceRoot string
	Home          string
	// Daemon lists the daemon's own paths (nil: none). Writes there are
	// denied in every mode (daemonstate.go).
	Daemon *DaemonState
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
// nohup, time, nice) stripped. An allow rule covers a compound command
// only when every part matches it and nothing in the command is
// unreadable or redirected to a file; an ask or deny rule applies as soon
// as the whole command or any part of it matches.
func ruleMatches(r PolicyRule, q Query) bool {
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
	switch r.Match {
	case MatchPath:
		return MatchPathRule(r.ResourcePattern, q.WorkspaceRoot, q.Resource)
	case MatchDomain:
		return MatchDomainRule(r.ResourcePattern, q.Resource)
	}
	if !isShellTool(q.Effects) {
		for _, cand := range normalizePathResource(q.WorkspaceRoot, q.Resource) {
			if MatchGlob(r.ResourcePattern, cand) {
				return true
			}
		}
		return false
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
	if p.Opaque || len(p.Redirects) > 0 || len(p.Segments) == 0 {
		return false
	}
	for _, seg := range p.Segments {
		if !matchCommand(r.ResourcePattern, strings.Join(stripWrappers(seg), " ")) {
			return false
		}
	}
	return true
}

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
//     edits and workspace file commands;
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
			return set(Deny, r.Source, r.ID, "denied by "+ruleLabel(r))
		}
	}

	// The interaction tools are the question itself.
	if interactionTools[q.Tool] {
		return set(Allow, SourceDefault, "", "user interaction")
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
	finish := func(e Effect, src Source, id, reason string) Verdict {
		if e == Allow && floor != "" {
			if r := exactAllow(); r != nil {
				return set(Allow, r.Source, r.ID, "allowed by "+ruleLabel(r))
			}
			e, src, id, reason = Ask, SourceProtected, "", floor
		}
		if e == Ask && q.Mode == ModeDontAsk {
			if floor != "" {
				return set(Deny, SourceMode, "", dontAskReason+" ("+floor+")")
			}
			return set(Deny, SourceMode, "", dontAskReason)
		}
		return set(e, src, id, reason)
	}

	// 2. plan mode.
	if q.Mode == ModePlan && mutates(q.Effects) {
		readOnlyShell := isShellTool(q.Effects) && !hasClass(q.Effects, EffectClassWrite) && ReadOnlyShellCommand(q.Resource)
		if !readOnlyShell {
			return set(Deny, SourceMode, "", PlanDenyReason(q.Tool))
		}
	}

	// 3. settings ask rules.
	if r := firstMatch(rs.Settings, q, Ask); r != nil {
		return finish(Ask, r.Source, r.ID, "matched "+ruleLabel(r))
	}

	// 4. the other modes.
	switch q.Mode {
	case ModeBypass:
		return finish(Allow, SourceMode, "", bypassReason)
	case ModeAcceptEdits:
		if isFileEditTool(q.Tool) || (isShellTool(q.Effects) && WorkspaceFileCommand(q.Resource, q.WorkspaceRoot)) {
			if floor == "" {
				return finish(Allow, SourceMode, "", acceptReason)
			}
		}
	}

	// 5-8. grants, settings allow rules and configuration rules, layer
	// by layer.
	notDeny := func(r PolicyRule) bool { return r.Effect != Deny }
	for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace} {
		if r := bestMatch(layer, q, notDeny); r != nil {
			return finish(r.Effect, r.Source, r.ID, "matched "+ruleLabel(r))
		}
	}
	if r := firstMatch(rs.Settings, q, Allow); r != nil {
		return finish(Allow, r.Source, r.ID, "matched "+ruleLabel(r))
	}
	if r := bestMatch(rs.Config, q, notDeny); r != nil {
		return finish(r.Effect, r.Source, r.ID, "matched "+ruleLabel(r))
	}

	// 9. default.
	def := rs.Default
	if def == "" {
		def = Ask
	}
	return finish(def, SourceDefault, "", "default policy")
}

// GrantOption is one way an approver may answer a request, offered by the
// daemon with the request (clients never invent rule patterns).
type GrantOption struct {
	// Scope is once, session or workspace.
	Scope string `json:"scope"`
	// Rule is the rule the grant would add (absent for once).
	Rule *RuleSpec `json:"rule,omitempty"`
	// Label is a short human description of the option.
	Label string `json:"label"`
}

// RuleSpec is the wire form of a rule's patterns.
type RuleSpec struct {
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
}

// Grant scopes.
const (
	ScopeOnce      = "once"
	ScopeSession   = "session"
	ScopeWorkspace = "workspace"
)

// GrantOptions lists the grant scopes offered for a request, each with
// the rule it would add. A request on a protected or critical path, or a
// high-risk command, can only be approved once.
func GrantOptions(q Query) []GrantOption {
	out := []GrantOption{{Scope: ScopeOnce, Label: "Yes"}}
	floor := floorOf(q)
	if floor != "" || riskOf(q, floor) == RiskHigh {
		return out
	}
	both := func(rule RuleSpec, what string) {
		r1, r2 := rule, rule
		out = append(out,
			GrantOption{Scope: ScopeSession, Rule: &r1, Label: "Yes, and don't ask again this session for: " + what},
			GrantOption{Scope: ScopeWorkspace, Rule: &r2, Label: "Yes, and don't ask again in this workspace for: " + what},
		)
	}
	switch {
	case isShellTool(q.Effects):
		cmd := strings.TrimSpace(q.Resource)
		if cmd == "" {
			return out
		}
		p := parseShell(cmd)
		if p.Opaque || len(p.Redirects) > 0 || len(p.Segments) != 1 {
			// Not generalisable: offer the exact command for the session.
			out = append(out, GrantOption{Scope: ScopeSession,
				Rule:  &RuleSpec{ToolPattern: q.Tool, ResourcePattern: EscapeGlob(cmd)},
				Label: "Yes, and don't ask again this session for this exact command"})
			return out
		}
		argv := stripWrappers(p.Segments[0])
		pat := EscapeGlob(argv[0])
		if len(argv) > 1 {
			if sub := argv[1]; !strings.HasPrefix(sub, "-") && !strings.ContainsAny(sub, "/.*?\\=") {
				pat += " " + sub
			}
			pat += " *"
		}
		both(RuleSpec{ToolPattern: q.Tool, ResourcePattern: pat}, pat)
	case isFileEditTool(q.Tool):
		r := RuleSpec{ToolPattern: q.Tool}
		out = append(out, GrantOption{Scope: ScopeSession, Rule: &r, Label: "Yes, allow all " + q.Tool + " calls during this session"})
		cands := normalizePathResource(q.WorkspaceRoot, q.Resource)
		rel := cands[len(cands)-1]
		if rel != "" && !filepath.IsAbs(rel) {
			dir := path.Dir(rel)
			pat, what := EscapeGlob(rel), rel
			if dir != "." {
				pat, what = EscapeGlob(dir)+"/*", dir+"/"
			}
			out = append(out, GrantOption{Scope: ScopeWorkspace,
				Rule:  &RuleSpec{ToolPattern: q.Tool, ResourcePattern: pat},
				Label: "Yes, and always allow " + q.Tool + " on " + what + " in this workspace"})
		}
	default:
		both(RuleSpec{ToolPattern: q.Tool}, q.Tool)
	}
	return out
}

// TitleFor returns the human title of an approval prompt: "Bash command",
// "Edit file", "Create file", "Overwrite file", "Read file", "Fetch" or
// "Tool use".
func TitleFor(q Query) string {
	switch {
	case isShellTool(q.Effects):
		return "Bash command"
	case q.Tool == "write_file":
		if q.Resource != "" && q.WorkspaceRoot != "" {
			p := q.Resource
			if !filepath.IsAbs(p) {
				p = filepath.Join(q.WorkspaceRoot, p)
			}
			if _, err := os.Lstat(p); err == nil {
				return "Overwrite file"
			}
		}
		return "Create file"
	case isFileEditTool(q.Tool):
		return "Edit file"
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
