package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// PolicyFileName is the managed plugin policy file. It lives next to the
// managed settings file (/etc/sxh on Linux), a directory only an
// administrator can write.
//
// It mirrors Claude Code's managed-settings pair strictKnownMarketplaces
// and blockedMarketplaces. Claude Code restricts where plugins may come
// from (marketplaces); sxh plugins are local directories without a
// marketplace, so the lists name plugins:
//
//	{
//	  "strictKnownPlugins": ["toolkit", "deploy@3f2a…"],
//	  "blockedPlugins": ["leaky"]
//	}
//
// strictKnownPlugins is the allow-list: when the key is present only the
// listed plugins may be enabled or loaded (an empty list locks plugins
// down; an absent key restricts nothing). An entry is a plugin name, or
// "name@digest" to pin the reviewed content. blockedPlugins always wins.
const PolicyFileName = "managed-plugins.json"

// PolicyEntry is one allow-list entry.
type PolicyEntry struct {
	Name string
	// Digest, when set, pins the plugin content.
	Digest string
}

func (e PolicyEntry) String() string {
	if e.Digest != "" {
		return e.Name + "@" + e.Digest
	}
	return e.Name
}

// Policy is the managed plugin policy. The zero value restricts nothing.
type Policy struct {
	// Source is the policy file ("" when there is none).
	Source string
	// Strict is true when an allow-list is in force.
	Strict  bool
	Allowed []PolicyEntry
	Blocked []string
	// Err describes a policy file that could not be used. Such a policy
	// fails closed: no plugin is allowed until the file is fixed.
	Err string
}

// Active reports whether the policy restricts anything.
func (p Policy) Active() bool { return p.Strict || len(p.Blocked) > 0 || p.Err != "" }

// AllowedNames lists the allow-list entries as text.
func (p Policy) AllowedNames() []string {
	out := make([]string, 0, len(p.Allowed))
	for _, e := range p.Allowed {
		out = append(out, e.String())
	}
	return out
}

// LoadPolicy reads the managed plugin policy. A missing file (or an
// empty path) is no policy. A file that exists but cannot be read or
// parsed yields a policy that allows nothing.
func LoadPolicy(path string) Policy {
	if path == "" {
		return Policy{}
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Policy{}
	}
	p := Policy{Source: path}
	if err != nil {
		p.Strict, p.Err = true, err.Error()
		return p
	}
	var doc struct {
		Strict  *[]string `json:"strictKnownPlugins"`
		Blocked []string  `json:"blockedPlugins"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		p.Strict, p.Err = true, "invalid JSON: "+err.Error()
		return p
	}
	fail := func(format string, a ...any) Policy {
		return Policy{Source: path, Strict: true, Err: fmt.Sprintf(format, a...)}
	}
	if doc.Strict != nil {
		p.Strict = true
		for _, s := range *doc.Strict {
			name, digest, _ := strings.Cut(strings.TrimSpace(s), "@")
			if !ValidName(name) {
				return fail("strictKnownPlugins: invalid plugin name %q", s)
			}
			p.Allowed = append(p.Allowed, PolicyEntry{Name: name, Digest: digest})
		}
	}
	for _, s := range doc.Blocked {
		s = strings.TrimSpace(s)
		if !ValidName(s) {
			return fail("blockedPlugins: invalid plugin name %q", s)
		}
		p.Blocked = append(p.Blocked, s)
	}
	sort.Slice(p.Allowed, func(i, j int) bool { return p.Allowed[i].String() < p.Allowed[j].String() })
	sort.Strings(p.Blocked)
	return p
}

// Check reports whether the policy lets a plugin with this name and
// content digest be enabled and loaded. reason explains a refusal and
// names the policy file.
func (p Policy) Check(name, digest string) (ok bool, reason string) {
	if !p.Active() {
		return true, ""
	}
	if p.Err != "" {
		return false, fmt.Sprintf("the managed plugin policy %s cannot be read (%s), so no plugin is allowed", p.Source, p.Err)
	}
	for _, b := range p.Blocked {
		if b == name {
			return false, fmt.Sprintf("plugin %s is blocked by the managed plugin policy (blockedPlugins in %s)", name, p.Source)
		}
	}
	if !p.Strict {
		return true, ""
	}
	pinned := false
	for _, e := range p.Allowed {
		if e.Name != name {
			continue
		}
		if e.Digest == "" || e.Digest == digest {
			return true, ""
		}
		pinned = true
	}
	if pinned {
		return false, fmt.Sprintf("plugin %s is on the managed allow-list with a different content digest (strictKnownPlugins in %s; this content is %s)", name, p.Source, digest)
	}
	return false, fmt.Sprintf("plugin %s is not on the managed allow-list (strictKnownPlugins in %s)", name, p.Source)
}
