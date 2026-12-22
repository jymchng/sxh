package permissions

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Settings rules (PERM-11): the "Tool" and "Tool(specifier)" strings of
// the permissions.allow / ask / deny arrays of the settings files
// (docs/config.md). ParseRule turns one string into policy rules.
//
// Forms:
//
//	Tool                       every call of the tool
//	Tool(*)                    the same
//	Bash(npm run test:*)       shell prefix: "npm run test" and "npm run test <anything>"
//	Bash(npm run *)            shell wildcard ("*" matches any run of characters;
//	                           a trailing " *" also matches the bare command)
//	Read(src/**), Edit(/docs/*.md), Read(~/.ssh/**), Edit(//etc/hosts)
//	                           gitignore-style file rules (see below)
//	WebFetch(domain:example.com)
//	                           the host of the call's URL
//	mcp__server                every tool of an MCP server
//	mcp__server__tool          one MCP tool
//	mcp__server__tool(param:pattern)
//	                           one parameter of an MCP tool's input, in deny
//	                           and ask rules only (mcpparam.go)
//	Agent(Explore)             a tool whose resource is a name: exact text, "*" wildcards
//
// Tool names are Claude Code's (Bash, Read, Edit, ...); ToolAliases
// lists the names that stand for other tools.
//
// File rules follow .gitignore: "*" and "?" stay inside one path
// component, "**" crosses components, and a pattern that names a
// directory covers everything below it. Anchors:
//
//	//path     an absolute path
//	~/path     relative to the home directory
//	/path      relative to the workspace root
//	./path     relative to the workspace root
//	path       with a "/" inside: relative to the workspace root;
//	           without one: matches at any depth below the workspace root

// Rule match kinds (PolicyRule.Match).
const (
	// MatchPath marks a gitignore-style file rule: ResourcePattern is an
	// absolute path pattern.
	MatchPath = "path"
	// MatchDomain marks a web rule: ResourcePattern is a host name
	// ("example.com", "*.example.com").
	MatchDomain = "domain"
	// MatchParam marks an MCP parameter rule: ResourcePattern is
	// "param:pattern", compared with one parameter of the call's input
	// (mcpparam.go).
	MatchParam = "param"
	// MatchNone marks an allow rule that is listed but matches nothing:
	// a path on a file tool that has no path rules of its own
	// (Write(src/**): only Edit(path) and Read(path) are compared with
	// files).
	MatchNone = "none"
)

// SourceSettings is a rule from a settings file (user, project, local or
// managed scope; PolicyRule.Scope says which).
const SourceSettings Source = "settings"

// RuleContext anchors relative file rules.
type RuleContext struct {
	// WorkspaceRoot is the workspace the rules apply to.
	WorkspaceRoot string
	// Home is the user's home directory.
	Home string
}

// toolAliases maps the rule names that stand for other tools than the
// one of the same name (tools are named as in Claude Code 2.1.337):
// Read rules also govern Glob and Grep, and the older Claude Code names
// (Task, KillShell, KillBash, ListPeers, MultiEdit, Brief, ProposeGoal)
// stand for today's
// tools. Any other name stands for the tool of that name; a name no tool
// has (git_commit, an sxh name of 0.1.34 such as execute_shell) matches
// nothing.
var toolAliases = map[string][]string{
	"Read":        {"Read", "Glob", "Grep"},
	"MultiEdit":   {"Edit"},
	"Task":        {"Agent"},
	"KillShell":   {"TaskStop"},
	"KillBash":    {"TaskStop"},
	"ListPeers":   {"ListAgents"},
	"Brief":       {"SendUserMessage"},
	"ProposeGoal": {"SetGoal"},
}

// pathTools are the tools whose resource is a file path: a specifier on
// them is a file rule.
var pathTools = map[string]bool{"Read": true, "Write": true, "Edit": true}

// pathRuleOf names the tool whose path rules a file tool follows; its
// own "Tool(path)" allows nothing (Claude Code 2.1.354, live:
// docs/cc-parity/captures/cc-2.1.354/edit-write-rules).
var pathRuleOf = map[string]string{
	"Write": "Edit", "NotebookEdit": "Edit", "MultiEdit": "Edit", "Glob": "Read",
}

// ToolAliases returns the Claude Code tool names accepted in settings
// rules with the sxh tools each one stands for. "Edit" and
// "NotebookEdit" stand for every registered file edit tool in deny and
// ask rules and with a path; an allow rule on the tool alone is for that
// tool only (allowTools).
func ToolAliases() map[string][]string {
	out := make(map[string][]string, len(toolAliases)+2)
	for k, v := range toolAliases {
		out[k] = append([]string(nil), v...)
	}
	out["Edit"] = FileEditTools()
	out["NotebookEdit"] = FileEditTools()
	return out
}

// resolveToolName maps the tool part of a rule to tool patterns.
func resolveToolName(name string) []string {
	switch name {
	case "Edit", "NotebookEdit":
		return FileEditTools()
	}
	if t, ok := toolAliases[name]; ok {
		return t
	}
	// "mcp__server" covers every tool of the server.
	if strings.HasPrefix(name, "mcp__") {
		if rest := strings.TrimPrefix(name, "mcp__"); rest != "" && !strings.Contains(rest, "__") && !strings.ContainsAny(rest, "*?[") {
			return []string{name + "__*"}
		}
	}
	return []string{name}
}

// allowTools maps the tool part of an allow rule to tool patterns.
// Claude Code 2.1.354 (live): Edit, Write and NotebookEdit without a path
// each allow that one tool, Edit(path) allows every tool that writes the
// file, and MultiEdit allows none.
func allowTools(name string, bare bool) []string {
	if name == "MultiEdit" || bare && (name == "Edit" || name == "NotebookEdit") {
		return []string{name}
	}
	return resolveToolName(name)
}

// SplitRule splits "Tool(specifier)" into its parts. The specifier of a
// bare "Tool" is empty.
func SplitRule(text string) (tool, spec string, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", fmt.Errorf("%w: empty rule", ErrBadRule)
	}
	open := strings.IndexByte(text, '(')
	if open < 0 {
		if strings.ContainsAny(text, ") \t\n") {
			return "", "", fmt.Errorf("%w: %q is not Tool or Tool(specifier)", ErrBadRule, text)
		}
		return text, "", nil
	}
	if !strings.HasSuffix(text, ")") {
		return "", "", fmt.Errorf("%w: %q is missing its closing parenthesis", ErrBadRule, text)
	}
	tool, spec = text[:open], text[open+1:len(text)-1]
	if tool == "" || strings.ContainsAny(tool, " \t\n") {
		return "", "", fmt.Errorf("%w: %q has no tool name before the parenthesis", ErrBadRule, text)
	}
	if strings.TrimSpace(spec) == "" {
		return "", "", fmt.Errorf("%w: %q has an empty specifier (write %s to cover every call)", ErrBadRule, text, tool)
	}
	return tool, spec, nil
}

// ErrBadRule marks a settings rule string that cannot be parsed.
var ErrBadRule = errors.New("permissions: invalid rule")

// ParseRule converts one settings rule string into policy rules of the
// given effect (one per tool the rule's name stands for). The rules have
// source SourceSettings and Text set to the string as written; the caller
// fills ID, Scope and File.
func ParseRule(text string, effect Effect, rc RuleContext) ([]PolicyRule, error) {
	if _, err := ParseEffect(string(effect)); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	name, spec, err := SplitRule(text)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(name, "mcp__") && spec != "" {
		// Claude Code 2.1.352: parentheses on an MCP rule name one
		// parameter of one tool, in deny and ask rules.
		if why := MCPParamRuleProblem(text, effect); why != "" {
			return nil, fmt.Errorf("%w: %s", ErrBadRule, why)
		}
		r := PolicyRule{Source: SourceSettings, ToolPattern: name, Effect: effect, Text: text,
			Match: MatchParam, ResourcePattern: spec}
		if err := ValidateRule(r); err != nil {
			return nil, fmt.Errorf("%w: %q: %v", ErrBadRule, text, err)
		}
		return []PolicyRule{r}, nil
	}
	if spec == "*" {
		spec = ""
	}
	if effect == Allow && spec != "" && pathRuleOf[name] != "" {
		r := PolicyRule{Source: SourceSettings, ToolPattern: name, Effect: effect, Text: text, Match: MatchNone, ResourcePattern: spec}
		if err := ValidateRule(r); err != nil {
			return nil, fmt.Errorf("%w: %q: %v", ErrBadRule, text, err)
		}
		return []PolicyRule{r}, nil
	}
	tools := resolveToolName(name)
	if effect == Allow {
		tools = allowTools(name, spec == "")
	}
	if len(tools) == 0 {
		return nil, fmt.Errorf("%w: %q names no tool", ErrBadRule, text)
	}
	_, isAlias := toolAliases[name]
	isAlias = isAlias || name == "Edit" || name == "NotebookEdit"
	var out []PolicyRule
	for _, tool := range tools {
		r := PolicyRule{Source: SourceSettings, ToolPattern: tool, Effect: effect, Text: text}
		switch {
		case spec == "":
		case strings.HasPrefix(spec, "domain:"):
			host := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(spec, "domain:")))
			if host == "" || strings.ContainsAny(host, "/ \t") {
				return nil, fmt.Errorf("%w: %q needs a host name after domain:", ErrBadRule, text)
			}
			r.Match, r.ResourcePattern = MatchDomain, host
		case pathTools[tool] || isFileEditTool(tool) || (name == "Read" && searchTools[tool]):
			// Read(path) also covers the directory the search tools
			// search (their path parameter), as Claude Code's Read rules
			// cover Glob and Grep.
			pat, err := anchorPathSpec(spec, rc)
			if err != nil {
				return nil, fmt.Errorf("%w: %q: %v", ErrBadRule, text, err)
			}
			if effect != Allow && strings.HasSuffix(strings.TrimSpace(spec), "/") {
				pat += "/*" // the folder's contents, not the folder itself
			}
			r.Match, r.ResourcePattern = MatchPath, pat
		case isAlias && searchTools[tool]:
			continue
		case tool == "Skill":
			// Claude Code's forms: Skill(name), Skill(name *) (the skill
			// with any arguments) and Skill(skill:name). The resource of
			// a Skill call is the skill's name alone, so the three name
			// the same thing.
			sk := strings.TrimSpace(strings.TrimPrefix(spec, "skill:"))
			sk = strings.TrimSuffix(strings.TrimSuffix(sk, ":*"), " *")
			sk = strings.TrimPrefix(strings.TrimSpace(sk), "/")
			if sk == "" {
				return nil, fmt.Errorf("%w: %q needs a skill name", ErrBadRule, text)
			}
			r.ResourcePattern = sk
		default:
			// Shell commands and named resources. "prefix:*" is the
			// prefix form: the command itself or the command followed by
			// arguments.
			if prefix, ok := strings.CutSuffix(spec, ":*"); ok {
				if effect == Allow && hasWildcard(prefix) {
					// Claude Code reads the prefix as it is: "*" is no
					// wildcard in it (live, 2.1.354). Deny and ask rules
					// keep the wider reading.
					prefix = EscapeGlob(prefix)
				}
				spec = prefix + " *"
			}
			r.ResourcePattern = spec
		}
		if err := ValidateRule(r); err != nil {
			return nil, fmt.Errorf("%w: %q: %v", ErrBadRule, text, err)
		}
		if effect == Allow {
			if _, literals := rankPattern(r.ToolPattern); literals == 0 {
				return nil, fmt.Errorf("%w: %q: an allow rule must name a tool (use the bypassPermissions mode to allow everything)", ErrBadRule, text)
			}
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %q names no tool that takes a specifier", ErrBadRule, text)
	}
	return out, nil
}

// anchorPathSpec turns a gitignore-style file specifier into an absolute
// path pattern.
func anchorPathSpec(spec string, rc RuleContext) (string, error) {
	spec = filepath.ToSlash(strings.TrimSpace(spec))
	root := filepath.ToSlash(rc.WorkspaceRoot)
	if root == "" {
		root = "/"
	}
	join := func(base, rest string) string {
		return strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(rest, "/")
	}
	var pat string
	switch {
	case strings.HasPrefix(spec, "//"):
		pat = "/" + strings.TrimLeft(spec, "/")
	case spec == "~" || strings.HasPrefix(spec, "~/"):
		if rc.Home == "" {
			return "", fmt.Errorf("no home directory to resolve ~")
		}
		pat = join(filepath.ToSlash(rc.Home), strings.TrimPrefix(spec, "~"))
	case strings.HasPrefix(spec, "/"):
		pat = join(root, spec)
	case strings.HasPrefix(spec, "./"):
		pat = join(root, strings.TrimPrefix(spec, "./"))
	case strings.Contains(strings.TrimSuffix(spec, "/"), "/"):
		pat = join(root, spec)
	default:
		pat = join(root, "**/"+spec)
	}
	if len(pat) > 1 {
		pat = strings.TrimSuffix(pat, "/")
	}
	if strings.Contains(pat, "/../") || strings.HasSuffix(pat, "/..") {
		return "", fmt.Errorf("a file rule must not contain ..")
	}
	return pat, nil
}

var pathGlobCache sync.Map // pattern -> *regexp.Regexp (nil when invalid)

// pathGlobRegexp compiles an absolute gitignore-style pattern: "**"
// crosses "/", "*" and "?" do not, and the pattern also covers everything
// below what it names.
func pathGlobRegexp(pattern string) *regexp.Regexp {
	if v, ok := pathGlobCache.Load(pattern); ok {
		re, _ := v.(*regexp.Regexp)
		return re
	}
	var b strings.Builder
	b.WriteString("^")
	p := pattern
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '*':
			if i+1 < len(p) && p[i+1] == '*' {
				// "**/" matches zero or more directories; "**" anything.
				j := i + 2
				if j < len(p) && p[j] == '/' {
					b.WriteString("(?:.*/)?")
					i = j
				} else {
					b.WriteString(".*")
					i = j - 1
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '\\':
			if i+1 < len(p) {
				i++
				b.WriteString(regexp.QuoteMeta(string(p[i])))
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("(?:/.*)?$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		re = nil
	}
	pathGlobCache.Store(pattern, re)
	return re
}

// absResource returns the absolute, cleaned form of a path resource.
func absResource(root, resource string) string {
	r := filepath.ToSlash(resource)
	if r == "" {
		return ""
	}
	if !path.IsAbs(r) {
		if root == "" {
			return ""
		}
		r = filepath.ToSlash(root) + "/" + r
	}
	return path.Clean(r)
}

// MatchPathRule reports whether an absolute gitignore-style pattern
// covers the path resource of a call in the given workspace.
func MatchPathRule(pattern, workspaceRoot, resource string) bool {
	abs := absResource(workspaceRoot, resource)
	if abs == "" {
		return false
	}
	re := pathGlobRegexp(pattern)
	return re != nil && re.MatchString(abs)
}

// MatchDenyPathRule is MatchPathRule for a deny or ask rule and an
// absolute path: case is ignored, and "dir/**" also covers the folder
// itself (Claude Code 2.1.354, live: with Read(secret/**) denied,
// `ls secret` and `cat Secret/s` are refused).
func MatchDenyPathRule(pattern, resource string) bool {
	abs := strings.ToLower(absResource("", resource))
	if abs == "" {
		return false
	}
	pattern = strings.ToLower(pattern)
	if re := pathGlobRegexp(pattern); re != nil && re.MatchString(abs) {
		return true
	}
	if dir, ok := strings.CutSuffix(pattern, "/**"); ok && dir != "" {
		re := pathGlobRegexp(dir)
		return re != nil && re.MatchString(abs)
	}
	return false
}

// MatchDomainRule reports whether a host pattern ("example.com",
// "*.example.com") covers the host of a URL resource.
func MatchDomainRule(pattern, resource string) bool {
	raw := strings.TrimSpace(resource)
	if raw == "" {
		return false
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	pattern = strings.ToLower(pattern)
	if rest, ok := strings.CutPrefix(pattern, "*."); ok {
		return strings.HasSuffix(host, "."+rest)
	}
	return host == pattern
}

// exactPathRule reports whether a file rule names exactly the resource of
// q (no wildcard, not one of its parent directories).
func exactPathRule(r PolicyRule, q Query) bool {
	return literalPattern(r.ResourcePattern) && r.ResourcePattern == absResource(q.WorkspaceRoot, q.Resource)
}
