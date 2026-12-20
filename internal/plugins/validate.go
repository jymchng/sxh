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
	"hosts": true, "author": true, "homepage": true, "repository": true, "license": true, "keywords": true,
	"monitors": true, "experimental": true, "$schema": true, "dependencies": true,
	// Known to Claude Code's validator (2.1.353), which names no
	// unknown field for them.
	"workflows": true, "lspServers": true, "icon": true, "privacyPolicyUrl": true,
	"displayName": true, "channels": true, "settings": true,
	// Read by mods (validate_modules.go).
	"types": true, "engines": true, "userConfig": true, "network": true,
}

// Validate inspects a plugin directory without enabling anything and
// reports every component, executable and referenced network host.
func Validate(dir string) Report {
	r := Report{Path: dir, Components: []Component{}, Counts: map[string]int{}, Executables: []string{},
		Hosts: []HostRef{}, UndeclaredHosts: []string{}, Errors: []string{}, Warnings: []string{}, Notes: []string{}, Remarks: []string{}}
	for _, k := range Kinds {
		r.Counts[k] = 0
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		r.Errors = append(r.Errors, fmt.Sprintf("%s is not a directory", dir))
		return r
	}
	p, err := Load(dir, ScopeUser)
	if err != nil {
		r.Errors = append(r.Errors, err.Error())
		return r
	}
	r.Name, r.Version, r.Description, r.Digest = p.Name, p.Version, p.Description, p.Digest
	r.Components = append(r.Components, p.Components()...)
	r.Counts = p.Counts()
	raw, _ := os.ReadFile(p.ManifestPath)
	keys, order := manifestKeys(raw)
	// The listed paths, as Claude Code 2.1.353 reports them: a path
	// that is missing is an error, and a listed file whose extension
	// the loader never reads is a warning.
	entryErrors, entryWarnings, missing := checkListedPaths(p.Dir, keys)
	for _, prob := range p.Problems {
		if !missing[prob] {
			r.Errors = append(r.Errors, prob)
		}
	}
	r.Errors = append(r.Errors, entryErrors...)
	for _, d := range p.Manifest.Dependencies {
		if err := d.Check(); err != nil {
			r.Errors = append(r.Errors, err.Error())
		}
		if d.Name == p.Name && d.Marketplace == "" {
			r.Errors = append(r.Errors, fmt.Sprintf("dependency %q names the plugin itself", d.Name))
		}
	}

	r.Warnings = append(r.Warnings, entryWarnings...)
	for _, k := range order {
		switch {
		case marketplaceOnlyKeys[k]:
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s: Field '%s' belongs in the marketplace entry (marketplace.json), not plugin.json. It's harmless here but unused — Claude Code ignores it at load time.", k, k))
		case !knownManifestKeys[k]:
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s: Unknown field '%s'. Claude Code ignores it at load time.", k, k))
		}
	}
	// Claude Code's warnings for the experimental components.
	for _, k := range []string{"monitors", "themes"} {
		if _, top := keys[k]; top {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s: '%s' is an experimental component; declare it under 'experimental.%s' instead of at the top level. Top-level still loads for now but will be removed in a future release.", k, k, k))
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
			r.Warnings = append(r.Warnings, fmt.Sprintf("experimental.%s: Unknown field '%s'. Claude Code ignores it at load time.", k, k))
		}
	}
	if p.Version == "" {
		r.Warnings = append(r.Warnings, `version: No version specified. Consider adding a version following semver (e.g., "1.0.0")`)
	}
	if p.Description == "" {
		r.Warnings = append(r.Warnings, "description: No description provided. Adding a description helps users understand what your plugin does")
	}
	if _, has := keys["author"]; !has {
		r.Warnings = append(r.Warnings, "author: No author information provided. Consider adding author details for plugin attribution")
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
		r.Errors = append(r.Errors, walkErr.Error())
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
	for _, h := range names {
		where := make([]string, 0, len(hosts[h]))
		for w := range hosts[h] {
			where = append(where, w)
		}
		sort.Strings(where)
		ref := HostRef{Host: h, Declared: hostDeclared(h, p.Manifest.Hosts), Where: where}
		r.Hosts = append(r.Hosts, ref)
		if !ref.Declared {
			r.UndeclaredHosts = append(r.UndeclaredHosts, h)
		}
	}
	if len(r.UndeclaredHosts) > 0 {
		r.Remarks = append(r.Remarks, fmt.Sprintf("%d network host(s) are referenced but not declared in \"hosts\": %s",
			len(r.UndeclaredHosts), strings.Join(r.UndeclaredHosts, ", ")))
	}
	sort.Strings(r.Bin)
	if len(r.Components) == 0 && !hasHooksModule(p) && len(r.Bin) == 0 {
		r.Remarks = append(r.Remarks, "plugin provides no components")
	}
	if len(r.Bin) > 0 {
		r.Notes = append(r.Notes, BinNote)
	}
	if len(r.Executables) > 0 && warnExecs {
		r.Remarks = append(r.Remarks, "hooks, MCP servers and bundled executables run with your user's rights")
	}
	if r.Module = ValidateModule(p); r.Module != nil {
		r.Errors = append(r.Errors, r.Module.Errors...)
	}
	r.Directory = directoryChecks(p, keys)
	r.Valid = len(r.Errors) == 0
	return r
}

// marketplaceOnlyKeys are fields of a marketplace entry that Claude
// Code names when plugin.json has them.
var marketplaceOnlyKeys = map[string]bool{"category": true, "tags": true, "strict": true, "source": true}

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

// listedFileExt are the manifest path lists whose listed files load
// only with one extension, in lowercase (Claude Code 2.1.353).
var listedFileExt = []struct{ field, ext string }{{"commands", ".md"}, {"outputStyles", ".md"}, {"workflows", ".js"}}

// checkListedPaths reads the path lists of commands, outputStyles and
// workflows. It returns Claude Code's errors for paths that are
// missing, its warnings for listed files that never load, and the
// loader's own wording of the missing paths (Plugin.Problems), which
// the errors replace.
func checkListedPaths(dir string, keys map[string]json.RawMessage) (errs, warnings []string, replaced map[string]bool) {
	replaced = map[string]bool{}
	for _, f := range listedFileExt {
		raw, ok := keys[f.field]
		if !ok {
			continue
		}
		var one string
		var many []string
		single := json.Unmarshal(raw, &one) == nil
		if single {
			many = []string{one}
		} else if json.Unmarshal(raw, &many) != nil {
			continue
		}
		for i, rel := range many {
			label := fmt.Sprintf("%s[%d]", f.field, i)
			if single {
				label = f.field
			}
			abs, err := confine(dir, rel)
			if err != nil {
				continue // the loader names it
			}
			st, err := os.Stat(abs)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: Path not found: %s. The runtime loader will report this as a load failure.", label, rel))
				replaced[fmt.Sprintf("%s: %s does not exist", f.field, rel)] = true
				continue
			}
			if !st.IsDir() && !strings.HasSuffix(rel, f.ext) {
				warnings = append(warnings, fmt.Sprintf("%s: Entry is ignored; a file listed in %s must end in lowercase %s: %s", label, f.field, f.ext, rel))
			}
		}
	}
	return errs, warnings, replaced
}
