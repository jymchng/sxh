package trust

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
	SettingsFiles         []string `json:"settings_files"`
	// Unreadable: a settings file exists but cannot be read, so the
	// prompt cannot say what trusting would apply (Claude Code refuses
	// the move: "its settings can't be checked from here").
	Unreadable bool `json:"unreadable,omitempty"`
}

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
func Disclose(dir string) Disclosures {
	d := Disclosures{
		AllowRules: Grants{Items: []string{}, Sources: []string{}}, AdditionalDirectories: Grants{Items: []string{}, Sources: []string{}},
		HookSources: []string{}, HelperSources: []string{}, SettingsFiles: []string{},
	}
	root, err := Canonical(dir)
	if err != nil {
		return d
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
				Hooks map[string]json.RawMessage `json:"hooks"`
			}
			if json.Unmarshal(raw, &s) != nil {
				continue
			}
			grant(&d.AllowRules, seenRule, rel, s.Permissions.Allow)
			grant(&d.AdditionalDirectories, seenDir, rel, s.Permissions.AdditionalDirectories)
			if len(s.Hooks) > 0 {
				d.HookSources = append(d.HookSources, rel)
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

// RepoRoot is the git repository root that contains dir ("" when dir is
// not inside one). A worktree's .git file counts as a root.
func RepoRoot(dir string) string {
	root, err := Canonical(dir)
	if err != nil {
		return ""
	}
	for d := root; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}
