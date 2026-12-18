package trust

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// Disclosures are what Claude Code 2.1.337's directory trust prompt
// (/cd, /add-dir) warns about before the user trusts a directory (its
// KIr): the permission rules and additional directories the project's
// settings pre-approve, the settings files that configure hooks or run
// helper commands, and the settings files trusting loads. Sources are
// relative to the directory (".sxh/settings.json").
type Disclosures struct {
	AllowRules            Grants   `json:"allow_rules"`
	AdditionalDirectories Grants   `json:"additional_directories"`
	HookSources           []string `json:"hook_sources"`
	HelperSources         []string `json:"command_helper_sources"`
	// EnvSources: settings files that set environment variables ("env").
	EnvSources    []string `json:"env_sources"`
	SettingsFiles []string `json:"settings_files"`
	// Unreadable: a settings file exists but cannot be read, so the
	// prompt cannot say what trusting would apply (Claude Code refuses
	// the move: "its settings can't be checked from here").
	Unreadable bool `json:"unreadable,omitempty"`
	// Adds lists, in Claude Code 2.1.351's order, what else the folder
	// brings once trusted (its "⚠ This folder adds skills or plugins,
	// adds agents, configures plugins, pre-approves MCP servers, and
	// changes where memory is saved"): AddsSkills, AddsAgents,
	// AddsPlugins, AddsMCPServers, AddsMemory.
	Adds []string `json:"adds"`
}

// The kinds of Disclosures.Adds.
const (
	// AddsSkills: a skills or commands folder (.sxh or .claude) in the
	// folder or above it, up to its git root, the home folder excluded.
	AddsSkills = "skills"
	// AddsAgents: an agents folder there.
	AddsAgents = "agents"
	// AddsPlugins: project settings that set enabledPlugins or
	// extraKnownMarketplaces.
	AddsPlugins = "plugins"
	// AddsMCPServers: project settings that set enableAllProjectMcpServers
	// or enabledMcpjsonServers.
	AddsMCPServers = "mcp_servers"
	// AddsMemory: project settings that set autoMemoryDirectory.
	AddsMemory = "memory"
)

// Grants are allow rules or directories, with the raw count (before
// duplicates were removed) and the files declaring them.
type Grants struct {
	Count   int      `json:"count"`
	Items   []string `json:"items"`
	Sources []string `json:"sources"`
}

// helperKeys are the settings keys that run a command on the session's
// behalf (auth and header helpers).
var helperKeys = []string{"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "gcpAuthRefresh", "otelHeadersHelper"}

// Disclose reads the project settings of dir (read-only, nothing runs).
func Disclose(dir string) (d Disclosures) {
	d = Disclosures{
		AllowRules: Grants{Items: []string{}, Sources: []string{}}, AdditionalDirectories: Grants{Items: []string{}, Sources: []string{}},
		HookSources: []string{}, HelperSources: []string{}, EnvSources: []string{}, SettingsFiles: []string{}, Adds: []string{},
	}
	root, err := Canonical(dir)
	if err != nil {
		return d
	}
	if isHome(root) {
		// The home folder's .sxh and .claude hold the user's own
		// settings, not a project's: Claude Code lists nothing there.
		return d
	}
	adds := map[string]bool{}
	defer func() { d.Adds = addsInOrder(adds) }()
	// Claude Code 2.1.351 (live, captures/cc-2.1.351/screens): a skills
	// or commands folder, even empty, in the folder or one above it up
	// to the git root (not the home folder's); the same for agents.
	for _, kind := range []string{"skills", "commands", "agents"} {
		for _, pd := range extensions.ProjectKindDirs(root, kind, false) {
			if fi, err := os.Stat(pd.Dir); err == nil && fi.IsDir() {
				if kind == "agents" {
					adds[AddsAgents] = true
				} else {
					adds[AddsSkills] = true
				}
				break
			}
		}
	}
	seenRule, seenDir := map[string]bool{}, map[string]bool{}
	grant := func(g *Grants, seen map[string]bool, src string, items []string) {
		if len(items) == 0 {
			return
		}
		g.Count += len(items)
		g.Sources = append(g.Sources, src)
		for _, it := range items {
			if !seen[it] {
				seen[it] = true
				g.Items = append(g.Items, it)
			}
		}
	}
	for _, cd := range configDirs {
		for _, name := range []string{"settings.json", "settings.local.json"} {
			rel := filepath.Join(cd, name)
			raw, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					d.Unreadable = true
				}
				continue
			}
			d.SettingsFiles = append(d.SettingsFiles, rel)
			var s struct {
				Permissions struct {
					Allow                 []string `json:"allow"`
					AdditionalDirectories []string `json:"additionalDirectories"`
				} `json:"permissions"`
				Hooks      map[string]json.RawMessage `json:"hooks"`
				Env        map[string]json.RawMessage `json:"env"`
				StatusLine *struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"statusLine"`
			}
			if json.Unmarshal(raw, &s) != nil {
				continue
			}
			var keys map[string]json.RawMessage
			_ = json.Unmarshal(raw, &keys)
			for k, v := range keys {
				set := func(kind string, on bool) {
					if on {
						adds[kind] = true
					}
				}
				switch k {
				case "enabledPlugins", "extraKnownMarketplaces":
					var m map[string]json.RawMessage
					set(AddsPlugins, json.Unmarshal(v, &m) == nil && len(m) > 0)
				case "enabledMcpjsonServers":
					var l []json.RawMessage
					set(AddsMCPServers, json.Unmarshal(v, &l) == nil && len(l) > 0)
				case "enableAllProjectMcpServers":
					set(AddsMCPServers, strings.TrimSpace(string(v)) == "true")
				case "autoMemoryDirectory":
					// Set at all, even to "" (live 2.1.351).
					set(AddsMemory, strings.TrimSpace(string(v)) != "null")
				}
			}
			grant(&d.AllowRules, seenRule, rel, s.Permissions.Allow)
			grant(&d.AdditionalDirectories, seenDir, rel, s.Permissions.AdditionalDirectories)
			// A status line command counts as a hook (Claude Code 2.1.341:
			// "configures hooks that can run commands without asking").
			if len(s.Hooks) > 0 || (s.StatusLine != nil && strings.TrimSpace(s.StatusLine.Command) != "") {
				d.HookSources = append(d.HookSources, rel)
			}
			if len(s.Env) > 0 {
				d.EnvSources = append(d.EnvSources, rel)
			}
			var all map[string]json.RawMessage
			_ = json.Unmarshal(raw, &all)
			for _, k := range helperKeys {
				if v, ok := all[k]; ok && strings.TrimSpace(string(v)) != `""` && string(v) != "null" {
					d.HelperSources = append(d.HelperSources, rel)
					break
				}
			}
		}
		// sxh's own rule file: its allow rules pre-approve tools too.
		rel := filepath.Join(cd, "permissions.json")
		if raw, err := os.ReadFile(filepath.Join(root, rel)); err == nil {
			var f struct {
				Rules []struct {
					Tools     []string `json:"tools"`
					Effects   []string `json:"effects"`
					Resources []string `json:"resources"`
					Effect    string   `json:"effect"`
				} `json:"rules"`
			}
			if json.Unmarshal(raw, &f) == nil {
				var rules []string
				for _, r := range f.Rules {
					if r.Effect != "allow" {
						continue
					}
					what := strings.Join(append(append([]string{}, r.Tools...), r.Effects...), ", ")
					if len(r.Resources) > 0 {
						what += "(" + strings.Join(r.Resources, ", ") + ")"
					}
					rules = append(rules, what)
				}
				grant(&d.AllowRules, seenRule, rel, rules)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			d.Unreadable = true
		}
		if _, err := os.Stat(filepath.Join(root, cd, "hooks.json")); err == nil {
			d.HookSources = append(d.HookSources, filepath.Join(cd, "hooks.json"))
		}
	}
	return d
}

func addsInOrder(set map[string]bool) []string {
	out := []string{}
	for _, k := range []string{AddsSkills, AddsAgents, AddsPlugins, AddsMCPServers, AddsMemory} {
		if set[k] {
			out = append(out, k)
		}
	}
	return out
}

// RepoRoot is the git repository root that contains dir ("" when dir is
// not inside one). A worktree's .git file counts as a root.
func RepoRoot(dir string) string {
	root, err := Canonical(dir)
	if err != nil {
		return ""
	}
	for d := root; ; d = filepath.Dir(d) {
		if _, err := facts.Cached.Lstat(filepath.Join(d, ".git")); err == nil { // PERF-DMN-15
			return d
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// Repository is the git repository dir belongs to, as Claude Code
// 2.1.341's trust dialog names it ("This folder is part of the
// repository at:"): the folder of the main worktree, also for a linked
// worktree (its .git file leads to the common git directory, whose
// parent folder that is), or the common directory itself for a bare
// repository's worktree. A submodule (a .git file without a common
// directory) is its own repository. "" outside a repository.
func Repository(dir string) string {
	d := RepoRoot(dir)
	if d == "" {
		return ""
	}
	fi, err := facts.Cached.Lstat(filepath.Join(d, ".git")) // PERF-DMN-15
	if err != nil || fi.IsDir() {
		return d
	}
	b, err := facts.Cached.ReadFile(filepath.Join(d, ".git"))
	if err != nil {
		return d
	}
	line := strings.TrimSpace(string(b))
	if !strings.HasPrefix(line, "gitdir:") {
		return d
	}
	gd := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(d, gd)
	}
	c, err := facts.Cached.ReadFile(filepath.Join(gd, "commondir"))
	if err != nil {
		return d
	}
	common := strings.TrimSpace(string(c))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gd, common)
	}
	if cc, err := Canonical(filepath.Clean(common)); err == nil {
		common = cc
	}
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common
}

// HigherUp lists the folders above dir, up to the root of its git
// worktree, that hold project skills or commands (.sxh or .claude
// skills and commands folders with entries): what Claude Code 2.1.341's
// trust dialog means by "Skills and commands higher up in this
// repository". Nearest first; nil outside a repository.
func HigherUp(dir string) []string {
	canon, err := Canonical(dir)
	if err != nil {
		return nil
	}
	root := RepoRoot(canon)
	if root == "" || root == canon {
		return nil
	}
	var out []string
	for d := filepath.Dir(canon); ; d = filepath.Dir(d) {
		if holdsInvocables(d) {
			out = append(out, d)
		}
		if d == root || d == filepath.Dir(d) {
			return out
		}
	}
}

func holdsInvocables(dir string) bool {
	for _, cd := range []string{".sxh", ".claude"} {
		for _, kind := range []string{"skills", "commands"} {
			if es, err := os.ReadDir(filepath.Join(dir, cd, kind)); err == nil && len(es) > 0 {
				return true
			}
		}
	}
	return false
}

// isHome reports that root is the user's home folder.
func isHome(root string) bool {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return false
	}
	if c, err := Canonical(h); err == nil {
		h = c
	}
	return h == root
}
