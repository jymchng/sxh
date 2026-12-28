package plugins

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// More of the plugin directory's checks, as Claude Code 2.1.353 words
// them (captures/cc-2.1.353/plugin-validate-more): files it could
// not read, names, listing links, system files, the privacy policy, a
// folder with no plugin.json, and the rules that could not be decided.

const (
	hooksFileCap = 1048576

	privacyUndecided = "No remote service was seen in what these checks could read, and plugin.json sets no privacy policy URL that they accept, so the directory's privacy warning (PRIVACY_URL_MISSING) cannot be ruled out until the file named above can be read in full. Fix that first, or set `privacyPolicyUrl` in plugin.json if the plugin connects to a remote service."
	systemFilesNote  = "System files: this command reads the folder on disk. A plugin submitted from a git repository holds only what is committed there. For each file a finding names, run `git ls-files <file>`. If it prints nothing, the file is not committed and so is not submitted with the plugin; add its name to .gitignore. If it prints the file, remove it as the finding says. In CI, run --profile directory --strict on a fresh checkout; --strict also fails on the directory's other warnings."
	notKebabTail     = `Claude Code accepts it, but the Claude.ai marketplace sync requires kebab-case (lowercase letters, digits, and hyphens only, e.g., "my-plugin").`
)

var kebabName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func isASCII(s string) bool {
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			return false
		}
	}
	return true
}

func nonASCIIFinding(name, file, field string) DirectoryFinding {
	return DirectoryFinding{Code: "IDENTIFIER_NON_ASCII", Severity: "error", Blocking: true, File: file, Field: field,
		Message: fmt.Sprintf("Plugin name %q contains non-ASCII characters; directory names must be printable ASCII.", name)}
}

// regularFile reports whether path is a regular file no larger than
// limit (0 = any size) that can be opened; missing is true when there is
// nothing at path.
func regularFile(path string, limit int64) (regular, missing bool) {
	st, err := os.Lstat(path)
	if err != nil {
		return false, true
	}
	if !st.Mode().IsRegular() || limit > 0 && st.Size() > limit {
		return false, false
	}
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	_ = f.Close()
	return true, false
}

// directoryEarly are the findings that come before the README's: files
// the checks could not read, a path that climbs out, a name that is not
// ASCII.
func directoryEarly(p *Plugin, keys map[string]json.RawMessage, manifestRel string) []DirectoryFinding {
	var out []DirectoryFinding
	if regular, missing := regularFile(filepath.Join(p.Dir, "hooks", "hooks.json"), hooksFileCap); !regular && !missing {
		out = append(out, DirectoryFinding{Code: "HOOKS_FILE_UNREAD", Severity: "error", Blocking: true, File: "hooks/hooks.json", Field: "hooks",
			Message: "hooks.json is not a regular file (a symlink, a FIFO, a directory) — hooks are read without following symlinks and are capped at 1048576 bytes. The plugin loader has neither limit and would run these hooks unscreened, so the directory refuses them.",
			Fix:     "Ship hooks/hooks.json as a regular file under the size cap."})
	}
	if regular, missing := regularFile(filepath.Join(p.Dir, ".mcp.json"), 0); !regular && !missing {
		out = append(out, DirectoryFinding{Code: "MCP_FILE_UNREAD", Severity: "error", Blocking: true, File: ".mcp.json", Field: "file",
			Message: "MCP config is a symlink, goes through one, or is not a regular file and was not read. The loader reads it anyway, so none of its servers were checked.",
			Fix:     "Ship the config as a regular file inside the plugin."})
	}
	for _, key := range []string{"hooks", "mcpServers", "icon"} {
		for i, entry := range listedStrings(keys[key]) {
			if slicesContains(strings.Split(filepath.ToSlash(entry), "/"), "..") {
				field := fmt.Sprintf("%s[%d]", key, i)
				if key == "icon" {
					field = key
				}
				out = append(out, DirectoryFinding{Code: "PATH_TRAVERSAL", Title: "Path climbs out of the plugin", Severity: "error", Blocking: true,
					File: manifestRel, Field: field,
					Message: fmt.Sprintf(`Path contains ".." which could be a path traversal attempt: %s`, entry),
					Fix:     "Reference the file by its plain plugin-relative path (./servers.json)."})
			}
		}
	}
	if !isASCII(p.Name) {
		out = append(out, nonASCIIFinding(p.Name, manifestRel, "name"))
	}
	return out
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// listedStrings are the paths a manifest member lists: a string, or the
// strings of a list.
func listedStrings(raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []any
	var out []string
	if json.Unmarshal(raw, &many) == nil {
		for _, v := range many {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// systemFiles lists the macOS and Windows system files under dir.
func systemFiles(dir string) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		switch d.Name() {
		case ".DS_Store", "Thumbs.db", "desktop.ini":
			out = append(out, rel)
		default:
			if strings.HasPrefix(rel, "__MACOSX/") || strings.Contains(rel, "/__MACOSX/") {
				out = append(out, rel)
			}
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// remoteService reports whether the plugin connects to a remote MCP
// server or has an HTTP hook.
func remoteService(p *Plugin) bool {
	for _, s := range p.MCPServers {
		if s.IsHTTP() {
			return true
		}
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type string `json:"type"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if b, err := os.ReadFile(filepath.Join(p.Dir, "hooks", "hooks.json")); err == nil && json.Unmarshal(b, &file) == nil {
		for _, matchers := range file.Hooks {
			for _, m := range matchers {
				for _, h := range m.Hooks {
					if h.Type == "http" {
						return true
					}
				}
			}
		}
	}
	return false
}

// directoryLate adds the findings that come after the icon's, and the
// rules that could not be decided because a file could not be used.
func directoryLate(d *DirectoryReport, p *Plugin, keys map[string]json.RawMessage, manifestRel string) {
	for _, field := range []string{"homepage", "repository"} {
		var v string
		if json.Unmarshal(keys[field], &v) == nil && v != "" && !strings.HasPrefix(v, "https://") {
			d.Findings = append(d.Findings, DirectoryFinding{Code: "LISTING_URL_SCHEME", Title: "Listing link or icon path not accepted", Severity: "warning",
				File: manifestRel, Field: field,
				Message: fmt.Sprintf("%s %q is not https://; it was dropped from the listing preview.", field, v), Fix: "Use an https:// URL."})
		}
	}
	var bugs string
	if json.Unmarshal(keys["bugs"], &bugs) == nil && bugs != "" && !strings.HasPrefix(bugs, "https://") && !strings.HasPrefix(bugs, "mailto:") {
		d.Findings = append(d.Findings, DirectoryFinding{Code: "LISTING_URL_SCHEME", Title: "Listing link or icon path not accepted", Severity: "warning",
			File: manifestRel, Field: "bugs",
			Message: fmt.Sprintf("bugs %q is not https:// or mailto:; it was dropped from the listing preview.", bugs), Fix: "Use an https:// or mailto: URL."})
	}
	system := systemFiles(p.Dir)
	for _, rel := range system {
		d.Findings = append(d.Findings, DirectoryFinding{Code: "ARCHIVE_OS_METADATA_FILE", Title: "macOS or Windows system file in the plugin", Severity: "warning", File: rel,
			Message: "This is a macOS or Windows system file (.DS_Store, Thumbs.db, desktop.ini, or anything under __MACOSX), not part of your plugin. The directory cannot scan or list a plugin that contains one. Remove it from the repository (git rm --cached the file, commit and push, and add the name to .gitignore), then validate again."})
	}

	// A hooks or MCP file that these checks cannot use leaves its rule,
	// and the privacy rule, undecided.
	undecided := func(code, note string) {
		d.Undecided = append(d.Undecided, code)
		d.Notes = append(d.Notes, note)
		d.Incomplete = true
	}
	for _, c := range contentChecks(p.Dir) {
		rel, _ := filepath.Rel(p.Dir, c.File)
		rel = filepath.ToSlash(rel)
		for _, e := range c.Errors {
			refused := " The directory refuses a plugin with such a file "
			switch {
			case c.Type == "hooks" && e.Path == "json":
				undecided("HOOKS_JSON_INVALID", rel+" is not valid JSON."+refused+"(HOOKS_JSON_INVALID). Fix the JSON.")
			case c.Type == "hooks" && e.Path == "root":
				undecided("HOOKS_MISSING_WRAPPER", rel+` is read as a hooks file and has no "hooks" key.`+refused+`(HOOKS_MISSING_WRAPPER). If it is meant to hold hooks, put the hook events under a "hooks" key, or write {"hooks": {}} if there are none.`)
			case c.Type == "hooks" && e.Path == "modules" && strings.HasPrefix(e.Message, "Invalid input"):
				undecided("HOOKS_SCHEMA_INVALID", rel+` has a "modules" that is not a list of at most one string.`+refused+`(HOOKS_SCHEMA_INVALID). Write "modules" as a list that holds the path of one hooks module, or remove it.`)
			case c.Type == "mcp" && e.Path == "json":
				undecided("MCPJSON_UNPARSEABLE", rel+" is not valid JSON."+refused+"(MCPJSON_UNPARSEABLE). Fix the JSON.")
			}
		}
		for _, w := range c.Warnings {
			if c.Type == "hooks" && strings.Contains(w.Message, "must be an array of matchers") {
				event := strings.TrimPrefix(strings.SplitN(w.Message, ":", 2)[0], "hooks.")
				undecided("HOOKS_SCHEMA_INVALID", rel+" has a hook event ("+event+") whose value is not a list. The directory refuses a plugin with such a file (HOOKS_SCHEMA_INVALID). Give that event a list of matchers.")
			}
		}
	}
	_, hasPrivacy := keys["privacyPolicyUrl"]
	switch {
	case hasPrivacy:
	case remoteService(p):
		d.Findings = append(d.Findings, DirectoryFinding{Code: "PRIVACY_URL_MISSING", Title: "No privacy policy URL", Severity: "warning", File: manifestRel, Field: "privacyPolicyUrl",
			Message: "This plugin connects to a remote MCP server or HTTP hook but declares no privacy policy URL (plugin.json `privacyPolicyUrl`, or a 'Privacy' link in README).",
			Fix:     "Set `privacyPolicyUrl` in plugin.json."})
	case d.Incomplete:
		d.Undecided = append(d.Undecided, "PRIVACY_URL_MISSING")
		d.Notes = append(d.Notes, privacyUndecided)
	}
	if len(system) > 0 {
		d.Notes = append(d.Notes, systemFilesNote)
	}
	if mod, _ := HooksModule(p); mod != "" {
		d.Notes = append(d.Notes, hooksModuleNote)
	}
}

// hooksModuleNote is the note on a plugin whose hooks.json names a
// hooks module (Claude Code 2.1.358, live, capture
// cc-2.1.358/extensions-runtime, case md1).
const hooksModuleNote = "hooks/hooks.json names a hooks module (a code file listed under `modules`). The plugin directory has rules of its own for such code, and these checks apply none of them, so passing here does not mean the directory accepts the plugin. The developer portal's own validation applies those rules."

// directoryNoManifest are the checks of a folder that has no
// plugin.json: the folder's name stands in for the plugin's.
func directoryNoManifest(dir string) *DirectoryReport {
	name := filepath.Base(dir)
	p := &Plugin{Name: name, Dir: dir, ManifestPath: filepath.Join(dir, ".claude-plugin", ManifestName)}
	rest := directoryChecks(p, map[string]json.RawMessage{})
	d := &DirectoryReport{Findings: []DirectoryFinding{{
		Code: "MANIFEST_NOT_FOUND", Title: "No plugin.json", Severity: "error", Blocking: true, File: ".claude-plugin/plugin.json", Field: "file",
		Message: "No .claude-plugin/plugin.json. The directory lists only plugins that have one.",
		Fix:     `Add .claude-plugin/plugin.json with at least {"name": "…"}. If the plugin is listed already, use the name of its folder or repository.`,
	}}, Undecided: rest.Undecided, Incomplete: rest.Incomplete, Notes: []string{}}
	root := repositoryRoot(dir)
	named := root != "" && root != dir // below a repository root: the folder's name is the plugin's
	var kebab *DirectoryFinding
	if named {
		switch {
		case strings.ContainsAny(name, " \t"):
			d.Findings = append(d.Findings, DirectoryFinding{Code: "MANIFEST_NAME_FORMAT", Severity: "error", Blocking: true,
				Message: fmt.Sprintf(`There is no plugin.json, so %q (the folder or repository name) stands in for the plugin name, and it is not a valid one: Plugin name cannot contain spaces. Use kebab-case (e.g., "my-plugin")`, name),
				Fix:     `Add .claude-plugin/plugin.json with a valid "name", or rename the folder.`})
		case !kebabName.MatchString(name):
			kebab = &DirectoryFinding{Code: "MANIFEST_NAME_NOT_KEBAB", Severity: "warning",
				Message: fmt.Sprintf("There is no plugin.json, so %q stands in for the plugin name, and it is not kebab-case. ", name) + notKebabTail,
				Fix:     `Add .claude-plugin/plugin.json with a kebab-case "name", or rename the folder.`}
		}
	}
	for _, f := range rest.Findings {
		if f.Code == "IDENTIFIER_NON_ASCII" {
			if named {
				d.Findings = append(d.Findings, nonASCIIFinding(name, "", ""))
			}
			continue
		}
		if f.Code == "ICON_MISSING" && kebab != nil {
			d.Findings = append(d.Findings, *kebab)
			kebab = nil
		}
		d.Findings = append(d.Findings, f)
	}
	if kebab != nil {
		d.Findings = append(d.Findings, *kebab)
	}
	const rules = "The directory's rules for that name (MANIFEST_NAME_FORMAT, MANIFEST_NAME_NOT_KEBAB and IDENTIFIER_NON_ASCII) were not checked."
	switch {
	case root == "":
		// The name rules are undecided, so --profile directory fails.
		d.Incomplete = true
		d.Notes = append(d.Notes, fmt.Sprintf("No repository root was found for this folder (the search looks for a .git folder or file in it and in up to 32 parents, and stops at a .git of any other kind), so the name the directory would use for it is not known. %s Submitted as a sub-folder under its present name, %q, none of them would apply.", rules, name))
	case root == dir:
		d.Incomplete = true
		d.Notes = append(d.Notes, "This folder holds a .git entry, so it is its own repository root, and the directory uses the repository's name for it, which this command cannot know. "+rules+" Check that the repository's name is lowercase letters, digits and single hyphens.")
	default:
		note := fmt.Sprintf("The repository root was taken to be %s, the nearest parent folder with a .git folder or file. Because this folder is below a repository root, the directory uses the last part of its path, %q, as its name. To change the name, rename the folder or add .claude-plugin/plugin.json with a \"name\".", root, name)
		missing := false
		for _, f := range d.Findings {
			missing = missing || f.Code == "README_MISSING" || f.Code == "LICENSE_MISSING"
		}
		if missing {
			note += " No README or license file that counts (a regular file with one of the file names the plugin directory accepts) was found there either."
		}
		d.Notes = append(d.Notes, note+" For a plugin submitted from a git repository, the repository root is the top folder of that repository, with only what is committed there, so check that the folder named above is that top folder.")
	}
	d.Notes = append(d.Notes, rest.Notes...)
	return d
}
