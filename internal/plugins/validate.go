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
	// Read by mods (validate_modules.go).
	"types": true, "engines": true, "userConfig": true, "network": true,
}

// Validate inspects a plugin directory without enabling anything and
// reports every component, executable and referenced network host.
func Validate(dir string) Report {
	r := Report{Path: dir, Components: []Component{}, Counts: map[string]int{}, Executables: []string{},
		Hosts: []HostRef{}, UndeclaredHosts: []string{}, Errors: []string{}, Warnings: []string{}, Notes: []string{}}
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
	r.Errors = append(r.Errors, p.Problems...)
	for _, d := range p.Manifest.Dependencies {
		if err := d.Check(); err != nil {
			r.Errors = append(r.Errors, err.Error())
		}
		if d.Name == p.Name && d.Marketplace == "" {
			r.Errors = append(r.Errors, fmt.Sprintf("dependency %q names the plugin itself", d.Name))
		}
	}

	if p.Version == "" {
		r.Warnings = append(r.Warnings, "manifest has no version")
	}
	if p.Description == "" {
		r.Warnings = append(r.Warnings, "manifest has no description")
	}
	if base := filepath.Base(p.Dir); base != p.Name {
		r.Warnings = append(r.Warnings, fmt.Sprintf("directory name %q differs from the plugin name %q; it must match to be loaded from a plugins directory", base, p.Name))
	}
	if raw, err := os.ReadFile(p.ManifestPath); err == nil {
		var keys map[string]json.RawMessage
		if json.Unmarshal(raw, &keys) == nil {
			var unknown []string
			for k := range keys {
				if !knownManifestKeys[k] {
					unknown = append(unknown, k)
				}
			}
			sort.Strings(unknown)
			for _, k := range unknown {
				r.Warnings = append(r.Warnings, fmt.Sprintf("manifest key %q is not supported and is ignored", k))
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
		}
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
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d network host(s) are referenced but not declared in \"hosts\": %s",
			len(r.UndeclaredHosts), strings.Join(r.UndeclaredHosts, ", ")))
	}
	sort.Strings(r.Bin)
	if len(r.Components) == 0 && !hasHooksModule(p) && len(r.Bin) == 0 {
		r.Warnings = append(r.Warnings, "plugin provides no components")
	}
	if len(r.Bin) > 0 {
		r.Notes = append(r.Notes, BinNote)
	}
	if len(r.Executables) > 0 && warnExecs {
		r.Warnings = append(r.Warnings, "hooks, MCP servers and bundled executables run with your user's rights")
	}
	if r.Module = ValidateModule(p); r.Module != nil {
		r.Errors = append(r.Errors, r.Module.Errors...)
	}
	r.Valid = len(r.Errors) == 0
	return r
}
