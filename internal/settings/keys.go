package settings

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/permissions"
)

// Scope names where a value is stored.
type Scope string

const (
	ScopeManaged Scope = "managed"
	// ScopeFlag is the settings a client gave for one session
	// ("--settings"); ScopeProfile the session's active profile
	// (profiles.go). Together they are Claude Code's flag scope: above the
	// local file, below the managed policy. Neither is written by
	// settings.update.
	ScopeFlag    Scope = "flag"
	ScopeProfile Scope = "profile"
	ScopeLocal   Scope = "local"
	ScopeProject Scope = "project"
	ScopeUser    Scope = "user"
	// ScopeSystem is the daemon's own flag settings (sxh-daemon
	// --settings): the lowest layer, not a settings file of a session
	// (settings.update cannot write it).
	ScopeSystem Scope = "system"
	// ScopeGlobal is the "env" of the global state file (~/.sxh.json,
	// Claude Code's ~/.claude.json): the lowest source of env, read-only.
	ScopeGlobal Scope = "global"
)

// Precedence lists the file scopes, highest first.
var Precedence = []Scope{ScopeManaged, ScopeFlag, ScopeProfile, ScopeLocal, ScopeProject, ScopeUser}

// ParseScope converts a protocol string into a file scope.
func ParseScope(s string) (Scope, error) {
	switch Scope(s) {
	case ScopeManaged, ScopeLocal, ScopeProject, ScopeUser:
		return Scope(s), nil
	}
	return "", fmt.Errorf("unknown scope %q (accepted: user, project, local, managed)", s)
}

// Type is the value type of a key.
type Type string

const (
	TypeString     Type = "string"
	TypeBool       Type = "bool"
	TypeInt        Type = "int"
	TypeNumber     Type = "number"
	TypeEnum       Type = "enum"
	TypeStringList Type = "string_list"
	TypeStringMap  Type = "string_map"
	// TypeList is a list whose elements are not plain strings.
	TypeList   Type = "list"
	TypeObject Type = "object"
	// TypeUnion takes one of several shapes (attribution: a boolean or
	// an object); TypeAny takes any JSON value.
	TypeUnion Type = "union"
	TypeAny   Type = "any"
)

// Key statuses: what the daemon does with a key.
const (
	// StatusApplied: the daemon enforces or uses the value.
	StatusApplied = "applied"
	// StatusStored: the value is validated, merged, served and written,
	// but nothing in the daemon acts on it; Note says why.
	StatusStored = "stored"
)

// Source is a class of settings source, as Claude Code names them.
type Source uint8

const (
	SourceUser Source = 1 << iota
	SourceProject
	SourceLocal
	SourceFlag
	SourceManaged

	// SourceAll: every source may set the key (the zero value of
	// Key.Sources means the same).
	SourceAll = SourceUser | SourceProject | SourceLocal | SourceFlag | SourceManaged
	// SourceTrusted: the sources a checked-out repository does not
	// control.
	SourceTrusted = SourceUser | SourceFlag | SourceManaged
)

// Names lists the sources of a set, lowest first.
func (s Source) Names() []string {
	var out []string
	for _, p := range []struct {
		s Source
		n string
	}{{SourceUser, "user"}, {SourceProject, "project"}, {SourceLocal, "local"}, {SourceFlag, "flag"}, {SourceManaged, "managed"}} {
		if s&p.s != 0 {
			out = append(out, p.n)
		}
	}
	return out
}

// sourceOf maps a scope onto Claude Code's source classes. A profile is
// part of the flag scope; a project profile is held to the project's
// restrictions by its caller (parseAs).
func sourceOf(scope Scope) Source {
	switch scope {
	case ScopeManaged:
		return SourceManaged
	case ScopeFlag, ScopeProfile:
		return SourceFlag
	case ScopeLocal:
		return SourceLocal
	case ScopeProject:
		return SourceProject
	}
	// The user file and the daemon's own settings.
	return SourceUser
}

// Merge rules of a key across sources (docs/config.md, "Merging").
const (
	// MergeDefault: scalars take the highest source, objects merge
	// member by member, lists are concatenated lowest source first and
	// de-duplicated.
	MergeDefault = ""
	// MergeReplace: the highest source that sets the key replaces the
	// whole value (fallbackModel, modelPicker).
	MergeReplace = "replace"
	// MergeShallow: an object merged one level deep; an entry of a
	// higher source replaces the same entry of a lower one whole
	// (extraKnownMarketplaces, managedMcpServers).
	MergeShallow = "shallow"
	// MergePolicy: merged as usual, then the managed value replaces the
	// result when the managed scope sets the key (availableModels,
	// enforceAvailableModels, deniedModels, modelPicker).
	MergePolicy = "policy"
	// MergeLowest: the lowest value of any source wins (maxEffortLevel,
	// remoteControl.shareHostProfile); the order is the key's enum.
	MergeLowest = "lowest"
	// MergeAnyTrue: true in any source wins (disableClaudeAiConnectors).
	MergeAnyTrue = "any-true"
	// MergeAnyFalse: false in any source wins (enableArtifact).
	MergeAnyFalse = "any-false"
)

// Key describes one settings key.
type Key struct {
	// Name is the dotted path in the file ("permissions.allow"). A
	// segment in angle brackets stands for any entry name
	// ("modelSettings.<model>.effortLevel"), "[]" for the elements of a
	// list ("sshConfigs[].id").
	Name string
	Type Type
	// Enum lists the accepted values of a TypeEnum key.
	Enum []string
	// Status is StatusApplied or StatusStored; Note explains a stored
	// key (or limits an applied one).
	Status      string
	Note        string
	Description string
	// Sources limits the sources that may set the key (0 = all);
	// SourceNote quotes the rule. A value from another source is ignored
	// with a warning.
	Sources    Source
	SourceNote string
	// Lenient: a value of the wrong shape is treated as unset instead of
	// making the file invalid.
	Lenient bool
	// Merge is the key's merge rule (Merge* constants).
	Merge string
	// Origin is "claude-code" for a key of Claude Code's schema and
	// "sxh" for sxh's own keys.
	Origin string
	// Required marks a member its parent object cannot do without.
	Required bool

	// check validates a decoded value (string, bool, int64, []string,
	// map[string]string or json.RawMessage for objects) of a key that
	// has no schema of its own; checkItem one element of a list.
	check     func(v any) error
	checkItem func(item string) error
	// schema is the shape of the value; segs the name as path segments.
	schema *node
	segs   []string
}

// Wildcard reports whether the key stands for a family of paths (an
// entry of a map or the elements of a list): it has no entry of its own
// in a snapshot, its value is part of its parent's.
func (k *Key) Wildcard() bool { return strings.ContainsAny(k.Name, "<[") }

// TypeText describes the accepted value as the reference table shows it.
func (k *Key) TypeText() string { return k.node().describe() }

// Key names.
const (
	KeyAllow       = "permissions.allow"
	KeyAsk         = "permissions.ask"
	KeyDeny        = "permissions.deny"
	KeyDefaultMode = "permissions.defaultMode"
	// KeyTopDefaultMode is a top-level "defaultMode" (Claude Code
	// 2.1.341 reads its "default" as manual mode).
	KeyTopDefaultMode = "defaultMode"
	KeyAdditionalDir  = "permissions.additionalDirectories"
	KeyDisableBypass  = "permissions.disableBypassPermissionsMode"
	// KeyBlockOutsideReads: the file tools refuse reads outside the
	// working directories.
	KeyBlockOutsideReads = "permissions.blockReadsOutsideWorkingDirectories"
	// Auto mode. The rule lists are not read from the project and local
	// scopes: AutoModeScopes.
	KeyDisableAuto         = "permissions.disableAutoMode"
	KeyDisableAutoTop      = "disableAutoMode"
	KeyAutoAllow           = "autoMode.allow"
	KeyAutoSoftDeny        = "autoMode.soft_deny"
	KeyAutoHardDeny        = "autoMode.hard_deny"
	KeyAutoEnvironment     = "autoMode.environment"
	KeyAutoClassifyAll     = "autoMode.classifyAllShell"
	KeyAutoDuringPlan      = "useAutoModeDuringPlan"
	KeyEnv                 = "env"
	KeyModel               = "model"
	KeyOutputStyle         = "outputStyle"
	KeyHooks               = "hooks"
	KeyStatusLine          = "statusLine"
	KeyBashOutputMax       = "bashOutputMaxChars"
	KeySkipPreflight       = "skipWebFetchPreflight"
	KeyCoAuthoredBy        = "includeCoAuthoredBy"
	KeyAttribution         = "attribution"
	KeyCleanupDays         = "cleanupPeriodDays"
	KeyEnableAllMCP        = "enableAllProjectMcpServers"
	KeyEnabledMCP          = "enabledMcpjsonServers"
	KeyDisabledMCP         = "disabledMcpjsonServers"
	KeyEffort              = "effortLevel"
	KeyMaxEffort           = "maxEffortLevel"
	KeyLockedEffort        = "lockedEffortLevel"
	KeyModelSettings       = "modelSettings"
	KeyFallbackModel       = "fallbackModel"
	KeyAvailable           = "availableModels"
	KeyEnforceAvail        = "enforceAvailableModels"
	KeyAvailMatch          = "availableModelsMatch"
	KeyDeniedModels        = "deniedModels"
	KeyAPIKeyHelper        = "apiKeyHelper"
	KeyCustomHeadersHelper = "customHeadersHelper"
	KeyLanguage            = "language"
	KeyThinking            = "alwaysThinkingEnabled"
	// KeyThinkingSummaries false asks for reasoning without its summary.
	KeyThinkingSummaries = "showThinkingSummaries"
	KeyDefaultProf       = "defaultProfile"
	// Prompt cache lifetimes (Claude Code's key names, prompt-caching.md).
	KeyPromptCacheTTL         = "promptCacheTtl"
	KeySubagentPromptCacheTTL = "subagentPromptCacheTtl"
	// sxh's daemon-level keys (docs/daemon-settings.md).
	KeyProviders = "providers"
	KeyDaemon    = "daemon"
	// KeyPush holds the push notification channels (internal/push).
	KeyPush = "pushNotifications"
	// KeyArtifacts configures the Artifact tool's page store
	// (internal/pages).
	KeyArtifacts = "artifacts"
	// KeyDesignSync turns on the DesignSync tool and names its local
	// design store (sxh).
	KeyDesignSync = "designSync"
	KeySandbox    = "sandbox"
)

// keys and keyIndex hold the registered keys. Other files of the package
// add theirs with RegisterKey (or, from an init function, by appending
// to keys and setting keyIndex); the registry is completed and indexed at
// its first use, so the order of registration does not matter.
var (
	keys     []*Key
	keyIndex = map[string]*Key{}

	regOnce sync.Once
	// root is the schema of a whole settings file.
	root *node
	// entryKeys are the keys with an entry of their own in a snapshot
	// (every key that is not a wildcard), in display order.
	entryKeys []*Key
)

// RegisterKey adds a key to the registry, or replaces the definition of
// the same name. It must be called before the registry is first used: in
// a package-level variable declaration or an init function.
func RegisterKey(k *Key) *Key {
	if k == nil || k.Name == "" {
		panic("settings: RegisterKey needs a named key")
	}
	if old, ok := keyIndex[k.Name]; ok {
		for i := range keys {
			if keys[i] == old {
				keys[i] = k
			}
		}
	} else {
		keys = append(keys, k)
	}
	keyIndex[k.Name] = k
	return k
}

// node returns the schema of a key, deriving one from Type and Enum for
// a key registered without it.
func (k *Key) node() *node {
	if k.schema != nil {
		return k.schema
	}
	var n *node
	switch k.Type {
	case TypeBool:
		n = boolean()
	case TypeInt:
		n = integer()
	case TypeNumber:
		n = number()
	case TypeEnum:
		n = enum(k.Enum...)
	case TypeStringList:
		n = arr(str())
	case TypeStringMap:
		n = rec(str().coerced())
	case TypeList:
		n = arr(anyv())
	case TypeObject:
		n = obj().pass()
	case TypeUnion, TypeAny:
		n = anyv()
	default:
		n = str()
	}
	if k.Lenient {
		n.lenient = true
	}
	if k.check != nil || k.checkItem != nil {
		t := n.typeOf()
		n.check = func(v any) string {
			tv := typedValue(t, v)
			if k.checkItem != nil {
				if list, ok := tv.([]string); ok {
					for _, it := range list {
						if err := k.checkItem(it); err != nil {
							return err.Error()
						}
					}
				}
			}
			if k.check != nil {
				if err := k.check(tv); err != nil {
					return err.Error()
				}
			}
			return ""
		}
	}
	k.schema = n
	return n
}

// compile completes the registry: the keys of Claude Code's schema that
// no file registered are added from the table, every key gets its place
// in the schema tree, and the indexes are built.
func compile() {
	regOnce.Do(func() {
		// Keys appended to the slice by hand are indexed too; the last
		// definition of a name wins.
		seen := map[string]int{}
		var list []*Key
		for _, k := range keys {
			if k == nil || k.Name == "" {
				continue
			}
			if i, dup := seen[k.Name]; dup {
				list[i] = k
				continue
			}
			seen[k.Name] = len(list)
			list = append(list, k)
		}
		for name, k := range keyIndex {
			if _, ok := seen[name]; !ok && k != nil {
				seen[name] = len(list)
				list = append(list, k)
			}
		}
		// Claude Code's schema, in its own order, then sxh's keys.
		var ordered []*Key
		placed := map[string]bool{}
		for _, row := range append(append([]*Key(nil), schemaTable...), sxhKeys...) {
			k := row
			if i, ok := seen[row.Name]; ok && list[i] != row {
				// Another file registered the name: its definition
				// stands, completed from the table.
				k = list[i]
				if k.schema == nil && k.check == nil && k.checkItem == nil {
					k.schema = row.schema
				}
				if k.Description == "" {
					k.Description = row.Description
				}
				if k.Sources == 0 {
					k.Sources, k.SourceNote = row.Sources, row.SourceNote
				}
				if k.Merge == "" {
					k.Merge = row.Merge
				}
				if k.Origin == "" {
					k.Origin = row.Origin
				}
				k.Lenient = k.Lenient || row.Lenient
				k.Required = k.Required || row.Required
			}
			ordered = append(ordered, k)
			placed[k.Name] = true
		}
		for _, k := range list {
			if !placed[k.Name] {
				ordered = append(ordered, k)
			}
		}
		keys = ordered
		keyIndex = make(map[string]*Key, len(keys))
		for _, k := range keys {
			keyIndex[k.Name] = k
			if k.Origin == "" {
				k.Origin = "sxh"
			}
			if k.Description == "" {
				// Claude Code describes some members only through their
				// parent.
				if i := strings.LastIndexByte(k.Name, '.'); i > 0 {
					k.Description = "Member of `" + k.Name[:i] + "`."
				}
			}
			applyStatus(k)
		}

		// The schema tree: every key hangs below its parent.
		root = obj().pass()
		byDepth := append([]*Key(nil), keys...)
		sort.SliceStable(byDepth, func(i, j int) bool {
			return strings.Count(byDepth[i].Name, ".") < strings.Count(byDepth[j].Name, ".")
		})
		for _, k := range byDepth {
			n := k.node()
			if k.Lenient {
				n.lenient = true
			}
			segs := strings.Split(k.Name, ".")
			parent := root
			for _, seg := range segs[:len(segs)-1] {
				parent = childContainer(parent, seg)
				if parent == nil {
					break
				}
			}
			if parent == nil || parent.kind != kindObject {
				panic("settings: key " + k.Name + " has no object to belong to")
			}
			last := segs[len(segs)-1]
			parent.props[last] = n
			if k.Required {
				parent.required[last] = true
			}
		}
		for _, k := range keys {
			n := k.node()
			k.Type = n.typeOf()
			if n.kind == kindEnum && len(k.Enum) == 0 {
				k.Enum = n.enum
			}
			k.Lenient = n.lenient
			k.segs = strings.Split(k.Name, ".")
			if !k.Wildcard() {
				entryKeys = append(entryKeys, k)
				unsetEntries[k.Name] = &Entry{Key: k, ByScope: map[Scope]any{}}
			}
		}
	})
}

// childContainer descends from an object node into the member named by
// one segment of a key name and returns the object the next segment
// belongs to: the member itself, the values of a map ("<name>") or the
// elements of a list ("name[]").
func childContainer(parent *node, seg string) *node {
	if parent == nil {
		return nil
	}
	if strings.HasPrefix(seg, "<") {
		// The entries of the map the previous segment named.
		if parent.kind != kindRecord {
			return nil
		}
		if parent.values.kind != kindObject {
			return nil
		}
		return parent.values
	}
	list := strings.HasSuffix(seg, "[]")
	seg = strings.TrimSuffix(seg, "[]")
	if parent.kind != kindObject {
		return nil
	}
	n := parent.props[seg]
	if n == nil {
		return nil
	}
	if n.kind == kindUnion {
		for _, a := range n.alts {
			if a.kind == kindObject {
				n = a
				break
			}
		}
	}
	if list {
		if n.kind != kindArray {
			return nil
		}
		return n.items
	}
	return n
}

// AutoModeScopes reports whether a scope may configure the auto mode
// classifier's rules (autoMode.allow, soft_deny, hard_deny, environment).
// The project and local scopes may not: a settings file inside the
// repository could otherwise allow its own actions. Claude Code 2.1.337
// reads these lists from the user, flag and policy settings only.
func AutoModeScopes(sc Scope) bool { return sc != ScopeProject && sc != ScopeLocal }

// Keys lists every known key in display order.
func Keys() []*Key {
	compile()
	return append([]*Key(nil), keys...)
}

// LookupKey returns the definition of a key name. A name below a map
// ("modelSettings.gpt-6-luna.effortLevel") finds the family's key
// ("modelSettings.<model>.effortLevel").
func LookupKey(name string) (*Key, bool) {
	compile()
	if k, ok := keyIndex[name]; ok {
		return k, true
	}
	if k, _, _, err := resolveAddr(name); err == nil && k != nil {
		return k, true
	}
	return nil, false
}

// KeyNames lists the known key names, sorted.
func KeyNames() []string {
	compile()
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.Name)
	}
	sort.Strings(out)
	return out
}

// TopLevelKeys lists the names of the top-level keys, sorted.
func TopLevelKeys() []string {
	compile()
	var out []string
	for _, k := range keys {
		if !strings.Contains(k.Name, ".") && !k.Wildcard() {
			out = append(out, k.Name)
		}
	}
	sort.Strings(out)
	return out
}

// ruleToolNames are tool names Claude Code 2.1.358 suggests for a rule
// written in lower case (live: glob, read, webFetch, write and grep
// drew `Use "Glob"` and so on; x drew the general hint).
var ruleToolNames = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`Bash Read Task Agent KillShell TodoWrite Glob Grep BashOutput TaskOutput TaskStop Monitor
		Workflow ToolSearch SendMessage ExitPlanMode EnterPlanMode AskUserQuestion TaskCreate TaskList TaskGet TaskUpdate
		ListAgents CronCreate CronDelete CronList ScheduleWakeup EnterWorktree ExitWorktree NotebookEdit
		WebFetch WebSearch Edit Write LSP Skill`) {
		m[n] = true
	}
	return m
}()

// lowerCaseToolProblem is Claude Code 2.1.358's refusal of a rule whose
// tool name starts with a lower-case letter, an MCP name apart (live,
// -p with text output: deny read, edit(x), webFetch, x, bash(ls),
// grep(a b), ask write and allow glob were skipped with these words;
// mcp__x, 1Tool and _T were not).
func lowerCaseToolProblem(text string) string {
	t := strings.TrimSpace(text)
	if t == "" || t[0] < 'a' || t[0] > 'z' || strings.HasPrefix(t, "mcp__") {
		return ""
	}
	if up := strings.ToUpper(t[:1]) + t[1:]; ruleToolNames[up] {
		return `Tool names must start with uppercase. Use "` + up + `"`
	}
	return "Tool names must start with uppercase. Use a rule like Bash(ls *) or Edit(src/**)"
}

// ruleProblem says why a permission rule cannot be used ("" when it
// can), with Claude Code's wording for the malformed forms.
func ruleProblem(text, effect string) string {
	if strings.TrimSpace(text) == "" {
		return "Permission rule cannot be empty"
	}
	if open := strings.IndexByte(text, '('); open >= 0 {
		if !strings.HasSuffix(text, ")") {
			return `Malformed Tool(content) rule. Rules take the form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal`
		}
		if text[open+1:len(text)-1] == "" {
			if open == 0 {
				return "Empty parentheses with no tool name. Specify a tool name before the parentheses"
			}
			return `Empty parentheses. Either specify a pattern or use just "` + text[:open] + `" without parentheses`
		}
	} else if strings.ContainsRune(text, ')') {
		return `Malformed Tool(content) rule. Rules take the form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal`
	}
	if why := lowerCaseToolProblem(text); why != "" {
		return why
	}
	eff := permissions.Allow
	switch effect {
	case "ask":
		eff = permissions.Ask
	case "deny":
		eff = permissions.Deny
	}
	if why := permissions.MCPParamRuleProblem(text, eff); why != "" {
		// Claude Code 2.1.352: parentheses on an MCP rule.
		return why
	}
	if _, err := permissions.ParseRule(text, eff, permissions.RuleContext{WorkspaceRoot: "/", Home: "/"}); err != nil {
		msg := strings.TrimPrefix(err.Error(), permissions.ErrBadRule.Error()+": ")
		msg = strings.TrimPrefix(msg, fmt.Sprintf("%q: ", text))
		msg = strings.TrimPrefix(msg, fmt.Sprintf("%q ", text))
		return msg
	}
	return ""
}
