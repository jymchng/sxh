package settings

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// Managed settings are read value by value (Claude Code 2.1.337
// policyTolerantSettingsSchema, measured on 2.1.346 with
// `claude --managed-settings <json> doctor`:
// docs/cc-parity/captures/cc-2.1.346/managed-invalid-values/).
//
// A user, project or local file with a schema error is skipped whole.
// For a managed file that rule lets a typo drop the whole policy, so
// Claude Code keeps the rest of the file and reads the invalid value in
// the way that cannot loosen the policy:
//
//   - a lock (a switch that can only restrict) takes its restrictive
//     value: allowManagedHooksOnly true, disableBypassPermissionsMode
//     "disable", enableAllProjectMcpServers false, … (managedTopLocks,
//     managedBlockLocks);
//   - an allowlist becomes the empty allowlist (managedAllowlists);
//   - a block that holds locks (permissions, autoMode, worktree,
//     remoteTools, attribution) is read member by member: an invalid
//     member is ignored, an invalid entry of a list is dropped alone,
//     and a block that is not an object gives its locks their
//     restrictive values;
//   - when a restricting list of permissions or autoMode cannot be read,
//     the granting members of the same block are withheld
//     (managedGrants): a typo in "deny" never leaves "allow" standing
//     alone;
//   - any other invalid field is ignored alone.
//
// Each repair is a warning with Claude Code's words (`sxh doctor` and
// /status list them). The "sandbox" object has its own reader
// (config.RepairManagedSandbox).

// managedLock is one lock with its restrictive value: a bool, or a
// string of values.
type managedLock struct {
	name        string
	restrictive any
	values      []string // the accepted strings of a string lock
}

func boolLock(name string, v bool) managedLock { return managedLock{name: name, restrictive: v} }
func strLock(name, v string, values ...string) managedLock {
	return managedLock{name: name, restrictive: v, values: append([]string{v}, values...)}
}

// managedTopLocks are the top-level locks, as Claude Code 2.1.346
// reports them.
var managedTopLocks = []managedLock{
	boolLock("syncClaudeAiSkills", false), boolLock("syncClaudeAiPlugins", false),
	boolLock("enforceAvailableModels", true), strLock("availableModelsMatch", "exact", "prefix"),
	boolLock("enableAllProjectMcpServers", false), boolLock("disableClaudeAiConnectors", true),
	boolLock("disableBundledSkills", true), boolLock("disableDirectMcpSkills", true),
	boolLock("disableAgentView", true), boolLock("disableRemoteControl", true),
	boolLock("disableWorkflows", true), boolLock("disableArtifact", true),
	boolLock("enableArtifact", false), boolLock("enableWorkflows", false),
	boolLock("disableSkillShellExecution", true), boolLock("disableWindowsBashCommandSplit", true),
	boolLock("allowManagedHooksOnly", true), boolLock("allowManagedPermissionRulesOnly", true),
	boolLock("allowManagedMcpServersOnly", true), boolLock("disableLocalMcpServers", true),
	boolLock("disableCommandPluginSources", true), boolLock("disableSideloadFlags", true),
	boolLock("skipWebFetchPreflight", false), strLock("feedbackDrafts", "off", "notify", "quiet"),
	boolLock("fastModePerSessionOptIn", true), boolLock("responseComparisonEnabled", false),
	boolLock("channelsEnabled", false), boolLock("skipDangerousModePermissionPrompt", false),
	boolLock("skipWorkflowUsageWarning", false), strLock("disableAutoMode", "disable"),
	boolLock("autoContinueAtUsageLimit", false), boolLock("fileCheckpointingEnabled", false),
	boolLock("remoteControlAtStartup", false), boolLock("isolatePeerMachines", true),
	boolLock("autoUploadSessions", false), boolLock("skipAutoPermissionPrompt", false),
	boolLock("useAutoModeDuringPlan", false), strLock("disableDeepLinkRegistration", "disable"),
}

// managedBlocks are the objects that hold locks, with their locks in
// Claude Code's order ("sandbox" is read by config.RepairManagedSandbox).
var managedBlocks = []string{"permissions", "autoMode", "worktree", "remoteTools", "attribution"}

var managedBlockLocks = map[string][]managedLock{
	"permissions": {
		strLock("disableBypassPermissionsMode", "disable"), boolLock("blockReadsOutsideWorkingDirectories", true),
		boolLock("blockWritesOutsideWorkingDirectories", true), strLock("disableAutoMode", "disable"),
		boolLock("denyInsteadOfPrompting", true), boolLock("webFetchAllowRulesSkipAsk", false),
	},
	"autoMode":    {boolLock("classifyAllShell", true)},
	"worktree":    {strLock("bgIsolation", "worktree", "none")},
	"remoteTools": {boolLock("allowUnattendedServing", false), boolLock("allowWithoutSandbox", false)},
	"attribution": {boolLock("sessionUrl", false)},
}

// managedGrants: the restricting and the granting members of a block
// (Claude Code `Tp`; the sandbox objects are in config.sandboxGrants).
var managedGrants = map[string]config.GrantBlock{
	"permissions": {Restrictions: []string{"deny", "ask"}, Grants: []string{"allow", "additionalDirectories", "defaultMode"}},
	"autoMode":    {Restrictions: []string{"soft_deny", "hard_deny", "deny"}, Grants: []string{"allow", "environment"}, OnEntryDrop: true},
}

// managedAllowlists are the lists that admit only what they name: an
// unreadable one admits nothing.
var managedAllowlists = map[string]string{
	"availableModels":         "only the default model is available",
	"allowedMcpServers":       "no MCP servers admitted",
	"allowedHttpHookUrls":     "no HTTP hooks may run",
	"httpHookAllowedEnvVars":  "no environment variables may be interpolated into HTTP hook headers",
	"strictKnownMarketplaces": "no marketplaces admitted",
	"allowedProviders":        "no API provider may be used, so sxh will not start on this machine",
	"allowedChannelPlugins":   "no channel plugins admitted",
}

// managedUnreadable are the other fields with a reading of their own
// when they are not what they should be: the message and the value
// that stands in (nil = the field is ignored).
var managedUnreadable = map[string]struct {
	message string
	value   any
}{
	"deniedModels":                  {`"deniedModels" was present but is not a list of model names, so it was ignored and blocks no models until it is fixed.`, nil},
	"deniedMcpServers":              {`"deniedMcpServers" was present but invalid and was dropped; its entries cannot be enforced until it is fixed.`, nil},
	"blockedMarketplaces":           {`"blockedMarketplaces" was present but invalid and was dropped; its entries cannot be enforced until it is fixed.`, nil},
	"forceLoginOrgUUID":             {`"forceLoginOrgUUID" was present but invalid; no organization is permitted to log in until it is fixed.`, []any{}},
	"gatewayInternalNetworks":       {`"gatewayInternalNetworks" was present but invalid; gateway sign-in governed by this source is refused until it is fixed.`, []any{"(unreadable)"}},
	"strictPluginOnlyCustomization": {`"strictPluginOnlyCustomization" was present but invalid; treating it as true (skills, agents, hooks and MCP servers load from managed settings and plugins only) until it is fixed.`, true},
	"enabledPlugins":                {`"enabledPlugins" was present but invalid (not a map of plugin ids) and was ignored; no plugin is force-enabled or blocked by it until it is fixed.`, nil},
}

// managedNote is one repair: the path as Claude Code prints it and its
// message.
type managedNote struct{ path, message string }

func quoteValue(v any) string {
	if s, ok := v.(string); ok {
		return `"` + s + `"`
	}
	return fmt.Sprint(v)
}

// lockProblem checks a lock's value. ok: the value stands (fixed holds
// it when a string stood for a boolean); absent: the key reads as not
// set; otherwise why names what was expected.
func lockProblem(l managedLock, v any) (fixed any, ok, absent bool, why string) {
	if v == nil {
		return nil, false, true, ""
	}
	if _, isBool := l.restrictive.(bool); isBool {
		switch t := v.(type) {
		case bool:
			return v, true, false, ""
		case string:
			if t == "true" || t == "false" {
				return t == "true", true, false, ""
			}
		}
		return nil, false, false, "expected boolean"
	}
	if s, isStr := v.(string); isStr {
		for _, e := range l.values {
			if e == s {
				return v, true, false, ""
			}
		}
	}
	if l.restrictive == "disable" && len(l.values) == 1 && (v == false || v == "false") {
		return nil, false, true, ""
	}
	q := make([]string, len(l.values))
	for i, e := range l.values {
		q[i] = `"` + e + `"`
	}
	// Claude Code lists the values in the schema's order.
	if l.name == "bgIsolation" || l.name == "availableModelsMatch" || l.name == "feedbackDrafts" {
		q = append(q[1:], q[0])
	}
	return nil, false, false, "expected " + strings.Join(q, " or ")
}

// tolerateManaged repairs a managed settings document in place and
// returns what it repaired.
func tolerateManaged(top map[string]any) []managedNote {
	var notes []managedNote
	add := func(path, format string, args ...any) {
		notes = append(notes, managedNote{path, fmt.Sprintf(format, args...)})
	}
	// state of a block's members: "unreadable" or "trimmed".
	state := map[string]map[string]string{}
	mark := func(block, member, what string) {
		if state[block] == nil {
			state[block] = map[string]string{}
		}
		state[block][member] = what
	}
	lock := func(m map[string]any, at string, l managedLock) {
		v, has := m[l.name]
		if !has {
			return
		}
		path := l.name
		if at != "" {
			path = at + "." + l.name
		}
		fixed, ok, absent, why := lockProblem(l, v)
		switch {
		case ok:
			if s, wasStr := v.(string); wasStr && fixed != v {
				m[l.name] = fixed
				add(path, `"%s" holds the string "%s" where a boolean belongs; reading it as %s. Write it without quotes.`, l.name, s, s)
			}
		case absent:
			delete(m, l.name)
			if v != nil {
				add(path, `"%s" was set to false; reading it as absent (the key's only value is "disable"). Remove the key instead.`, l.name)
			}
		case at == "":
			m[l.name] = l.restrictive
			add(path, `"%s" was present but invalid; treating it as %s (its restrictive value) until it is fixed.`, l.name, quoteValue(l.restrictive))
		default:
			m[l.name] = l.restrictive
			add(path, `"%s" was present but invalid (%s); treating it as %s, its restrictive value, until it is fixed.`, l.name, why, quoteValue(l.restrictive))
		}
	}

	// 1. The locks.
	for _, l := range managedTopLocks {
		lock(top, "", l)
	}
	for _, block := range managedBlocks {
		v, has := top[block]
		if !has || v == nil {
			continue
		}
		m, isObj := v.(map[string]any)
		if !isObj {
			locked := map[string]any{}
			var names []string
			for _, l := range managedBlockLocks[block] {
				locked[l.name] = l.restrictive
				names = append(names, l.name)
			}
			top[block] = locked
			add(block, `"%s" was present but not an object; treating its locks as their restrictive values (%s) until it is fixed.`, block, strings.Join(names, ", "))
			continue
		}
		for _, l := range managedBlockLocks[block] {
			lock(m, block, l)
		}
	}

	// 2. A permission list that holds entries and no string cannot be
	// read at all (a list with some strings only loses the others: the
	// validator's "Non-string value … was removed").
	if perms, isObj := top["permissions"].(map[string]any); isObj {
		for _, name := range []string{"deny", "ask", "allow"} {
			list, isList := perms[name].([]any)
			if !isList || len(list) == 0 {
				continue
			}
			strs := 0
			for _, e := range list {
				if _, isStr := e.(string); isStr {
					strs++
				}
			}
			if strs == 0 {
				delete(perms, name)
				mark("permissions", name, "unreadable")
				add("permissions."+name, `"%s" was present but invalid (0: expected string) and was ignored; it cannot take effect until it is fixed.`, name)
				continue
			}
			// A deny or ask list none of whose rules can be read is as
			// unreadable (Claude Code 2.1.358, live with
			// --managed-settings: `"ask" was present but invalid (0:
			// Malformed Tool(content) rule. …) and was ignored; …`, and
			// "allow" withheld; one valid rule in the list and only the
			// bad ones are skipped). The list stays for the validator,
			// which names each skipped rule. An allow list draws nothing.
			if name == "allow" {
				continue
			}
			valid, why := 0, ""
			for i, e := range list {
				problem := "expected string"
				if str, isStr := e.(string); isStr {
					problem = ruleProblem(str, name)
				}
				if problem == "" {
					valid++
				} else if i == 0 {
					why = problem
				}
			}
			if valid == 0 {
				mark("permissions", name, "unreadable")
				add("permissions."+name, `"%s" was present but invalid (0: %s) and was ignored; it cannot take effect until it is fixed.`, name, why)
			}
		}
	}

	// 3. The other invalid values, as the validator finds them: one
	// repair per key.
	c := &vctx{}
	root.validate(top, "", "", c)
	done := map[string]bool{}
	for _, i := range c.issues {
		if i.warning || i.note {
			continue
		}
		key := invalidKeyOf(i.path)
		head, rest, nested := strings.Cut(key, ".")
		if head == KeySandbox {
			continue // config.RepairManagedSandbox read it
		}
		block, isBlock := top[head].(map[string]any)
		inBlock := nested && isBlock && managedBlockLocks[head] != nil
		if !inBlock {
			key, rest = head, ""
		} else if j := strings.IndexByte(rest, '.'); j >= 0 {
			// A member of a member: the block's member is the unit.
			rest = rest[:j]
			key = head + "." + rest
		}
		if done[key] {
			continue
		}
		done[key] = true
		var issues []issue
		for _, o := range c.issues {
			if !o.warning && !o.note && (o.path == key || strings.HasPrefix(o.path, key+".")) {
				issues = append(issues, o)
			}
		}
		if inBlock {
			raw := block[rest]
			if head == "permissions" && rest == "defaultMode" {
				block[rest] = "default"
				add(key, `"defaultMode" was present but invalid (%s); treating it as "default" until it is fixed.`, issueWhy(issues[0], key))
				continue
			}
			if kept, bad, ok := trimList(raw, issues, key); ok {
				block[rest] = kept
				mark(head, rest, "trimmed")
				for _, b := range bad {
					add(fmt.Sprintf("%s[%d]", key, b.index), "Invalid entry was ignored (%s); it cannot take effect until it is fixed.", b.why)
				}
				continue
			}
			delete(block, rest)
			mark(head, rest, "unreadable")
			add(key, `"%s" was present but invalid (%s) and was ignored; it cannot take effect until it is fixed.`, rest, issueWhy(issues[0], key))
			continue
		}
		raw := top[head]
		list, isList := raw.([]any)
		if what, isAllow := managedAllowlists[head]; isAllow || (isList && (head == "deniedModels" || head == "deniedMcpServers" || head == "blockedMarketplaces")) {
			if !isList {
				top[head] = []any{}
				add(head, `"%s" was present but invalid; enforcing an empty allowlist (%s) until it is fixed.`, head, what)
				continue
			}
			kept, bad, _ := trimList(raw, issues, head)
			if len(bad) == 0 {
				// The list itself is refused (a check on the whole value).
				kept = []any{}
				if !isAllow {
					delete(top, head)
					add(head, "%s", managedUnreadable[head].message)
					continue
				}
				add(head, `"%s" was present but invalid; enforcing an empty allowlist (%s) until it is fixed.`, head, what)
			}
			top[head] = kept
			for _, b := range bad {
				switch head {
				case "availableModels":
					js, _ := json.Marshal(list[b.index])
					add(head, `"availableModels" contained a non-string entry (%s); the entry was ignored.`, js)
				case "deniedModels":
					add(head, `"deniedModels" contained a non-string entry (%s); the entry was ignored.`, jsTypeOf(list[b.index]))
				case "allowedMcpServers", "deniedMcpServers":
					add(head+"[]", "Invalid entry was ignored: failed validation")
				default:
					add(fmt.Sprintf("%s[%d]", head, b.index), "Invalid entry was ignored: %s", b.message)
				}
			}
			if len(bad) > 0 && len(kept) == 0 {
				switch {
				case head == "blockedMarketplaces":
					add(head, `Every entry of "blockedMarketplaces" was invalid; none of them can be enforced until it is fixed.`)
				case isAllow && head != "availableModels" && head != "allowedMcpServers" && head != "strictKnownMarketplaces":
					add(head, `Every entry of "%s" was invalid; enforcing an empty allowlist (%s) until it is fixed.`, head, what)
				}
			}
			continue
		}
		if head == "enabledPlugins" {
			if m, isObj := raw.(map[string]any); isObj {
				bad := 0
				for _, o := range issues {
					id := strings.TrimPrefix(o.path, head+".")
					if _, has := m[id]; has && id != o.path {
						delete(m, id)
						bad++
						add(head+"."+id, "Invalid entry was ignored: the value must be true, false, or a list of version constraints. This plugin is neither force-enabled nor blocked until it is fixed.")
					}
				}
				if bad > 0 {
					if len(m) == 0 {
						delete(top, head)
						add(head, `Every entry of "enabledPlugins" was invalid; no plugin is force-enabled or blocked by it until it is fixed.`)
					}
					continue
				}
			}
		}
		if u, has := managedUnreadable[head]; has {
			if u.value == nil {
				delete(top, head)
			} else {
				top[head] = u.value
			}
			add(head, "%s", u.message)
			continue
		}
		delete(top, head)
		add(head, "Failed schema validation. This field was ignored.")
	}

	// 4. The grants of a block whose restrictions could not be read.
	for _, name := range []string{"permissions", "autoMode"} {
		block, isObj := top[name].(map[string]any)
		g := managedGrants[name]
		why := g.WithheldBecause(state[name])
		if !isObj || why == "" {
			continue
		}
		for _, grant := range g.Grants {
			v, has := block[grant]
			if !has {
				continue
			}
			if name == "permissions" && grant == "defaultMode" {
				// The modes that grant nothing stay.
				if v == "default" || v == "dontAsk" || v == "plan" {
					continue
				}
				block[grant] = "default"
				add(name+"."+grant, `"%s" was withheld because %s in the same block could not be read; treating it as "default" until that is fixed.`, grant, why)
				continue
			}
			delete(block, grant)
			add(name+"."+grant, `"%s" was withheld because %s in the same block could not be read; it takes effect again once that is fixed.`, grant, why)
		}
	}
	return notes
}

// issueWhy words an issue as Claude Code's tolerant reader does:
// "expected boolean", `expected "a" or "b"`, "0: expected string" for
// an entry of a list, "nested value: …" below a member, "failed
// validation" otherwise.
func issueWhy(i issue, key string) string {
	why := "failed validation"
	switch {
	case strings.HasPrefix(i.message, "Expected ") && i.expected != "":
		why = "expected " + i.expected
	case strings.HasPrefix(i.message, "Invalid value. Expected one of") && i.expected != "":
		why = "expected " + strings.ReplaceAll(i.expected, `", "`, `" or "`)
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(i.path, key), ".")
	if rest == "" {
		return why
	}
	for _, seg := range strings.Split(rest, ".") {
		if _, err := strconv.Atoi(seg); err != nil {
			return "nested value: " + why
		}
	}
	return rest + ": " + why
}

type badEntry struct {
	index        int
	why, message string
}

// trimList drops the invalid entries of a list: ok when raw is a list,
// every issue is about one of its entries and at least one entry stays.
// bad lists the dropped entries either way.
func trimList(raw any, issues []issue, key string) (kept []any, bad []badEntry, ok bool) {
	list, isList := raw.([]any)
	if !isList {
		return nil, nil, false
	}
	at := map[int]badEntry{}
	whole := false
	for _, i := range issues {
		rest := strings.TrimPrefix(strings.TrimPrefix(i.path, key), ".")
		seg, _, _ := strings.Cut(rest, ".")
		n, err := strconv.Atoi(seg)
		if rest == "" || err != nil || n < 0 || n >= len(list) {
			whole = true
			continue
		}
		if _, seen := at[n]; !seen {
			why := issueWhy(i, key+"."+seg)
			at[n] = badEntry{index: n, why: why, message: strings.Replace(strings.Replace(i.message, "Expected ", "Invalid input: expected ", 1), ", but received ", ", received ", 1)}
		}
	}
	kept = make([]any, 0, len(list))
	for n, e := range list {
		if b, isBad := at[n]; isBad {
			bad = append(bad, b)
			continue
		}
		kept = append(kept, e)
	}
	return kept, bad, !whole && len(bad) > 0 && len(kept) > 0
}

// jsTypeOf names a value as JavaScript's typeof does.
func jsTypeOf(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number, float64:
		return "number"
	}
	return "object"
}
