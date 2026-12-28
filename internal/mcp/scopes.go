package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Scopes of a server definition, with Claude Code's names. Only local,
// user and project are written by "sxh mcp add"; the others are
// read-only origins.
const (
	// ScopeLocal: ~/.sxh.json, projects["<project path>"].mcpServers.
	// The user's own servers for one project; the default of "mcp add".
	ScopeLocal = "local"
	// ScopeUser: ~/.sxh.json, top-level mcpServers.
	ScopeUser = "user"
	// ScopeProject: <project>/.mcp.json (needs the user's approval).
	ScopeProject = "project"
	// ScopeDynamic: --mcp-config (carried by the session).
	ScopeDynamic = "dynamic"
	// ScopeEnterprise: managed-mcp.json in the managed settings
	// directory. When the file exists it has exclusive control.
	ScopeEnterprise = "enterprise"
	// ScopeClaudeAI: claude.ai connectors. sxh has no such service; the
	// name is accepted where Claude Code accepts it.
	ScopeClaudeAI = "claudeai"
	// ScopeManaged: the managedMcpServers key of the managed settings.
	ScopeManaged = "managed"
	// ScopeAgent: an agent's frontmatter.
	ScopeAgent = "agent"
	// ScopePlugin: an enabled plugin (sxh's name for Claude Code's
	// plugin servers, which carry no scope of their own there).
	ScopePlugin = "plugin"
)

// Scopes is the list "mcp add -s" names in its error.
var Scopes = []string{ScopeLocal, ScopeUser, ScopeProject, ScopeDynamic, ScopeEnterprise, ScopeClaudeAI, ScopeManaged, ScopeAgent}

// ParseScope vets a -s value ("" is local).
func ParseScope(s string) (string, error) {
	if s == "" {
		return ScopeLocal, nil
	}
	for _, k := range Scopes {
		if k == s {
			return s, nil
		}
	}
	return "", fmt.Errorf("Invalid scope: %s. Must be one of: %s", s, strings.Join(Scopes, ", "))
}

// ParseTransport vets a -t value ("" is stdio).
func ParseTransport(s string) (string, error) {
	switch s {
	case "":
		return "stdio", nil
	case "streamable-http":
		return "http", nil
	case "stdio", "sse", "http":
		return s, nil
	}
	return "", fmt.Errorf("Invalid transport type: %s. Must be one of: stdio, sse, http (or streamable-http)", s)
}

// ParseHeaders turns -H "Name: value" options into an object.
func ParseHeaders(list []string) (Object, error) {
	out := Object{}
	for _, h := range list {
		i := strings.Index(h, ":")
		if i < 0 {
			return nil, fmt.Errorf(`Invalid header format: "%s". Expected format: "Header-Name: value"`, h)
		}
		name, value := strings.TrimSpace(h[:i]), strings.TrimSpace(h[i+1:])
		if name == "" {
			return nil, fmt.Errorf(`Invalid header: "%s". Header name cannot be empty.`, h)
		}
		v, _ := json.Marshal(value)
		out = out.Set(name, v)
	}
	return out, nil
}

// ParseEnvPairs turns -e KEY=value options into an object.
func ParseEnvPairs(list []string) (Object, error) {
	out := Object{}
	for _, e := range list {
		k, v, ok := strings.Cut(e, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("Invalid environment variable format: %s, environment variables should be added as: -e KEY1=value1 -e KEY2=value2", e)
		}
		raw, _ := json.Marshal(v)
		out = out.Set(k, raw)
	}
	return out, nil
}

// ScopeLabel is the "Scope:" line of "mcp get".
func ScopeLabel(scope string) string {
	switch scope {
	case ScopeLocal:
		return "Local config (private to you in this project)"
	case ScopeProject:
		return "Project config (shared via .mcp.json)"
	case ScopeUser:
		return "User config (available in all your projects)"
	case ScopeDynamic:
		return "Dynamic config (from command line)"
	case ScopeEnterprise:
		return "Enterprise config (managed by your organization)"
	case ScopeManaged:
		return "Managed settings (provided by your organization)"
	case ScopeClaudeAI:
		return "claude.ai config"
	case ScopeAgent:
		return "Agent config (from agent frontmatter)"
	case ScopePlugin:
		return "Plugin config (from an enabled plugin)"
	}
	return scope
}

// ScopeHeading is the group heading of the /mcp dialog.
func ScopeHeading(scope string) string {
	switch scope {
	case ScopeProject:
		return "Project MCPs"
	case ScopeUser:
		return "User MCPs"
	case ScopeLocal:
		return "Local MCPs"
	case ScopeEnterprise:
		return "Enterprise MCPs"
	case ScopeManaged:
		return "Managed MCPs"
	case ScopeAgent:
		return "Agent MCPs"
	case ScopePlugin:
		return "Plugin MCPs"
	case ScopeDynamic:
		return "Dynamic MCPs"
	}
	return "Other MCPs"
}

// ManagedFileName is the enterprise server file of the managed
// settings directory.
const ManagedFileName = "managed-mcp.json"

// ProjectFileName is the project server file.
const ProjectFileName = ".mcp.json"

// ManagedDir is the managed settings directory of this system, or the
// one CLAUDE_CODE_MANAGED_SETTINGS_PATH names.
func ManagedDir() string {
	if _, dir, ok := config.ManagedSettingsOverride(); ok {
		return dir
	}
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/sxh"
	}
	return "/etc/sxh"
}

// ProjectFilePath is the project server file of a project root.
func ProjectFilePath(project string) string { return filepath.Join(project, ProjectFileName) }

// Store reads and writes the server definitions of the file scopes.
type Store struct {
	// Home is the user's sxh directory layout: its global file
	// (~/.sxh.json) holds the user and local scopes.
	Home sxhhome.Layout
	// Project is the absolute project root: the key of the local scope
	// and the directory of .mcp.json.
	Project string
	// ManagedDir holds managed-mcp.json ("" = none).
	ManagedDir string
}

// NewStore is the store of a project with the user's own files.
func NewStore(project string) *Store {
	return &Store{Home: sxhhome.Default(), Project: filepath.Clean(project), ManagedDir: ManagedDir()}
}

// Key is the entry of the project in the global file, as Claude Code
// names it: the canonical root of the git repository that holds the
// project (the main checkout for a linked worktree), else the project
// directory itself.
func (s *Store) Key() string { return ProjectKey(s.Project) }

// ProjectKey is Claude Code's key of a directory in the "projects" of
// the global file (see Store.Key).
func ProjectKey(dir string) string {
	dir = filepath.Clean(dir)
	for d := dir; ; d = filepath.Dir(d) {
		git := filepath.Join(d, ".git")
		st, err := os.Stat(git)
		if err == nil {
			if st.IsDir() {
				return d
			}
			if root := worktreeMain(git); root != "" {
				return root
			}
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}

// worktreeMain resolves the ".git" file of a linked worktree
// ("gitdir: <main>/.git/worktrees/<name>") to the main checkout.
func worktreeMain(gitFile string) string {
	data, err := os.ReadFile(gitFile)
	if err != nil {
		return ""
	}
	line, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return ""
	}
	gitdir := strings.TrimSpace(line)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(filepath.Dir(gitFile), gitdir)
	}
	common := gitdir
	if c, err := os.ReadFile(filepath.Join(gitdir, "commondir")); err == nil {
		common = strings.TrimSpace(string(c))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitdir, common)
		}
	} else {
		return ""
	}
	common = filepath.Clean(common)
	if filepath.Base(common) != ".git" {
		return ""
	}
	return filepath.Dir(common)
}

// GlobalPath is the global state file ("" when the home is unknown).
func (s *Store) GlobalPath() string {
	if !s.Home.Valid() {
		return ""
	}
	return s.Home.GlobalFile()
}

// EnterprisePath is managed-mcp.json ("" without a managed directory).
func (s *Store) EnterprisePath() string {
	if s.ManagedDir == "" {
		return ""
	}
	return filepath.Join(s.ManagedDir, ManagedFileName)
}

// DescribeFile names where a scope is stored, as "File modified:" and
// "mcp remove" print it.
func (s *Store) DescribeFile(scope string) string {
	switch scope {
	case ScopeUser:
		return s.GlobalPath()
	case ScopeProject:
		return ProjectFilePath(s.Project)
	case ScopeLocal:
		return fmt.Sprintf("%s [project: %s]", s.GlobalPath(), s.Key())
	case ScopeDynamic:
		return "Dynamically configured"
	case ScopeEnterprise:
		return s.EnterprisePath()
	case ScopeManaged:
		return "managed settings (managedMcpServers)"
	case ScopeClaudeAI:
		return "claude.ai"
	case ScopeAgent:
		return "agent frontmatter"
	}
	return scope
}

// Diagnostic is a problem of a configuration file or of one entry.
type Diagnostic struct {
	Scope string
	File  string
	// Path is "mcpServers.<name>" for an entry, "" for the file.
	Path   string
	Server string
	// Message is Claude Code's text.
	Message string
	// Fatal is true when the file contributed nothing.
	Fatal bool
	// Line and Column place a JSON syntax error (0: none).
	Line, Column int
}

// Text is the message with the place of a syntax error, as Claude Code
// shows it: "MCP config is not a valid JSON (line 1, column 15)".
func (d Diagnostic) Text() string {
	if d.Line == 0 {
		return d.Message
	}
	return fmt.Sprintf("%s (line %d, column %d)", d.Message, d.Line, d.Column)
}

// Error implements error.
func (d Diagnostic) Error() string {
	if d.Path != "" {
		return d.File + ": " + d.Path + ": " + d.Text()
	}
	return d.File + ": " + d.Text()
}

// Definition is one server of a scope, before the scopes are merged.
type Definition struct {
	Name string
	// Raw is the entry as written.
	Raw   json.RawMessage
	Entry *Entry
	// Missing lists the ${VAR} references that are not set.
	Missing []string
	// Seq is the entry's place in its file's "mcpServers", from 0.
	Seq int
}

// MaxConfigBytes bounds a server file (Claude Code's limit).
const MaxConfigBytes = 2 << 20

// ParseServerMap validates the entries of a "mcpServers" object. Invalid
// entries are skipped and reported with Claude Code's messages; missing
// variables are reported and the entry is kept.
func ParseServerMap(servers Object, scope, file string) ([]Definition, []Diagnostic) {
	var out []Definition
	var diags []Diagnostic
	warn := func(name, msg string) {
		diags = append(diags, Diagnostic{Scope: scope, File: file, Path: "mcpServers." + name, Server: name, Message: msg})
	}
	for seq, f := range servers {
		name := f.Key
		e, err := ParseEntry(f.Value)
		if err != nil {
			msg := EntryMessage(err)
			o, _ := ParseObject(f.Value)
			switch {
			case strings.HasPrefix(msg, `unknown "type"`):
				var typ string
				if raw, ok := o.Get("type"); ok {
					_ = json.Unmarshal(raw, &typ)
				}
				warn(name, fmt.Sprintf(`Skipped — unknown MCP server type "%s" for server "%s"`, typ, name))
			case strings.HasPrefix(msg, `it has a "url" but no "type"`):
				warn(name, fmt.Sprintf(`Skipped — MCP server "%s" has a "url" but no "type"; add "type": "http" (or "sse" / "ws") to this entry`, name))
			case strings.HasPrefix(msg, "not a JSON object"):
				warn(name, fmt.Sprintf(`Skipped — invalid MCP server config for "%s": (root): expected object, received %s`, name, jsonKind(f.Value)))
			case strings.HasPrefix(msg, "it needs a"), strings.HasPrefix(msg, "leave out"):
				warn(name, fmt.Sprintf(`Skipped — invalid MCP server config for "%s": command: expected string, received undefined`, name))
			default:
				warn(name, fmt.Sprintf(`Skipped — invalid MCP server config for "%s": %s`, name, msg))
			}
			continue
		}
		d := Definition{Name: name, Raw: f.Value, Entry: e, Seq: seq}
		if _, d.Missing = ExpandServer(e.Server, nil); len(d.Missing) > 0 {
			warn(name, "Missing environment variables: "+strings.Join(d.Missing, ", "))
		}
		out = append(out, d)
	}
	return out, diags
}

// ParseConfigDocument reads a {"mcpServers": {...}} document.
func ParseConfigDocument(data []byte, scope, file string) ([]Definition, []Diagnostic) {
	fatal := func(msg string) ([]Definition, []Diagnostic) {
		return nil, []Diagnostic{{Scope: scope, File: file, Message: msg, Fatal: true}}
	}
	// Claude Code 2.1.358 (live): a document that is JSON but not an
	// object is the schema's error; null reads as no JSON.
	if k := jsonKind(data); json.Valid(data) && k != "object" && k != "null" && k != "undefined" {
		return fatal("Invalid input: expected object, received " + k)
	}
	if jsonKind(data) == "null" {
		return fatal("MCP config is not a valid JSON")
	}
	doc, err := ParseObject(data)
	if err != nil {
		defs, diags := fatal("MCP config is not a valid JSON")
		var se *SyntaxError
		if errors.As(err, &se) {
			diags[0].Line, diags[0].Column = Position(data, se.Index)
		}
		return defs, diags
	}
	raw, ok := doc.Get("mcpServers")
	if !ok {
		if doc.Has("servers") {
			return nil, []Diagnostic{{Scope: scope, File: file, Path: "mcpServers", Message: `Missing "mcpServers" — found "servers" instead. sxh reads MCP servers from the "mcpServers" key.`, Fatal: true}}
		}
		return nil, []Diagnostic{{Scope: scope, File: file, Path: "mcpServers", Message: "Invalid input: expected record, received undefined", Fatal: true}}
	}
	if jsonKind(raw) != "object" {
		return nil, []Diagnostic{{Scope: scope, File: file, Path: "mcpServers", Message: "Invalid input: expected record, received " + jsonKind(raw), Fatal: true}}
	}
	servers, err := ParseObject(raw)
	if err != nil {
		return fatal("MCP config is not a valid JSON")
	}
	return ParseServerMap(servers, scope, file)
}

// readConfigFile reads a server file. A missing file is no servers and
// no diagnostic unless required.
func readConfigFile(path, scope string, required bool) ([]Definition, []Diagnostic, bool) {
	fatal := func(msg string) ([]Definition, []Diagnostic, bool) {
		return nil, []Diagnostic{{Scope: scope, File: path, Message: msg, Fatal: true}}, true
	}
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotDir(err)) {
		if required {
			_, d, _ := fatal("MCP config file not found: " + path)
			return nil, d, false
		}
		return nil, nil, false
	}
	if err != nil {
		return fatal("Failed to read file: " + err.Error())
	}
	if !st.Mode().IsRegular() || st.Size() > MaxConfigBytes {
		return fatal(fmt.Sprintf("MCP config is not a regular file or exceeds %d bytes: %s", MaxConfigBytes, path))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fatal("Failed to read file: " + err.Error())
	}
	if scope == ScopeProject && len(bytes.TrimSpace(data)) == 0 {
		return nil, nil, true
	}
	defs, diags := ParseConfigDocument(data, scope, path)
	return defs, diags, true
}

// errNotDir returns err when it says that a path component is not a
// directory (the file cannot exist), else a value nothing matches.
func errNotDir(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) && strings.Contains(pe.Err.Error(), "not a directory") {
		return err
	}
	return errNoMatch
}

var errNoMatch = errors.New("no match")

// readGlobal reads the global state file (an empty state without one).
func (s *Store) readGlobal() (*sxhhome.Global, error) {
	if !s.Home.Valid() {
		return &sxhhome.Global{}, nil
	}
	return s.Home.ReadGlobal()
}

func globalServers(raw json.RawMessage, scope, file string) ([]Definition, []Diagnostic) {
	if len(raw) == 0 {
		return nil, nil
	}
	if jsonKind(raw) != "object" {
		return nil, []Diagnostic{{Scope: scope, File: file, Path: "mcpServers", Message: "Invalid input: expected record, received " + jsonKind(raw), Fatal: true}}
	}
	servers, err := ParseObject(raw)
	if err != nil {
		return nil, []Diagnostic{{Scope: scope, File: file, Message: "MCP config is not a valid JSON", Fatal: true}}
	}
	return ParseServerMap(servers, scope, file)
}

// User reads the user scope.
func (s *Store) User() ([]Definition, []Diagnostic) {
	g, err := s.readGlobal()
	if err != nil {
		return nil, []Diagnostic{{Scope: ScopeUser, File: s.GlobalPath(), Message: err.Error(), Fatal: true}}
	}
	return globalServers(g.Raw(sxhhome.KeyMCPServers), ScopeUser, s.GlobalPath())
}

// Local reads the local scope of the project.
func (s *Store) Local() ([]Definition, []Diagnostic) {
	g, err := s.readGlobal()
	if err != nil {
		return nil, []Diagnostic{{Scope: ScopeLocal, File: s.GlobalPath(), Message: err.Error(), Fatal: true}}
	}
	return globalServers(g.Project(s.Key()).Raw(sxhhome.KeyMCPServers), ScopeLocal, s.GlobalPath())
}

// ProjectFiles lists the .mcp.json files that apply to the project: the
// one of each directory from the file system root down to the project
// root (a nearer file wins over a farther one).
func (s *Store) ProjectFiles() []string {
	var dirs []string
	for d := s.Project; ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if filepath.Dir(d) == d {
			break
		}
	}
	out := make([]string, 0, len(dirs))
	for i := len(dirs) - 1; i >= 0; i-- {
		out = append(out, ProjectFilePath(dirs[i]))
	}
	return out
}

// ProjectScope reads the project scope: every .mcp.json from the root
// of the file system down to the project root, nearer files replacing
// the entries of farther ones.
func (s *Store) ProjectScope() ([]Definition, []Diagnostic) {
	var out []Definition
	var diags []Diagnostic
	index := map[string]int{}
	for _, p := range s.ProjectFiles() {
		defs, d, _ := readConfigFile(p, ScopeProject, false)
		diags = append(diags, d...)
		for _, def := range defs {
			if i, ok := index[def.Name]; ok {
				out[i] = def
				continue
			}
			index[def.Name] = len(out)
			out = append(out, def)
		}
	}
	return out, diags
}

// Enterprise reads managed-mcp.json. present says that the file exists:
// it then has exclusive control over the server set, even when it
// cannot be parsed.
func (s *Store) Enterprise() (defs []Definition, diags []Diagnostic, present bool) {
	p := s.EnterprisePath()
	if p == "" {
		return nil, nil, false
	}
	return readConfigFile(p, ScopeEnterprise, false)
}

// readProjectDocument reads the project root's own .mcp.json for a
// write: the whole document and its mcpServers.
func (s *Store) readProjectDocument() (doc, servers Object, err error) {
	p := ProjectFilePath(s.Project)
	st, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Object{}, Object{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > MaxConfigBytes {
		return nil, nil, fmt.Errorf("Can't read .mcp.json: it isn't a regular file or is larger than %d bytes. Fix or remove it, then run the command again.", MaxConfigBytes)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return Object{}, Object{}, nil
	}
	malformed := errors.New(".mcp.json is malformed (not valid JSON, or mcpServers is not an object)")
	doc, err = ParseObject(data)
	if err != nil {
		return nil, nil, malformed
	}
	servers = Object{}
	if raw, ok := doc.Get("mcpServers"); ok {
		if jsonKind(raw) != "object" {
			return nil, nil, malformed
		}
		if servers, err = ParseObject(raw); err != nil {
			return nil, nil, malformed
		}
	}
	return doc, servers, nil
}

func (s *Store) writeProjectDocument(doc, servers Object) error {
	raw, _ := servers.MarshalJSON()
	doc = doc.Set("mcpServers", raw)
	return sxhhome.WriteFileAtomic(ProjectFilePath(s.Project), doc.Indented(), 0o644)
}

// has reports a server of the scope by name, as stored.
func (s *Store) has(scope, name string) (bool, error) {
	switch scope {
	case ScopeProject:
		_, servers, err := s.readProjectDocument()
		if err != nil {
			return false, err
		}
		return servers.Has(name), nil
	case ScopeUser, ScopeLocal:
		g, err := s.readGlobal()
		if err != nil {
			return false, err
		}
		raw := g.Raw(sxhhome.KeyMCPServers)
		if scope == ScopeLocal {
			raw = g.Project(s.Key()).Raw(sxhhome.KeyMCPServers)
		}
		servers, _ := ParseObject(raw)
		return servers.Has(name), nil
	}
	return false, nil
}

// Entry returns the stored entry of a server in a writable scope (nil
// when there is none).
func (s *Store) Entry(scope, name string) json.RawMessage {
	var servers Object
	switch scope {
	case ScopeProject:
		_, servers, _ = s.readProjectDocument()
	case ScopeUser, ScopeLocal:
		g, err := s.readGlobal()
		if err != nil {
			return nil
		}
		raw := g.Raw(sxhhome.KeyMCPServers)
		if scope == ScopeLocal {
			raw = g.Project(s.Key()).Raw(sxhhome.KeyMCPServers)
		}
		servers, _ = ParseObject(raw)
	}
	raw, _ := servers.Get(name)
	return raw
}

// Has reports whether the scope stores a server of that name.
func (s *Store) Has(scope, name string) bool {
	ok, _ := s.has(scope, name)
	return ok
}

// Names lists the names stored in a writable scope, in file order.
func (s *Store) Names(scope string) []string {
	switch scope {
	case ScopeProject:
		_, servers, _ := s.readProjectDocument()
		return servers.Keys()
	case ScopeUser, ScopeLocal:
		g, err := s.readGlobal()
		if err != nil {
			return nil
		}
		raw := g.Raw(sxhhome.KeyMCPServers)
		if scope == ScopeLocal {
			raw = g.Project(s.Key()).Raw(sxhhome.KeyMCPServers)
		}
		servers, _ := ParseObject(raw)
		return servers.Keys()
	}
	return nil
}

// updateGlobalServers rewrites the mcpServers of the user or the local
// scope in the global file.
func (s *Store) updateGlobalServers(scope string, fn func(Object) (Object, error)) error {
	if !s.Home.Valid() {
		return errors.New("no home directory: cannot write " + sxhhome.GlobalName)
	}
	return s.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		if scope == ScopeUser {
			servers, _ := ParseObject(g.Raw(sxhhome.KeyMCPServers))
			next, err := fn(servers)
			if err != nil {
				return err
			}
			raw, _ := next.MarshalJSON()
			g.SetRaw(sxhhome.KeyMCPServers, raw)
			return nil
		}
		p := g.ProjectState(s.Key())
		servers, _ := ParseObject(p.Raw(sxhhome.KeyMCPServers))
		next, err := fn(servers)
		if err != nil {
			return err
		}
		raw, _ := next.MarshalJSON()
		p.SetRaw(sxhhome.KeyMCPServers, raw)
		return nil
	})
}

// Add stores a server in a scope. raw is validated and written in
// Claude Code's shape; the errors carry Claude Code's messages.
func (s *Store) Add(name string, raw json.RawMessage, scope string) (*Entry, error) {
	if err := CheckName(name); err != nil {
		return nil, err
	}
	e, err := ParseEntry(raw)
	if err != nil {
		return nil, fmt.Errorf("Invalid configuration: %s", EntryMessage(err))
	}
	written, _ := e.Written.MarshalJSON()
	switch scope {
	case ScopeProject:
		doc, servers, err := s.readProjectDocument()
		if err != nil {
			return nil, err
		}
		if servers.Has(name) {
			return nil, fmt.Errorf("MCP server %s already exists in .mcp.json", name)
		}
		if !doc.Has("mcpServers") {
			for _, f := range doc {
				if _, err := ParseEntry(f.Value); err == nil {
					return nil, errors.New(`Can't add to .mcp.json: it lists servers at the top level, and adding an "mcpServers" key would stop a plugin from loading them. Move them under "mcpServers", then try again. If they aren't servers, add "mcpServers": {} to the file instead.`)
				}
			}
		}
		if err := s.writeProjectDocument(doc, servers.Set(name, written)); err != nil {
			return nil, fmt.Errorf("Failed to write to .mcp.json: %v", err)
		}
	case ScopeUser, ScopeLocal:
		err := s.updateGlobalServers(scope, func(servers Object) (Object, error) {
			if servers.Has(name) {
				return nil, fmt.Errorf("MCP server %s already exists in %s config", name, scope)
			}
			return servers.Set(name, written), nil
		})
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("Cannot add MCP server to scope: %s", scope)
	}
	return e, nil
}

// Remove deletes a server from a scope.
func (s *Store) Remove(name, scope string) error {
	switch scope {
	case ScopeProject:
		doc, servers, err := s.readProjectDocument()
		if err != nil {
			return err
		}
		if !servers.Has(name) {
			return fmt.Errorf(`No MCP server named "%s" in .mcp.json`, name)
		}
		if err := s.writeProjectDocument(doc, servers.Delete(name)); err != nil {
			return fmt.Errorf("Failed to remove from .mcp.json: %v", err)
		}
		return nil
	case ScopeUser, ScopeLocal:
		return s.updateGlobalServers(scope, func(servers Object) (Object, error) {
			if !servers.Has(name) {
				return nil, fmt.Errorf(`No MCP server named "%s" in %s scope`, name, scope)
			}
			return servers.Delete(name), nil
		})
	}
	return fmt.Errorf("Cannot remove MCP server from scope: %s", scope)
}

// ProjectChoices are the approvals stored for the project in the global
// file (the place older versions used; the settings keys of the same
// names are the current one) and the servers switched off in /mcp.
type ProjectChoices struct {
	Enabled  []string // enabledMcpjsonServers
	Disabled []string // disabledMcpjsonServers
	// EnableAll is enableAllProjectMcpServers.
	EnableAll bool
	// Off is disabledMcpServers: servers of any scope switched off for
	// this project.
	Off []string
	// Trusted is hasTrustDialogAccepted of the project or of a parent
	// directory.
	Trusted bool
}

// Choices reads the project's keys of the global file.
func (s *Store) Choices() ProjectChoices {
	var c ProjectChoices
	g, err := s.readGlobal()
	if err != nil {
		return c
	}
	if p := g.Project(s.Key()); p != nil {
		c.Enabled = p.Strings(sxhhome.KeyEnabledMcpjsonServers)
		c.Disabled = p.Strings(sxhhome.KeyDisabledMcpjsonServers)
		c.Off = p.Strings(sxhhome.KeyDisabledMcpServers)
		_ = json.Unmarshal(p.Raw(sxhhome.KeyEnableAllProjectMcp), &c.EnableAll)
	}
	for d := s.Project; ; d = filepath.Dir(d) {
		if p := g.Project(d); p != nil && p.HasTrustDialogAccepted {
			c.Trusted = true
			break
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return c
}

// ResetProjectChoices removes the approvals and rejections of .mcp.json
// servers stored for the project in the global file.
func (s *Store) ResetProjectChoices() error {
	g, err := s.readGlobal()
	if err != nil {
		return err
	}
	p := g.Project(s.Key())
	if p == nil || (p.Raw(sxhhome.KeyEnabledMcpjsonServers) == nil && p.Raw(sxhhome.KeyDisabledMcpjsonServers) == nil && p.Raw(sxhhome.KeyEnableAllProjectMcp) == nil) {
		return nil
	}
	return s.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		if p := g.Project(s.Key()); p != nil {
			p.SetRaw(sxhhome.KeyEnabledMcpjsonServers, nil)
			p.SetRaw(sxhhome.KeyDisabledMcpjsonServers, nil)
			p.SetRaw(sxhhome.KeyEnableAllProjectMcp, nil)
		}
		return nil
	})
}

// SetProjectChoice records the decision on a .mcp.json server in the
// project's keys of the global file: the name moves to
// enabledMcpjsonServers or disabledMcpjsonServers, and all sets
// enableAllProjectMcpServers. With clearOnly the name is only removed
// from the list that contradicts the decision.
func (s *Store) SetProjectChoice(name string, approved, all, clearOnly bool) error {
	if !s.Home.Valid() {
		return errors.New("no home directory: cannot write " + sxhhome.GlobalName)
	}
	without := func(list []string) ([]string, bool) {
		out, found := []string{}, false
		for _, n := range list {
			if n == name {
				found = true
				continue
			}
			out = append(out, n)
		}
		return out, found
	}
	if clearOnly {
		c := s.Choices()
		other := c.Disabled
		if !approved {
			other = c.Enabled
		}
		if _, found := without(other); !found {
			return nil
		}
	}
	return s.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		p := g.ProjectState(s.Key())
		addKey, dropKey := sxhhome.KeyEnabledMcpjsonServers, sxhhome.KeyDisabledMcpjsonServers
		if !approved {
			addKey, dropKey = dropKey, addKey
		}
		if list, found := without(p.Strings(dropKey)); found {
			p.SetStrings(dropKey, list)
		}
		if clearOnly {
			return nil
		}
		if list, found := without(p.Strings(addKey)); !found {
			p.SetStrings(addKey, append(list, name))
		}
		if all {
			p.SetRaw(sxhhome.KeyEnableAllProjectMcp, json.RawMessage("true"))
		}
		return nil
	})
}

// SetServerOff switches a server off (or on again) for the project:
// the disabledMcpServers list of the project in the global file.
func (s *Store) SetServerOff(name string, off bool) error {
	if !s.Home.Valid() {
		return errors.New("no home directory: cannot write " + sxhhome.GlobalName)
	}
	return s.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		p := g.ProjectState(s.Key())
		cur := p.Strings(sxhhome.KeyDisabledMcpServers)
		var next []string
		found := false
		for _, n := range cur {
			if n == name {
				found = true
				if off {
					next = append(next, n)
				}
				continue
			}
			next = append(next, n)
		}
		if off && !found {
			next = append(next, name)
		}
		if off == found {
			return nil
		}
		p.SetStrings(sxhhome.KeyDisabledMcpServers, next)
		return nil
	})
}

// sortedCopy returns a sorted copy of names.
func sortedCopy(names []string) []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}
