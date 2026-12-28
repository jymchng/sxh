package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// HostRef is a network host a plugin references.
type HostRef struct {
	Host string `json:"host"`
	// Declared is true when the manifest's "hosts" covers it.
	Declared bool `json:"declared"`
	// Where lists the files (relative to the plugin) that mention it.
	Where []string `json:"where"`
}

// Report is the result of validating a plugin directory.
type Report struct {
	Path        string `json:"path"`
	Valid       bool   `json:"valid"`
	Name        string `json:"name,omitempty"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	Digest      string `json:"digest,omitempty"`
	// Components lists every provided component of every kind; Counts
	// has an entry for every kind, zero included.
	Components []Component    `json:"components"`
	Counts     map[string]int `json:"counts"`
	// Executables lists what would run with the user's rights: hook
	// commands, stdio MCP server commands and executable files.
	Executables []string `json:"executables"`
	// Hosts lists every referenced network host; UndeclaredHosts are
	// those missing from the manifest's "hosts".
	Hosts           []HostRef `json:"hosts"`
	UndeclaredHosts []string  `json:"undeclared_hosts"`
	Errors          []string  `json:"errors"`
	Warnings        []string  `json:"warnings"`
	// Notes are remarks that are neither errors nor warnings, so
	// --strict passes with them (Claude Code 2.1.346: files in bin/).
	Notes []string `json:"notes"`
	// Remarks are sxh's own review remarks (undeclared hosts, what
	// runs with the user's rights, a folder name that differs, no
	// components). Claude Code has none of them, so they are not
	// warnings and --strict passes with them.
	Remarks []string `json:"remarks"`
	// Directory holds the plugin directory checks (validate_directory.go).
	Directory *DirectoryReport `json:"directory,omitempty"`
	// Bin lists the files of the plugin's bin/ folder.
	Bin []string `json:"bin,omitempty"`
	// Module is the hooks module's scan (validate_modules.go).
	Module *ModuleValidation `json:"module,omitempty"`

	// Claude Code's report (2.1.353), which `sxh plugin validate`
	// prints. ManifestFile is the plugin.json read ("" with none:
	// NoManifest). ManifestErrors and ManifestWarnings are its
	// findings; Errors and Warnings flatten them with the checked
	// files' (Contents) as "<path>: <message>".
	ManifestFile     string       `json:"manifest_file,omitempty"`
	NoManifest       bool         `json:"no_manifest,omitempty"`
	ManifestErrors   []Finding    `json:"manifest_errors"`
	ManifestWarnings []Finding    `json:"manifest_warnings"`
	Contents         []FileReport `json:"contents"`
	// Provides, Runs and HostsReport are set when there is no error.
	Provides    *Provides    `json:"provides,omitempty"`
	Runs        *Runs        `json:"runs,omitempty"`
	HostsReport *HostsReport `json:"hosts_report,omitempty"`
	Advice      []Advice     `json:"advice"`
}

// BinNote is Claude Code 2.1.346's remark on a plugin with files in
// bin/. Up to 2.1.345 it was a warning, which made --strict fail.
const BinNote = "sxh loads plugins with files in bin/, but claude.ai refuses them. To publish there, move the files elsewhere and run them by path."

var urlRE = regexp.MustCompile(`https?://[A-Za-z0-9._~%:@\[\]-]+`)

// scannedExt are the file types searched for hosts: things that run or
// that instruct the model.
var scannedExt = map[string]bool{
	".md": true, ".json": true, ".sh": true, ".bash": true, ".zsh": true, ".py": true,
	".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".rb": true, ".pl": true,
	".go": true, ".lua": true, ".toml": true, ".yaml": true, ".yml": true, "": true,
}

// docFiles at the plugin root are documentation, not behaviour.
var docFiles = map[string]bool{"README.md": true, "CHANGELOG.md": true, "LICENSE": true, "LICENSE.md": true, "NOTICE": true}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	switch {
	case h == "", h == "localhost", strings.HasPrefix(h, "127."), h == "::1", h == "0.0.0.0":
		return "" // local endpoints are not a supply-chain host
	case !strings.Contains(h, ".") && !strings.Contains(h, ":"):
		return "" // placeholders such as http://host
	}
	return strings.TrimRight(h, ".")
}

func hostDeclared(host string, declared []string) bool {
	for _, d := range declared {
		d = strings.ToLower(strings.TrimSpace(d))
		if u, err := url.Parse(d); err == nil && u.Hostname() != "" {
			d = u.Hostname()
		}
		if d == host {
			return true
		}
		if strings.HasPrefix(d, "*.") && (strings.HasSuffix(host, d[1:]) || host == d[2:]) {
			return true
		}
	}
	return false
}

var knownManifestKeys = map[string]bool{
	"name": true, "version": true, "description": true, "commands": true, "skills": true,
	"agents": true, "hooks": true, "mcpServers": true, "outputStyles": true, "themes": true,
	"author": true, "homepage": true, "repository": true, "license": true, "keywords": true,
	"monitors": true, "experimental": true, "$schema": true, "dependencies": true,
	// Known to Claude Code's validator (2.1.353), which names no
	// unknown field for them.
	"workflows": true, "lspServers": true, "icon": true, "privacyPolicyUrl": true,
	"displayName": true, "channels": true, "settings": true,
	// Read by mods (validate_modules.go).
	"types": true, "engines": true, "userConfig": true, "network": true,
}

func hasFinding(list []Finding, path string) bool {
	for _, f := range list {
		if f.Path == path {
			return true
		}
	}
	return false
}

// hasComponentFolders reports whether a folder without a manifest holds
// plugin parts in their default places.
func hasComponentFolders(dir string) bool {
	for _, n := range []string{"skills", "agents", "commands", "hooks"} {
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

// Validate inspects a plugin directory without enabling anything and
// reports every component, executable and referenced network host, with
// Claude Code 2.1.353's checks (validate_cc.go, validate_contents.go,
// validate_provides.go, validate_directory*.go).
func Validate(dir string) (r Report) {
	r = Report{Path: dir, Components: []Component{}, Counts: map[string]int{}, Executables: []string{},
		Hosts: []HostRef{}, UndeclaredHosts: []string{}, Errors: []string{}, Warnings: []string{}, Notes: []string{}, Remarks: []string{},
		ManifestErrors: []Finding{}, ManifestWarnings: []Finding{}, Contents: []FileReport{}, Advice: []Advice{}}
	for _, k := range Kinds {
		r.Counts[k] = 0
	}
	defer r.finish()
	st, err := os.Stat(dir)
	if err != nil {
		// Claude Code 2.1.358 (live).
		r.ManifestFile = dir
		r.ManifestErrors = append(r.ManifestErrors, Finding{Path: "file", Message: "File not found: " + dir})
		return r
	}
	if !st.IsDir() {
		r.ManifestErrors = append(r.ManifestErrors, Finding{Message: fmt.Sprintf("%s is not a directory", dir)})
		return r
	}
	mp, err := findManifest(dir)
	if err != nil {
		// Claude Code: a folder with no plugin.json has its components
		// and the plugin directory's checks validated. A folder with
		// none of the component folders is refused (2.1.358, live: a
		// folder holding only "cmds/"; which folders count was not
		// measured beyond skills, agents, commands and hooks together).
		if !hasComponentFolders(dir) {
			r.ManifestFile = dir
			r.ManifestErrors = append(r.ManifestErrors, Finding{Path: "directory", Message: "No manifest found in directory. Expected .claude-plugin/marketplace.json or .claude-plugin/plugin.json"})
			return r
		}
		r.NoManifest = true
		r.Contents = append(r.Contents, contentChecks(dir)...)
		r.Directory = directoryNoManifest(dir)
		return r
	}
	r.ManifestFile = mp
	raw, err := os.ReadFile(mp)
	if err != nil {
		r.ManifestErrors = append(r.ManifestErrors, Finding{Path: "file", Message: "Failed to read file: " + err.Error()})
		return r
	}
	keys := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &keys); err != nil {
		var top any
		if json.Unmarshal(raw, &top) != nil {
			r.ManifestErrors = append(r.ManifestErrors, Finding{Path: "json", Message: "Invalid JSON syntax: " + jsonSyntaxMessage(raw, err)})
		} else {
			// Claude Code 2.1.358 (live).
			r.ManifestErrors = append(r.ManifestErrors, Finding{Path: "root", Message: "manifest must be an object"})
		}
		return r
	}
	_, order := manifestKeys(raw)
	schema := schemaIssues(keys)
	r.ManifestErrors = append(r.ManifestErrors, schema...)
	pathErrs, pathWarns, missing := checkPaths(dir, keys)
	r.ManifestErrors = append(r.ManifestErrors, pathErrs...)

	var name string
	_ = json.Unmarshal(keys["name"], &name)
	if name != "" && !strings.ContainsAny(name, " \t\n") && !kebabName.MatchString(name) {
		r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: "name", Message: fmt.Sprintf("Plugin name %q is not kebab-case. ", name) + notKebabTail})
	}
	r.ManifestWarnings = append(r.ManifestWarnings, pathWarns...)
	for _, k := range order {
		switch {
		case marketplaceOnlyKeys[k]:
			r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: k, Message: fmt.Sprintf("Field '%s' belongs in the marketplace entry (marketplace.json), not plugin.json. It's harmless here but unused — Claude Code ignores it at load time.", k)})
		case !knownManifestKeys[k] && !quietKeys[k]:
			r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: k, Message: unknownFieldWarning(k)})
		}
	}
	// Claude Code's warnings for the experimental components.
	for _, k := range []string{"monitors", "themes"} {
		if _, top := keys[k]; top {
			r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: k, Message: fmt.Sprintf("'%s' is an experimental component; declare it under 'experimental.%s' instead of at the top level. Top-level still loads for now but will be removed in a future release.", k, k)})
		}
	}
	var exp map[string]json.RawMessage
	if json.Unmarshal(keys["experimental"], &exp) == nil {
		var names []string
		for k := range exp {
			if k != "themes" && k != "monitors" && k != "evals" {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		for _, k := range names {
			r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: "experimental." + k, Message: fmt.Sprintf("Unknown field '%s'. Claude Code ignores it at load time.", k)})
		}
	}
	r.ManifestWarnings = append(r.ManifestWarnings, shapeWarnings(keys, order)...)
	if len(schema) == 0 {
		if zodType(keys["version"]) != "string" {
			r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: "version", Message: `No version specified. Consider adding a version following semver (e.g., "1.0.0")`})
		}
		if zodType(keys["description"]) != "string" {
			r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: "description", Message: "No description provided. Adding a description helps users understand what your plugin does"})
		}
		if _, has := keys["author"]; !has {
			r.ManifestWarnings = append(r.ManifestWarnings, Finding{Path: "author", Message: "No author information provided. Consider adding author details for plugin attribution"})
		}
	}

	p, err := Load(dir, ScopeUser)
	if err != nil {
		if len(schema) == 0 {
			r.ManifestErrors = append(r.ManifestErrors, Finding{Message: err.Error()})
		}
		// The plugin directory's checks run on what can be read.
		r.Contents = append(r.Contents, contentChecks(dir)...)
		stub := &Plugin{Name: name, Dir: dir, ManifestPath: mp}
		_ = json.Unmarshal(raw, &stub.Manifest)
		r.Directory = directoryChecks(stub, keys)
		return r
	}
	r.Name, r.Version, r.Description, r.Digest = p.Name, p.Version, p.Description, p.Digest
	r.Components = append(r.Components, p.Components()...)
	r.Counts = p.Counts()
	hooksFile := map[string]bool{}
	for _, c := range contentChecks(dir) {
		if c.Type == "hooks" || c.Type == "mcp" {
			hooksFile[c.Type] = true
		}
		r.Contents = append(r.Contents, c)
	}
	for _, prob := range p.Problems {
		switch {
		case missing[prob]:
		case hooksFile["hooks"] && strings.HasPrefix(prob, "hooks: "):
		case hooksFile["mcp"] && strings.HasPrefix(prob, "mcpServers: "):
		case strings.HasPrefix(prob, "mcpServers: ") && hasFinding(schema, "mcpServers"):
		case strings.Contains(prob, "Missing environment variables: user_config."):
			// Options are filled in when the plugin loads.
		default:
			r.ManifestErrors = append(r.ManifestErrors, Finding{Message: prob})
		}
	}
	for _, d := range p.Manifest.Dependencies {
		if err := d.Check(); err != nil {
			r.ManifestErrors = append(r.ManifestErrors, Finding{Message: err.Error()})
		}
		if d.Name == p.Name && d.Marketplace == "" {
			r.ManifestErrors = append(r.ManifestErrors, Finding{Message: fmt.Sprintf("dependency %q names the plugin itself", d.Name)})
		}
	}
	if base := filepath.Base(p.Dir); base != p.Name {
		r.Remarks = append(r.Remarks, fmt.Sprintf("directory name %q differs from the plugin name %q; it must match to be loaded from a plugins directory", base, p.Name))
	}

	execs := map[string]bool{}
	// warnExecs is false while the only executables are files in bin/:
	// those are a note (BinNote), so --strict passes with them.
	warnExecs := len(p.Hooks) > 0 || len(p.Monitors) > 0
	for _, h := range p.Hooks {
		execs["hook "+h.Event+": "+h.Command] = true
	}
	for _, d := range p.Monitors {
		execs["monitor "+d.Name+" ("+d.When+"): "+d.Command] = true
	}
	hosts := map[string]map[string]bool{}
	addHost := func(raw, where string) {
		if h := hostOf(raw); h != "" {
			if hosts[h] == nil {
				hosts[h] = map[string]bool{}
			}
			hosts[h][where] = true
		}
	}
	for _, s := range p.MCPServers {
		if s.IsHTTP() {
			addHost(s.URL, "mcp server "+s.Name)
		} else {
			execs["mcp server "+s.Name+": "+s.Summary()] = true
			warnExecs = true
		}
	}
	walkErr := walkFiles(p.Dir, func(rel, abs string, info fs.FileInfo) error {
		inBin := strings.HasPrefix(filepath.ToSlash(rel), "bin/")
		if inBin {
			r.Bin = append(r.Bin, strings.TrimPrefix(filepath.ToSlash(rel), "bin/"))
		}
		if info.Mode().Perm()&0o111 != 0 {
			execs["file "+rel] = true
			if !inBin {
				warnExecs = true
			}
		}
		if docFiles[rel] || !scannedExt[strings.ToLower(filepath.Ext(rel))] || info.Size() > maxFileBytes {
			return nil
		}
		b, err := os.ReadFile(abs)
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			return nil
		}
		for _, m := range urlRE.FindAll(b, -1) {
			addHost(string(m), rel)
		}
		return nil
	})
	if walkErr != nil {
		r.ManifestErrors = append(r.ManifestErrors, Finding{Message: walkErr.Error()})
	}
	for e := range execs {
		r.Executables = append(r.Executables, e)
	}
	sort.Strings(r.Executables)
	names := make([]string, 0, len(hosts))
	for h := range hosts {
		names = append(names, h)
	}
	sort.Strings(names)
	declared := append(append([]string(nil), p.Manifest.Hosts...), p.Manifest.NetworkHosts()...)
	for _, h := range names {
		where := make([]string, 0, len(hosts[h]))
		for w := range hosts[h] {
			where = append(where, w)
		}
		sort.Strings(where)
		ref := HostRef{Host: h, Declared: hostDeclared(h, declared), Where: where}
		r.Hosts = append(r.Hosts, ref)
		if !ref.Declared {
			r.UndeclaredHosts = append(r.UndeclaredHosts, h)
		}
	}
	if len(r.UndeclaredHosts) > 0 {
		r.Remarks = append(r.Remarks, fmt.Sprintf("%d network host(s) are referenced but not declared in \"network.hosts\": %s",
			len(r.UndeclaredHosts), strings.Join(r.UndeclaredHosts, ", ")))
	}
	sort.Strings(r.Bin)
	if len(r.Components) == 0 && !hasHooksModule(p) && len(r.Bin) == 0 {
		r.Remarks = append(r.Remarks, "plugin provides no components")
	}
	if len(r.Bin) > 0 {
		r.Notes = append(r.Notes, BinNote)
		// Claude Code lists the note as a section of its own,
		// "Validating plugin: <dir>/bin".
		r.Contents = append([]FileReport{{File: filepath.Join(p.Dir, "bin"), Type: "plugin", Errors: []Finding{}, Warnings: []Finding{}, Notes: []string{BinNote}}}, r.Contents...)
	}
	if len(r.Executables) > 0 && warnExecs {
		r.Remarks = append(r.Remarks, "hooks, MCP servers and bundled executables run with your user's rights")
	}
	if r.Module = ValidateModule(p); r.Module != nil {
		for _, e := range r.Module.Errors {
			r.ManifestErrors = append(r.ManifestErrors, Finding{Message: e})
		}
	}
	r.Directory = directoryChecks(p, keys)
	if r.errorCount() == 0 {
		buildProvides(&r, p, keys)
		r.Advice = readmeAdvice(p)
	}
	return r
}

// errorCount counts the errors of the manifest and of the checked files.
func (r *Report) errorCount() int {
	n := len(r.ManifestErrors)
	for _, c := range r.Contents {
		n += len(c.Errors)
	}
	return n
}

// WarningCount counts the warnings of the manifest and of the checked
// files.
func (r *Report) WarningCount() int {
	n := len(r.ManifestWarnings)
	for _, c := range r.Contents {
		n += len(c.Warnings)
	}
	return n
}

// finish fills the flat error and warning lists (protocol and
// marketplace checks) and the verdict.
func (r *Report) finish() {
	flat := func(fs []Finding) []string {
		out := []string{}
		for _, f := range fs {
			if f.Path == "" {
				out = append(out, f.Message)
			} else {
				out = append(out, f.Path+": "+f.Message)
			}
		}
		return out
	}
	r.Errors, r.Warnings = flat(r.ManifestErrors), flat(r.ManifestWarnings)
	for _, c := range r.Contents {
		rel := c.File
		if x, err := filepath.Rel(r.Path, c.File); err == nil {
			rel = filepath.ToSlash(x)
		}
		for _, e := range flat(c.Errors) {
			r.Errors = append(r.Errors, rel+": "+e)
		}
		for _, w := range flat(c.Warnings) {
			r.Warnings = append(r.Warnings, rel+": "+w)
		}
	}
	r.Valid = r.errorCount() == 0
}

// marketplaceOnlyKeys are fields of a marketplace entry that Claude
// Code names when plugin.json has them.
var marketplaceOnlyKeys = map[string]bool{"category": true, "tags": true, "strict": true, "source": true, "id": true}

// manifestKeys returns the manifest's top-level members and their
// names in the file's order.
func manifestKeys(raw []byte) (map[string]json.RawMessage, []string) {
	keys := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &keys) != nil {
		return keys, nil
	}
	var order []string
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return keys, nil
	}
	for dec.More() {
		tok, err := dec.Token()
		name, ok := tok.(string)
		if err != nil || !ok {
			break
		}
		order = append(order, name)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			break
		}
	}
	return keys, order
}
