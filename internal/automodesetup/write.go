package automodesetup

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// Defaults is the literal entry that stands for the shipped rules in an
// autoMode list.
const Defaults = "$defaults"

const (
	maxEntries      = 200
	maxEntryLen     = 10000
	envWarnEntries  = 200
	envWarnBytes    = 50000
	ruleListsJSON   = 3
	settingsMaxSize = 8 << 20 // past this the settings file stops loading
)

// ruleLists are the autoMode rule sections, in the order they are
// written.
var ruleLists = [ruleListsJSON]string{"allow", "soft_deny", "hard_deny"}

// AutoMode is the autoMode block a proposal writes.
type AutoMode struct {
	Environment []string `json:"environment"`
	Allow       []string `json:"allow,omitempty"`
	SoftDeny    []string `json:"soft_deny,omitempty"`
	HardDeny    []string `json:"hard_deny,omitempty"`
}

func (a *AutoMode) list(name string) []string {
	switch name {
	case "allow":
		return a.Allow
	case "soft_deny":
		return a.SoftDeny
	case "hard_deny":
		return a.HardDeny
	}
	return a.Environment
}

func (a *AutoMode) set(name string, v []string) {
	switch name {
	case "allow":
		a.Allow = v
	case "soft_deny":
		a.SoftDeny = v
	case "hard_deny":
		a.HardDeny = v
	default:
		a.Environment = v
	}
}

// WriteInput is one write: an accepted proposal, a removal of
// permissions.allow rules, or both.
type WriteInput struct {
	// Mode is "append" (keep the existing environment entries; the
	// default) or "replace" (start the environment section afresh).
	Mode     string    `json:"mode,omitempty"`
	AutoMode *AutoMode `json:"autoMode,omitempty"`
	// RemoveFromPermissionsAllow are rules to take out of permissions.allow.
	RemoveFromPermissionsAllow []string `json:"removeFromPermissionsAllow,omitempty"`
}

// WriteResult says what a write did.
type WriteResult struct {
	FilePath                    string   `json:"filePath"`
	AutoModeKeysWritten         []string `json:"autoModeKeysWritten"`
	EnvironmentEntriesPreserved int      `json:"environmentEntriesPreserved"`
	PermissionsAllowRemoved     []string `json:"permissionsAllowRemoved"`
	PermissionsAllowNotFound    []string `json:"permissionsAllowNotFound"`
	PermissionsAllowSkipped     bool     `json:"permissionsAllowSkipped"`
	Warnings                    []string `json:"warnings"`
}

// WriteError is a refused write; Code is Claude Code's.
type WriteError struct {
	Code    string
	Message string
}

func (e *WriteError) Error() string { return e.Message }

// stripSelectors removes variation selectors: they change nothing
// visible and would make two equal entries differ.
func stripSelectors(s string) string {
	if !strings.ContainsFunc(s, variationSelector) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if variationSelector(r) {
			return -1
		}
		return r
	}, s)
}

func variationSelector(r rune) bool {
	return r >= 0xFE00 && r <= 0xFE0F || r >= 0xE0100 && r <= 0xE01EF
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 32 && r != 9 || r >= 127 && r <= 159 || r == 0x2028 || r == 0x2029 {
			return true
		}
	}
	return false
}

func hasInvisible(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r) ||
			r == 0x2028 || r == 0x2029 || r == 0x2800 || r >= 0xFFF9 && r <= 0xFFFB || r >= 0x1D173 && r <= 0x1D17A {
			return true
		}
	}
	return false
}

// templateSlots are the placeholders of the classifier prompt; an entry
// must not carry one.
var templateSlots = []string{"user_allow_rules_to_replace", "user_soft_deny_rules_to_replace", "user_hard_deny_rules_to_replace", "user_environment_to_replace"}

func templateMarker(s string) string {
	if strings.Contains(s, "<settings_") {
		return "template_token"
	}
	for _, t := range templateSlots {
		if strings.Contains(s, "<"+t) || strings.Contains(s, "</"+t) {
			return "template_token"
		}
	}
	if strings.Contains(s, "<cc_automode") || strings.Contains(s, "</cc_automode") {
		return "region_tag"
	}
	return ""
}

// checkEntries validates one list; "" when it is fine.
func checkEntries(name string, list []string) string {
	if len(list) > maxEntries {
		return fmt.Sprintf("%s has %d entries; the maximum is %d.", name, len(list), maxEntries)
	}
	for _, raw := range list {
		s := stripSelectors(raw)
		switch {
		case strings.TrimSpace(s) == "":
			return name + " contains an empty entry."
		case jsLen(s) > maxEntryLen:
			return fmt.Sprintf("%s contains an entry of %d characters; the maximum is %d.", name, jsLen(s), maxEntryLen)
		case hasControl(s):
			return name + " contains an entry with a control character; entries must be single-line text."
		case hasInvisible(s):
			return name + " contains an entry with an invisible or bidirectional character; entries must be plainly renderable text."
		}
		switch templateMarker(s) {
		case "template_token":
			return name + ` contains an entry with a literal "<settings_" template token; entries must not contain classifier template tokens.`
		case "region_tag":
			return name + ` contains an entry with a literal "cc_automode" region tag; entries must not contain classifier region markers.`
		}
	}
	return ""
}

// jsLen is the length Claude Code counts: UTF-16 code units.
func jsLen(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// Validate checks a write before anything is read; "" when it is fine.
func Validate(in WriteInput) string {
	if in.AutoMode == nil && len(in.RemoveFromPermissionsAllow) == 0 {
		return "Nothing to save."
	}
	if a := in.AutoMode; a != nil {
		if len(a.Environment) == 0 {
			return "autoMode.environment is empty — nothing to save."
		}
		if msg := checkEntries("environment", a.Environment); msg != "" {
			return msg
		}
		for _, e := range a.Environment {
			if stripSelectors(e) == Defaults {
				return `autoMode.environment must not contain "` + Defaults + `" — skipped slots get their shipped default text written verbatim instead.`
			}
		}
		for _, name := range ruleLists {
			l := a.list(name)
			if l == nil {
				continue
			}
			if len(l) == 0 {
				return "autoMode." + name + " is empty — omit the key when nothing was accepted for it."
			}
			if msg := checkEntries(name, l); msg != "" {
				return msg
			}
			if !oneOf(Defaults, l) {
				return "autoMode." + name + ` is missing the literal entry "` + Defaults + `" — without it the array replaces the shipped rules instead of extending them.`
			}
		}
	}
	if rm := in.RemoveFromPermissionsAllow; rm != nil {
		if len(rm) > maxEntries {
			return fmt.Sprintf("removeFromPermissionsAllow has %d entries; the maximum is %d.", len(rm), maxEntries)
		}
		for i, r := range rm {
			if !offerable(r) {
				return fmt.Sprintf("removeFromPermissionsAllow[%d] is not a rule string the removal offer could have produced.", i)
			}
		}
	}
	return ""
}

func isHeader(s string) bool { return strings.HasPrefix(s, "### ") }

// mergeEnvironment adds the new environment entries to the existing
// ones: an entry goes to the end of the section ("### …") it was
// proposed under, a new section goes last, an entry that is already
// there (in that section or before any section) is not repeated, and a
// new section that ends up empty is not added.
func mergeEnvironment(existing, proposed []string) []string {
	out := append([]string(nil), existing...)
	key := func(header, entry string) string { return header + "\x00" + stripSelectors(entry) }
	inSection := map[string]bool{}
	anywhere := map[string]bool{}
	header := ""
	for _, e := range existing {
		if isHeader(e) {
			header = stripSelectors(e)
		} else {
			inSection[key(header, e)] = true
			anywhere[stripSelectors(e)] = true
		}
	}
	at := len(out) // where the next entry goes
	header = ""
	added, used := -1, false // the header this merge appended, and whether it got an entry
	dropUnused := func() {
		if added != -1 && !used {
			out = append(out[:added], out[added+1:]...)
			if at > added {
				at--
			}
		}
		added, used = -1, false
	}
	for _, e := range proposed {
		if isHeader(e) {
			dropUnused()
			header = stripSelectors(e)
			found := -1
			for i, x := range out {
				if stripSelectors(x) == header {
					found = i
					break
				}
			}
			if found == -1 {
				out = append(out, e)
				added = len(out) - 1
				at = len(out)
			} else {
				at = found + 1
				for at < len(out) && !isHeader(out[at]) {
					at++
				}
			}
			continue
		}
		plain := stripSelectors(e)
		if inSection[key(header, e)] || inSection[key("", e)] || header == "" && anywhere[plain] {
			continue
		}
		out = append(out, "")
		copy(out[at+1:], out[at:])
		out[at] = e
		at++
		inSection[key(header, e)] = true
		anywhere[plain] = true
		if added != -1 {
			used = true
		}
	}
	dropUnused()
	return out
}

// mergeRules extends a rule list: "$defaults", the existing entries,
// then the proposed ones, without repeats. An allow list that already
// replaced the shipped rules (no "$defaults") keeps doing so.
func mergeRules(name string, existing, proposed []string, allowReplacesElsewhere bool) []string {
	keepDefaults := true
	if name == "allow" {
		if len(existing) == 0 {
			keepDefaults = !allowReplacesElsewhere
		} else {
			keepDefaults = false
			for _, e := range existing {
				if stripSelectors(e) == Defaults {
					keepDefaults = true
				}
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range append(append([]string{Defaults}, existing...), proposed...) {
		k := stripSelectors(e)
		if k == Defaults && !keepDefaults || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	return out
}

// Patch is what a write changes in the user settings.
type Patch struct {
	// AutoMode holds the autoMode keys to set (other keys stay).
	AutoMode map[string][]string
	// PermissionsAllow is the new permissions.allow when Removal is set.
	PermissionsAllow []any
	Removal          bool
}

func stringsOf(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Plan works out the change of a write against the current user
// settings (the decoded settings file; nil when there is none).
// allowReplacesElsewhere says the effective autoMode.allow already
// replaces the shipped rules. The result's FilePath is left empty.
func Plan(in WriteInput, current map[string]any, allowReplacesElsewhere bool) (Patch, WriteResult, error) {
	var p Patch
	res := WriteResult{AutoModeKeysWritten: []string{}, PermissionsAllowRemoved: []string{}, PermissionsAllowNotFound: []string{}, Warnings: []string{}}
	if msg := Validate(in); msg != "" {
		return p, res, &WriteError{"invalid_input", msg}
	}
	if in.AutoMode != nil {
		clean := AutoMode{}
		for _, name := range append([]string{"environment"}, ruleLists[:]...) {
			l := in.AutoMode.list(name)
			if l == nil {
				continue
			}
			c := make([]string, len(l))
			for i, e := range l {
				c[i] = stripSelectors(e)
			}
			clean.set(name, c)
			res.AutoModeKeysWritten = append(res.AutoModeKeysWritten, name)
		}
		var existing map[string]any
		switch v := current["autoMode"].(type) {
		case []any:
			return p, res, &WriteError{"invalid_merged", "the existing autoMode value in the settings file is an array — remove or fix it, then re-run setup."}
		case map[string]any:
			existing = v
		}
		p.AutoMode = map[string][]string{}
		if in.Mode == "replace" {
			p.AutoMode["environment"] = clean.Environment
		} else {
			old := stringsOf(existing["environment"])
			res.EnvironmentEntriesPreserved = len(old)
			p.AutoMode["environment"] = mergeEnvironment(old, clean.Environment)
		}
		for _, name := range ruleLists {
			if l := clean.list(name); l != nil {
				p.AutoMode[name] = mergeRules(name, stringsOf(existing[name]), l, allowReplacesElsewhere)
			}
		}
		for _, name := range []string{"environment", "allow", "soft_deny", "hard_deny", "deny"} {
			v, ok := existing[name]
			if _, set := p.AutoMode[name]; set || !ok || v == nil {
				continue
			}
			list, isList := v.([]any)
			if !isList {
				return p, res, &WriteError{"invalid_merged", "merging with the existing autoMode block in the settings file would produce an invalid result: " + name + ": expected an array of strings"}
			}
			for _, x := range list {
				if _, ok := x.(string); !ok {
					return p, res, &WriteError{"invalid_merged", "merging with the existing autoMode block in the settings file would produce an invalid result: " + name + ": expected an array of strings"}
				}
			}
		}
		env := p.AutoMode["environment"]
		envJSON, _ := json.Marshal(env)
		if len(env) > envWarnEntries || len(envJSON) > envWarnBytes {
			res.Warnings = append(res.Warnings, fmt.Sprintf("autoMode.environment now has %d entries (~%d KB). It’s spliced into the classifier prompt on every auto-mode decision — consider pruning stale entries.", len(env), roundDiv(len(envJSON), 1024)))
		}
		merged := map[string]any{}
		for k, v := range existing {
			merged[k] = v
		}
		for k, v := range p.AutoMode {
			merged[k] = v
		}
		if all, _ := json.Marshal(merged); len(all) > settingsMaxSize/4 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("The autoMode settings section is %dKB serialized — the whole settings file stops loading past %dMiB. Consider trimming rules or environment entries.", roundDiv(len(all), 1024), roundDiv(settingsMaxSize, 1<<20)))
		}
	}
	if len(in.RemoveFromPermissionsAllow) == 0 {
		return p, res, nil
	}
	perms, _ := current["permissions"].(map[string]any)
	allow, ok := perms["allow"].([]any)
	if !ok {
		res.PermissionsAllowSkipped = true
		return p, res, nil
	}
	drop := map[string]bool{}
	for _, r := range in.RemoveFromPermissionsAllow {
		drop[r] = true
	}
	present := map[string]bool{}
	var kept []any
	for _, x := range allow {
		s, isString := x.(string)
		if isString {
			present[s] = true
		}
		if isString && drop[s] {
			res.PermissionsAllowRemoved = append(res.PermissionsAllowRemoved, s)
		} else {
			kept = append(kept, x)
		}
	}
	for _, r := range in.RemoveFromPermissionsAllow {
		if !present[r] {
			res.PermissionsAllowNotFound = append(res.PermissionsAllowNotFound, r)
		}
	}
	if len(res.PermissionsAllowRemoved) > 0 {
		if kept == nil {
			kept = []any{}
		}
		p.PermissionsAllow, p.Removal = kept, true
	}
	return p, res, nil
}

func roundDiv(n, d int) int { return (n + d/2) / d }

// Removal counts what the removal step did, for the final message.
type Removal struct {
	Removed  int
	Skipped  int
	NotFound int
}

// SavedMessage is the line that ends a successful setup. configCommand
// is the command that shows the effective configuration.
func SavedMessage(r WriteResult, rm Removal, configCommand string) string {
	var b strings.Builder
	b.WriteString("Saved to " + r.FilePath + " (" + strings.Join(r.AutoModeKeysWritten, ", "))
	if n := r.EnvironmentEntriesPreserved; n > 0 {
		b.WriteString("; kept " + itoa(n) + " existing environment " + plural(n, "entry", "entries"))
	}
	if rm.Removed > 0 {
		b.WriteString("; removed " + itoa(rm.Removed) + " permissions.allow " + plural(rm.Removed, "entry", "entries"))
	}
	b.WriteString("). Run `" + configCommand + "` to see the effective result.")
	if rm.Skipped > 0 {
		b.WriteString(" Note: " + itoa(rm.Skipped) + " " + plural(rm.Skipped, "rule") + " couldn’t be removed — permissions.allow isn’t an array in your settings.")
	}
	if rm.NotFound > 0 {
		b.WriteString(" Note: " + itoa(rm.NotFound) + " " + plural(rm.NotFound, "rule was", "rules were") + " already gone from permissions.allow.")
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\n" + strings.Join(r.Warnings, "\n"))
	}
	return b.String()
}
