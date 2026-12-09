package permissions

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Cd rules (CMD-41): the settings rules that say where /cd may move a
// session, after Claude Code 2.1.337 (D7l, module of "Cd"):
//
//   - a deny rule "Cd" turns /cd off; "Cd(pattern)" excludes the
//     directories the pattern matches;
//   - with any allow rule "Cd(pattern)", /cd is limited to the
//     directories matching one of them (an allow rule "Cd" allows every
//     directory);
//   - ask rules do not apply: /cd is not a model tool.
//
// A pattern is rooted as Claude Code roots it: "//abs" at the filesystem
// root, "~/x" at the home directory, "/x" at the root of the rule's
// source (Kyo: the project root for a project or local settings rule,
// the folder of the settings file for a user, managed or flag settings
// rule, the workspace root for any other rule), and anything else at the
// session's working directory. "*" stands for one
// path segment, "**" for any number of them; case is ignored.

// CdTool is the tool name of the rules of /cd.
const CdTool = "Cd"

// CdResult is the outcome of CheckCd.
type CdResult string

const (
	CdAllowed CdResult = "allowed"
	// CdBlockedByRule: a deny rule matches (Rule).
	CdBlockedByRule CdResult = "blockedByRule"
	// CdOutsideAllowed: allow rules exist and none matches
	// (AllowedPatterns).
	CdOutsideAllowed CdResult = "outsideAllowedPatterns"
)

// CdCheck is the verdict of the Cd rules on a move.
type CdCheck struct {
	Result          CdResult
	Rule            *PolicyRule
	AllowedPatterns []string
}

// CdContext is where the patterns of Cd rules are rooted.
type CdContext struct {
	// WorkspaceRoot roots "/x"; Cwd roots relative patterns; Home "~/x".
	WorkspaceRoot, Cwd, Home string
}

// cdSpec is the pattern of a Cd rule ("" for a bare "Cd").
func cdSpec(r PolicyRule) string {
	if r.Text != "" {
		if _, spec, err := SplitRule(r.Text); err == nil {
			if spec == "*" {
				return ""
			}
			return spec
		}
	}
	return r.ResourcePattern
}

// CheckCd evaluates the Cd rules among rules for a move to the directory
// the user named (requested) whose resolved path is canonical. A deny
// rule is tried against both spellings, an allow rule against the
// resolved one only.
func CheckCd(requested, canonical string, rules []PolicyRule, c CdContext) CdCheck {
	denyPaths := []string{canonical}
	if requested = filepath.Clean(requested); requested != canonical {
		denyPaths = append(denyPaths, requested)
	}
	var allows []PolicyRule
	for i := range rules {
		r := rules[i]
		if r.ToolPattern != CdTool || r.NotInEffect {
			continue
		}
		switch r.Effect {
		case Deny:
			spec := cdSpec(r)
			if spec == "" || cdMatchAny(spec, r, denyPaths, c) {
				return CdCheck{Result: CdBlockedByRule, Rule: &rules[i]}
			}
		case Allow:
			allows = append(allows, r)
		}
	}
	if len(allows) == 0 {
		return CdCheck{Result: CdAllowed}
	}
	var patterns []string
	for _, r := range allows {
		spec := cdSpec(r)
		if spec == "" || cdMatchAny(spec, r, []string{canonical}, c) {
			return CdCheck{Result: CdAllowed}
		}
		patterns = append(patterns, spec)
	}
	return CdCheck{Result: CdOutsideAllowed, AllowedPatterns: patterns}
}

func cdMatchAny(spec string, r PolicyRule, paths []string, c CdContext) bool {
	root, rel := cdRoot(spec, r, c)
	if root == "" {
		return false
	}
	rel = regexp.MustCompile(`/{2,}`).ReplaceAllString(rel, "/")
	rel = strings.TrimSuffix(strings.TrimPrefix(rel, "/"), "/")
	re := cdRegexp(rel)
	for _, p := range paths {
		got, err := filepath.Rel(root, p)
		if err != nil {
			continue
		}
		got = filepath.ToSlash(got)
		if got == "." {
			got = ""
		}
		if got == ".." || strings.HasPrefix(got, "../") {
			continue
		}
		if re.MatchString(got) {
			return true
		}
	}
	return false
}

// cdRoot splits a pattern into the directory it is rooted at and the
// pattern below it ("" root: the pattern cannot be resolved).
func cdRoot(spec string, r PolicyRule, c CdContext) (root, rel string) {
	spec = filepath.ToSlash(strings.TrimSpace(spec))
	switch {
	case strings.HasPrefix(spec, "//"):
		return "/", strings.TrimLeft(spec, "/")
	case spec == "~" || strings.HasPrefix(spec, "~/"):
		return c.Home, strings.TrimPrefix(spec, "~")
	case strings.HasPrefix(spec, "/"):
		switch r.Scope {
		case "user", "managed", "flag":
			if r.File != "" {
				return filepath.Dir(r.File), spec
			}
		}
		return c.WorkspaceRoot, spec
	}
	if c.Cwd != "" {
		return c.Cwd, strings.TrimPrefix(spec, "./")
	}
	return c.WorkspaceRoot, strings.TrimPrefix(spec, "./")
}

// cdRegexp compiles a pattern below its root as Claude Code does: a
// leading "**/" is any number of folders, "/**" the folder and
// everything below, "**" anything, "*" one segment.
func cdRegexp(p string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(p); i++ {
		ch := p[i]
		switch {
		case i == 0 && strings.HasPrefix(p, "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case ch == '/' && strings.HasPrefix(p[i+1:], "**"):
			b.WriteString("(/.*)?")
			i += 2
		case ch == '*' && i+1 < len(p) && p[i+1] == '*':
			b.WriteString(".*")
			i++
		case ch == '*':
			b.WriteString("[^/]+")
		default:
			b.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return regexp.MustCompile(`^\z.`) // matches nothing
	}
	return re
}

// cdSourceName names where a Cd rule comes from, as Claude Code names a
// rule's source.
func cdSourceName(r *PolicyRule) string {
	switch {
	case r.Scope == CLIScope:
		return "CLI argument"
	case r.Scope != "":
		return settingsSourceName(r.Scope)
	case r.Source == SourceSession:
		return "current session"
	case r.Source == SourceWorkspace:
		return "workspace rules"
	}
	return "daemon configuration"
}

// CdRefusal is Claude Code's answer of /cd to a move the Cd rules refuse
// ("" when the move is allowed). dir is the directory as shown.
func CdRefusal(dir string, ch CdCheck) string {
	switch ch.Result {
	case CdBlockedByRule:
		text := ch.Rule.Text
		if text == "" {
			text = CdTool
			if ch.Rule.ResourcePattern != "" {
				text += "(" + ch.Rule.ResourcePattern + ")"
			}
		}
		src := cdSourceName(ch.Rule)
		if cdSpec(*ch.Rule) == "" {
			return "Can't move to " + dir + " — /cd is turned off by the " + text + " rule in " + src + ". Update the rule in /permissions to move between directories again."
		}
		return "Can't move to " + dir + " — it's excluded by the " + text + " rule in " + src + ". Pick a directory outside that rule, or update it in /permissions."
	case CdOutsideAllowed:
		return "Can't move to " + dir + " — /cd is limited to directories matching " + strings.Join(ch.AllowedPatterns, ", ") + ". Pick a matching directory, or add a Cd rule in /permissions."
	}
	return ""
}
