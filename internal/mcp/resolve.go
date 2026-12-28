package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// PolicyEntry is one entry of allowedMcpServers or deniedMcpServers:
// exactly one of the three fields is set.
type PolicyEntry struct {
	ServerName    string   `json:"serverName,omitempty"`
	ServerCommand []string `json:"serverCommand,omitempty"`
	ServerURL     string   `json:"serverUrl,omitempty"`
}

// Valid reports that exactly one field is set (Claude Code's rule:
// `Entry must have exactly one of "serverName", "serverCommand", or
// "serverUrl"`).
func (e PolicyEntry) Valid() bool {
	n := 0
	if e.ServerName != "" {
		n++
	}
	if len(e.ServerCommand) > 0 {
		n++
	}
	if e.ServerURL != "" {
		n++
	}
	return n == 1
}

// Policy is the organization's server policy.
type Policy struct {
	// Allowed is allowedMcpServers; AllowedSet says that a settings
	// source sets the key (an empty list then allows nothing).
	Allowed    []PolicyEntry
	AllowedSet bool
	// Denied is deniedMcpServers, merged from every source.
	Denied []PolicyEntry
}

// urlPattern compiles a serverUrl pattern: "*" matches any run of
// characters, everything else is literal.
func urlPattern(p string) *regexp.Regexp {
	parts := strings.Split(p, "*")
	for i, s := range parts {
		parts[i] = regexp.QuoteMeta(s)
	}
	re, err := regexp.Compile("(?i)^" + strings.Join(parts, ".*") + "$")
	if err != nil {
		return nil
	}
	return re
}

func urlMatches(pattern, url string) bool {
	re := urlPattern(pattern)
	if re == nil {
		return false
	}
	return re.MatchString(url) || re.MatchString(strings.TrimSuffix(url, "/")) || re.MatchString(url+"/")
}

func commandOf(s config.MCPServer) []string {
	if s.Command == "" {
		return nil
	}
	return append([]string{s.Command}, s.Args...)
}

func sameCommand(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Denies reports a server named by deniedMcpServers: by name, by its
// exact command line, or by a URL pattern.
func (p Policy) Denies(name string, s config.MCPServer) bool {
	cmd := commandOf(s)
	for _, e := range p.Denied {
		switch {
		case e.ServerName != "":
			if e.ServerName == name {
				return true
			}
		case len(e.ServerCommand) > 0:
			if cmd != nil && sameCommand(e.ServerCommand, cmd) {
				return true
			}
		case e.ServerURL != "":
			if s.URL != "" && urlMatches(e.ServerURL, s.URL) {
				return true
			}
		}
	}
	return false
}

// managedScope reports the scopes the organization itself delivers.
func managedScope(scope string) bool { return scope == ScopeEnterprise || scope == ScopeManaged }

// Allows reports whether the policy lets a server run. The deny list
// wins. Servers the organization delivers (managedMcpServers, and
// managed-mcp.json entries without a ${VAR} reference) need no allow
// list entry. With an allow list, a stdio server must match a
// serverCommand entry when the list has any (else its name), a remote
// server a serverUrl entry when the list has any (else its name).
func (p Policy) Allows(name string, c ServerConfig) bool {
	if p.Denies(name, c.MCPServer) {
		return false
	}
	if managedScope(c.Scope) && !c.ExpandedFromEnv {
		return true
	}
	if !p.AllowedSet {
		return true
	}
	hasCmd, hasURL := false, false
	for _, e := range p.Allowed {
		hasCmd = hasCmd || len(e.ServerCommand) > 0
		hasURL = hasURL || e.ServerURL != ""
	}
	byName := func() bool {
		for _, e := range p.Allowed {
			if e.ServerName != "" && e.ServerName == name {
				return true
			}
		}
		return false
	}
	switch {
	case c.URL == "" && hasCmd:
		cmd := commandOf(c.MCPServer)
		for _, e := range p.Allowed {
			if len(e.ServerCommand) > 0 && sameCommand(e.ServerCommand, cmd) {
				return true
			}
		}
		return false
	case c.URL != "" && hasURL:
		for _, e := range p.Allowed {
			if e.ServerURL != "" && urlMatches(e.ServerURL, c.URL) {
				return true
			}
		}
		return false
	}
	return byName()
}

// CheckAdd is the policy check of "mcp add", with Claude Code's errors.
func (p Policy) CheckAdd(name string, e *Entry, scope string) error {
	c := ServerConfig{Name: name, Scope: scope, MCPServer: expandServer(e.Server)}
	raw := ServerConfig{Name: name, Scope: scope, MCPServer: e.Server}
	if p.Denies(name, c.MCPServer) || p.Denies(name, raw.MCPServer) {
		return fmt.Errorf(`Cannot add MCP server "%s": server is explicitly blocked by enterprise policy`, name)
	}
	if !p.Allows(name, c) {
		return fmt.Errorf(`Cannot add MCP server "%s": not allowed by enterprise policy`, name)
	}
	return nil
}

// States of a resolved server that is not started.
const (
	// StatePending: a .mcp.json server that waits for approval.
	StatePending = "pending"
	// StateRejected: a .mcp.json server the user rejected.
	StateRejected = "rejected"
	// StateDisabled: switched off for the project (/mcp).
	StateDisabled = "disabled"
)

// Approval answers of Inputs.Approval.
const (
	Approved = "approved"
	Rejected = "rejected"
	Pending  = "pending"
)

// Resolved is one server of the merged set.
type Resolved struct {
	ServerConfig
	// State is "" for a server that may run, else StatePending,
	// StateRejected or StateDisabled.
	State string
}

// Inputs are the scopes Resolve merges.
type Inputs struct {
	User, Project, Local, Managed, Enterprise, Dynamic []Definition
	// Plugin are the servers of enabled plugins.
	Plugin []ServerConfig
	// EnterprisePresent: managed-mcp.json exists and has exclusive
	// control (only it and managedMcpServers supply servers).
	EnterprisePresent bool
	// Strict is --strict-mcp-config: only the dynamic servers.
	Strict bool
	// Approval says whether a .mcp.json server is approved, rejected or
	// pending (nil: every one is pending).
	Approval func(name string) string
	// Off names the servers switched off for the project.
	Off map[string]bool
	// Policy is the organization's allow and deny lists.
	Policy Policy
	// Files names the file of each scope (ServerConfig.Source).
	Files map[string]string
}

// Result is the merged server set.
type Result struct {
	// Servers are in Claude Code's listing order: plugin, user,
	// project, local, managed, dynamic; a name defined in several scopes
	// keeps the place of its first definition and the definition of the
	// strongest scope (dynamic > managed > local > project > user >
	// plugin).
	Servers []Resolved
	// Blocked names the servers the policy refused; BlockedServers are
	// their definitions (`mcp list` shows them as blocked).
	Blocked        []string
	BlockedServers []Resolved
	// Duplicates names the plugin servers left out because another
	// server has their endpoint ("<plugin server> = <kept server>").
	Duplicates []string
	// Shadowed names "scope:name" definitions replaced by a stronger
	// scope.
	Shadowed []string
}

// Server finds a resolved server by name.
func (r Result) Server(name string) (Resolved, bool) {
	for _, s := range r.Servers {
		if s.Name == name {
			return s, true
		}
	}
	return Resolved{}, false
}

// Enterprise refusals of the dynamic scope (Claude Code's messages).
var (
	ErrStrictWithEnterprise  = errors.New("You cannot use --strict-mcp-config when an enterprise MCP config is present")
	ErrDynamicWithEnterprise = errors.New("You cannot dynamically configure MCP servers when an enterprise MCP config is present")
)

// CheckDynamic refuses --mcp-config and --strict-mcp-config when
// managed-mcp.json has exclusive control.
func CheckDynamic(enterprisePresent, strict bool, dynamic int) error {
	switch {
	case !enterprisePresent:
		return nil
	case strict:
		return ErrStrictWithEnterprise
	case dynamic > 0:
		return ErrDynamicWithEnterprise
	}
	return nil
}

func toConfig(d Definition, scope, source string) ServerConfig {
	c := ServerConfig{Name: d.Name, Scope: scope, Source: source, Raw: d.Raw, Missing: d.Missing, Seq: d.Seq}
	if d.Entry != nil {
		c.MCPServer = expandServer(d.Entry.Server)
		c.Unexpanded = d.Entry.Server
		c.ExpandedFromEnv = HasEnvRef(d.Entry.Server)
		c.TimeoutMS, c.HasTimeout = d.Entry.TimeoutMS, d.Entry.HasTimeout
		c.HeadersHelper, c.AlwaysLoad = d.Entry.HeadersHelper, d.Entry.AlwaysLoad
		c.AuthServerMetadataURL = d.Entry.AuthServerMetadataURL
	}
	return c
}

// Resolve merges the scopes with Claude Code's precedence and gates.
func Resolve(in Inputs) Result {
	var res Result
	index := map[string]int{}
	put := func(c ServerConfig, state string) {
		if i, ok := index[c.Name]; ok {
			res.Shadowed = append(res.Shadowed, res.Servers[i].Scope+":"+c.Name)
			res.Servers[i] = Resolved{ServerConfig: c, State: state}
			return
		}
		index[c.Name] = len(res.Servers)
		res.Servers = append(res.Servers, Resolved{ServerConfig: c, State: state})
	}
	src := func(scope string) string { return in.Files[scope] }
	addScope := func(defs []Definition, scope string) {
		for _, d := range defs {
			put(toConfig(d, scope, src(scope)), "")
		}
	}
	switch {
	case in.EnterprisePresent:
		addScope(in.Managed, ScopeManaged)
		addScope(in.Enterprise, ScopeEnterprise)
	case in.Strict:
		addScope(in.Dynamic, ScopeDynamic)
	default:
		for _, c := range in.Plugin {
			put(c, "")
		}
		addScope(in.User, ScopeUser)
		stronger := map[string]bool{}
		for _, defs := range [][]Definition{in.Local, in.User, in.Managed} {
			for _, d := range defs {
				stronger[d.Name] = true
			}
		}
		for _, c := range in.Plugin {
			stronger[c.Name] = true
		}
		for _, d := range in.Project {
			approval := Pending
			if in.Approval != nil {
				approval = in.Approval(d.Name)
			}
			c := toConfig(d, ScopeProject, src(ScopeProject))
			switch approval {
			case Approved:
				put(c, "")
			case Rejected:
				if !stronger[d.Name] {
					put(c, StateRejected)
				}
			default:
				if !stronger[d.Name] {
					put(c, StatePending)
				}
			}
		}
		addScope(in.Local, ScopeLocal)
		addScope(in.Managed, ScopeManaged)
		addScope(in.Dynamic, ScopeDynamic)
	}
	// A plugin's server with the endpoint (command line or URL) of a
	// server the user configured, or of an earlier plugin server, is
	// left out, as in Claude Code (captured from 2.1.339: a user server
	// at a plugin server's URL removes the plugin's from `mcp list`).
	endpoints := map[string]string{}
	for _, s := range res.Servers {
		if s.Scope != ScopePlugin && s.State == "" {
			if k := endpointKey(s.ServerConfig); k != "" {
				endpoints[k] = s.Name
			}
		}
	}
	unique := res.Servers[:0]
	for _, s := range res.Servers {
		if s.Scope == ScopePlugin {
			if k := endpointKey(s.ServerConfig); k != "" {
				if by, dup := endpoints[k]; dup {
					res.Duplicates = append(res.Duplicates, s.Name+" = "+by)
					continue
				}
				endpoints[k] = s.Name
			}
		}
		unique = append(unique, s)
	}
	res.Servers = unique
	kept := res.Servers[:0]
	for _, s := range res.Servers {
		if !in.Policy.Allows(s.Name, s.ServerConfig) {
			res.Blocked = append(res.Blocked, s.Name)
			res.BlockedServers = append(res.BlockedServers, s)
			continue
		}
		if s.State == "" && (in.Off[s.Name] || s.Disabled) {
			s.State = StateDisabled
		}
		kept = append(kept, s)
	}
	res.Servers = kept
	return res
}

// ParseDynamic reads the values of --mcp-config: each one is a JSON
// document ({"mcpServers": {...}}) or the path of a file that holds
// one (relative paths against cwd). Later values replace the entries of
// earlier ones. Entries that are not valid are skipped and reported in
// warnings; a value that cannot be read or is not a server document is
// an error with Claude Code's text ("Error: Invalid MCP configuration:"
// and one line per problem).
func ParseDynamic(values []string, cwd string) (servers Object, warnings []string, err error) {
	servers = Object{}
	var fatal []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		var defs []Definition
		var diags []Diagnostic
		if json.Valid([]byte(v)) {
			defs, diags = ParseConfigDocument([]byte(v), ScopeDynamic, "command line")
		} else {
			path := v
			if !filepath.IsAbs(path) {
				path = filepath.Join(cwd, path)
			}
			defs, diags, _ = readConfigFile(path, ScopeDynamic, true)
		}
		failed := false
		for _, d := range diags {
			line := d.Message
			if d.Path != "" {
				line = d.Path + ": " + d.Message
			}
			if d.Fatal {
				failed = true
				fatal = append(fatal, line)
			} else {
				warnings = append(warnings, d.Message)
			}
		}
		if failed {
			continue
		}
		for _, d := range defs {
			written, _ := d.Entry.Written.MarshalJSON()
			servers = servers.Set(d.Name, written)
		}
	}
	if len(fatal) > 0 {
		return nil, warnings, fmt.Errorf("Error: Invalid MCP configuration:\n%s", strings.Join(fatal, "\n"))
	}
	return servers, warnings, nil
}

// DynamicDefinitions parses the server map a session carries (the
// result of ParseDynamic, as JSON text).
func DynamicDefinitions(text string) ([]Definition, []Diagnostic) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	servers, err := ParseObject([]byte(text))
	if err != nil {
		return nil, []Diagnostic{{Scope: ScopeDynamic, File: "command line", Message: "MCP config is not a valid JSON", Fatal: true}}
	}
	return ParseServerMap(servers, ScopeDynamic, "command line")
}

// endpointKey identifies what a server connects to: its URL, or its
// command line. "" when it has neither.
func endpointKey(c ServerConfig) string {
	if c.URL != "" {
		return "url:" + strings.TrimRight(c.URL, "/")
	}
	if c.Command == "" {
		return ""
	}
	return "cmd:" + c.Command + "\x00" + strings.Join(c.Args, "\x00")
}
