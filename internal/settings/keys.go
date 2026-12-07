package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/hooks"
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
	// ScopeSystem is the daemon configuration file: the lowest layer,
	// not a settings file (settings.update cannot write it).
	ScopeSystem Scope = "system"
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
	TypeEnum       Type = "enum"
	TypeStringList Type = "string_list"
	TypeStringMap  Type = "string_map"
	TypeObject     Type = "object"
)

// Key statuses: what the daemon does with a key.
const (
	// StatusApplied: the daemon enforces or uses the value.
	StatusApplied = "applied"
	// StatusStored: the value is validated, merged, served and written,
	// but nothing in the daemon reads it yet (a recorded gap) or it is
	// meant for clients.
	StatusStored = "stored"
)

// Key describes one settings key.
type Key struct {
	// Name is the dotted path in the file ("permissions.allow").
	Name string
	Type Type
	// Enum lists the accepted values of a TypeEnum key.
	Enum []string
	// Status is StatusApplied or StatusStored; Note explains a stored
	// key.
	Status      string
	Note        string
	Description string
	// check validates a decoded value (string, bool, int64, []string,
	// map[string]string or json.RawMessage for objects).
	check func(v any) error
	// checkItem validates one element of a list; an invalid element is
	// dropped with a diagnostic, the others stay.
	checkItem func(item string) error
}

// Key names.
const (
	KeyAllow         = "permissions.allow"
	KeyAsk           = "permissions.ask"
	KeyDeny          = "permissions.deny"
	KeyDefaultMode   = "permissions.defaultMode"
	KeyAdditionalDir = "permissions.additionalDirectories"
	KeyDisableBypass = "permissions.disableBypassPermissionsMode"
	// KeyBlockOutsideReads (Claude Code's key): the file tools refuse
	// reads outside the working directories.
	KeyBlockOutsideReads = "permissions.blockReadsOutsideWorkingDirectories"
	// Auto mode (Claude Code's key names). The rule lists are not read
	// from the project and local scopes: AutoModeScopes.
	KeyDisableAuto     = "permissions.disableAutoMode"
	KeyAutoAllow       = "autoMode.allow"
	KeyAutoSoftDeny    = "autoMode.soft_deny"
	KeyAutoHardDeny    = "autoMode.hard_deny"
	KeyAutoEnvironment = "autoMode.environment"
	KeyAutoClassifyAll = "autoMode.classifyAllShell"
	KeyAutoDuringPlan  = "useAutoModeDuringPlan"
	KeyEnv             = "env"
	KeyModel           = "model"
	KeyOutputStyle     = "outputStyle"
	KeyHooks           = "hooks"
	KeyStatusLine      = "statusLine"
	KeyCoAuthoredBy    = "includeCoAuthoredBy"
	KeyCleanupDays     = "cleanupPeriodDays"
	KeyEnableAllMCP    = "enableAllProjectMcpServers"
	KeyEnabledMCP      = "enabledMcpjsonServers"
	KeyDisabledMCP     = "disabledMcpjsonServers"
	KeyEffort          = "effortLevel"
	// Prompt cache lifetimes (Claude Code's key names, prompt-caching.md).
	KeyPromptCacheTTL         = "promptCacheTtl"
	KeySubagentPromptCacheTTL = "subagentPromptCacheTtl"
	KeyDefaultProf            = "defaultProfile"
)

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ruleCheck(effect permissions.Effect) func(string) error {
	return func(item string) error {
		_, err := permissions.ParseRule(item, effect, permissions.RuleContext{WorkspaceRoot: "/", Home: "/"})
		if err != nil {
			return fmt.Errorf("%s", strings.TrimPrefix(err.Error(), permissions.ErrBadRule.Error()+": "))
		}
		return nil
	}
}

func nonEmptyItem(what string) func(string) error {
	return func(item string) error {
		if strings.TrimSpace(item) == "" || strings.ContainsRune(item, 0) {
			return fmt.Errorf("empty %s", what)
		}
		return nil
	}
}

var keys = []*Key{
	{Name: KeyAllow, Type: TypeStringList, Status: StatusApplied, checkItem: ruleCheck(permissions.Allow),
		Description: "Rules for tool calls that run without asking."},
	{Name: KeyAsk, Type: TypeStringList, Status: StatusApplied, checkItem: ruleCheck(permissions.Ask),
		Description: "Rules for tool calls that always ask."},
	{Name: KeyDeny, Type: TypeStringList, Status: StatusApplied, checkItem: ruleCheck(permissions.Deny),
		Description: "Rules for tool calls that are refused. A deny rule of any scope beats every allow rule."},
	{Name: KeyDefaultMode, Type: TypeEnum, Status: StatusApplied,
		Enum:        []string{"default", "acceptEdits", "plan", "dontAsk", "bypassPermissions", "auto"},
		Description: "Permission mode of sessions that have none set."},
	{Name: KeyAdditionalDir, Type: TypeStringList, Status: StatusApplied,
		checkItem: func(item string) error {
			if err := nonEmptyItem("directory")(item); err != nil {
				return err
			}
			if !filepath.IsAbs(item) && !strings.HasPrefix(item, "~/") && item != "~" {
				// Relative directories resolve against the workspace root.
				if strings.HasPrefix(filepath.Clean(item), "..") {
					return fmt.Errorf("a relative directory must stay inside the workspace (use an absolute path or ~/)")
				}
			}
			return nil
		},
		Description: "Directories the file tools may use besides the workspace root."},
	{Name: KeyDisableBypass, Type: TypeEnum, Enum: []string{"disable"}, Status: StatusApplied,
		Description: "\"disable\" forbids the bypassPermissions mode."},
	{Name: KeyBlockOutsideReads, Type: TypeBool, Status: StatusApplied,
		Description: "The file tools refuse reads outside the working directories, in every mode, unless an allow rule names the path; a shell command that names such a path asks. True in any scope turns it on."},
	{Name: KeyDisableAuto, Type: TypeEnum, Enum: []string{"disable"}, Status: StatusApplied,
		Description: "\"disable\" turns the auto mode off: sessions cannot select it and do not start in it."},
	{Name: KeyAutoAllow, Type: TypeStringList, Status: StatusApplied, checkItem: nonEmptyItem("rule"),
		Description: "Auto mode: exceptions the classifier allows, as plain sentences. \"$defaults\" keeps the built-in entries at that position. Not read from the project and local scopes."},
	{Name: KeyAutoSoftDeny, Type: TypeStringList, Status: StatusApplied, checkItem: nonEmptyItem("rule"),
		Description: "Auto mode: destructive or irreversible actions the classifier blocks unless the user asked for them. \"$defaults\" keeps the built-in entries. Not read from the project and local scopes."},
	{Name: KeyAutoHardDeny, Type: TypeStringList, Status: StatusApplied, checkItem: nonEmptyItem("rule"),
		Description: "Auto mode: security boundaries the classifier always blocks. \"$defaults\" keeps the built-in entries. Not read from the project and local scopes."},
	{Name: KeyAutoEnvironment, Type: TypeStringList, Status: StatusApplied, checkItem: nonEmptyItem("entry"),
		Description: "Auto mode: what the classifier is told about the setup (trusted repositories, domains, services). \"$defaults\" keeps the built-in entries. Not read from the project and local scopes."},
	{Name: KeyAutoClassifyAll, Type: TypeBool, Status: StatusApplied,
		Description: "Auto mode: no allow rule answers for a shell command; every command that is not read-only goes to the classifier. True in any scope turns it on."},
	{Name: KeyAutoDuringPlan, Type: TypeBool, Status: StatusApplied,
		Description: "Plan mode sends what it would ask about to the auto mode classifier when the session's default mode is auto or plan (default true). False in any scope turns it off."},
	{Name: KeyEnv, Type: TypeStringMap, Status: StatusApplied,
		check: func(v any) error {
			for k, val := range v.(map[string]string) {
				if !envNameRE.MatchString(k) {
					return fmt.Errorf("%q is not a valid environment variable name", k)
				}
				if strings.ContainsRune(val, 0) {
					return fmt.Errorf("the value of %s contains a NUL byte", k)
				}
			}
			return nil
		},
		Description: "Environment variables added to the commands the shell tool runs; network variables (proxy, CA, client certificate, API timeouts, netx.SettingsEnvKeys) of the user and managed files also apply to the daemon itself."},
	{Name: KeyModel, Type: TypeString, Status: StatusApplied,
		check: func(v any) error {
			s := v.(string)
			if strings.TrimSpace(s) == "" || len(s) > 256 || strings.ContainsAny(s, "\n\r\t") {
				return fmt.Errorf("invalid model name")
			}
			return nil
		},
		Description: "Model of sessions that have none set."},
	{Name: KeyEffort, Type: TypeEnum, Enum: []string{"low", "medium", "high", "xhigh", "max"}, Status: StatusApplied,
		Description: "Reasoning effort of sessions that have none set."},
	{Name: KeyPromptCacheTTL, Type: TypeEnum, Enum: []string{"5m", "1h"}, Status: StatusApplied,
		Description: "Prompt cache lifetime of the main conversation's requests (its compaction, side questions and auto mode classifier included) on an anthropic provider: 5m or 1h. Unset: 5m, or 1h under ENABLE_PROMPT_CACHING_1H. CLAUDE_CODE_PROMPT_CACHE_TTL wins."},
	{Name: KeySubagentPromptCacheTTL, Type: TypeEnum, Enum: []string{"5m", "1h"}, Status: StatusApplied,
		Description: "Prompt cache lifetime of subagents' requests on an anthropic provider: 5m or 1h. Unset: the agent definition's experimental.cacheTtl, else 5m, or 1h under ENABLE_PROMPT_CACHING_1H. CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL wins."},
	{Name: KeyDefaultProf, Type: TypeString, Status: StatusApplied,
		check: func(v any) error {
			if !ValidProfileName(v.(string)) {
				return fmt.Errorf("not a profile name (lowercase letters, digits, - and _, at most 64 characters)")
			}
			return nil
		},
		Description: "Profile of sessions that select none (user and managed scopes only)."},
	{Name: KeyOutputStyle, Type: TypeString, Status: StatusApplied,
		check: func(v any) error {
			if s := v.(string); strings.TrimSpace(s) == "" || len(s) > 128 || strings.ContainsAny(s, "\n\r\t/") {
				return fmt.Errorf("invalid output style name")
			}
			return nil
		},
		Description: "Output style of sessions that have none set."},
	{Name: KeyHooks, Type: TypeObject, Status: StatusApplied,
		check: func(v any) error {
			_, err := hooks.ParseHooksJSON(v.(json.RawMessage), "")
			return err
		},
		Description: "Hook commands by event. Hooks of every scope run."},
	{Name: KeyStatusLine, Type: TypeObject, Status: StatusStored, check: checkStatusLine,
		Note:        "Read by clients (the TUI status line, CFG-07); the daemon only stores and serves it.",
		Description: "Custom status line: {type: \"command\", command, padding, refreshInterval}."},
	{Name: KeyCoAuthoredBy, Type: TypeBool, Status: StatusStored,
		Note:        "Gap: the git_commit tool does not add a co-author trailer yet.",
		Description: "Add a Co-Authored-By trailer to commits the agent makes."},
	{Name: KeyCleanupDays, Type: TypeInt, Status: StatusApplied,
		check: func(v any) error {
			if v.(int64) < 1 || v.(int64) > 36500 {
				return fmt.Errorf("must be between 1 and 36500 (to keep sessions for a long time set a large number; unset keeps everything)")
			}
			return nil
		},
		Note:        "User and managed scopes only. Unset, nothing is deleted (Claude Code deletes after 30 days by default).",
		Description: "Days to keep a session without activity: older sessions are deleted with their transcript and files (storage.cleanup, once a day)."},
	{Name: KeyEnableAllMCP, Type: TypeBool, Status: StatusStored,
		Note:        "Gap: project MCP servers are approved per server in the daemon database (mcp.approve); this key is not consulted.",
		Description: "Approve every MCP server of the project's .mcp.json."},
	{Name: KeyEnabledMCP, Type: TypeStringList, Status: StatusStored, checkItem: nonEmptyItem("server name"),
		Note:        "Gap: see enableAllProjectMcpServers.",
		Description: "Approved servers of the project's .mcp.json."},
	{Name: KeyDisabledMCP, Type: TypeStringList, Status: StatusStored, checkItem: nonEmptyItem("server name"),
		Note:        "Gap: see enableAllProjectMcpServers.",
		Description: "Rejected servers of the project's .mcp.json."},
}

var keyIndex = func() map[string]*Key {
	m := make(map[string]*Key, len(keys))
	for _, k := range keys {
		m[k.Name] = k
	}
	return m
}()

// AutoModeScopes reports whether a scope may configure the auto mode
// classifier's rules (autoMode.allow, soft_deny, hard_deny, environment).
// The project and local scopes may not: a settings file inside the
// repository could otherwise allow its own actions. Claude Code 2.1.337
// reads these lists from the user, flag and policy settings only.
func AutoModeScopes(sc Scope) bool { return sc != ScopeProject && sc != ScopeLocal }

// Keys lists every known key in display order.
func Keys() []*Key { return append([]*Key(nil), keys...) }

// LookupKey returns the definition of a key name.
func LookupKey(name string) (*Key, bool) {
	k, ok := keyIndex[name]
	return k, ok
}

// KeyNames lists the known key names, sorted.
func KeyNames() []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.Name)
	}
	sort.Strings(out)
	return out
}

func checkStatusLine(v any) error {
	var sl struct {
		Type            string   `json:"type"`
		Command         string   `json:"command"`
		Padding         *int     `json:"padding"`
		RefreshInterval *float64 `json:"refreshInterval"`
	}
	dec := json.NewDecoder(bytes.NewReader(v.(json.RawMessage)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sl); err != nil {
		return fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if sl.Type != "command" {
		return fmt.Errorf("type must be \"command\"")
	}
	if strings.TrimSpace(sl.Command) == "" {
		return fmt.Errorf("command is required")
	}
	if sl.Padding != nil && (*sl.Padding < 0 || *sl.Padding > 100) {
		return fmt.Errorf("padding must be between 0 and 100")
	}
	if sl.RefreshInterval != nil && *sl.RefreshInterval < 0 {
		return fmt.Errorf("refreshInterval must not be negative")
	}
	return nil
}

// decodeValue decodes and validates the JSON value of a key. For list
// keys, invalid elements are returned in bad (index -> message) and left
// out of the value; any other problem is an error.
func decodeValue(k *Key, raw json.RawMessage) (value any, bad map[int]string, err error) {
	typeErr := func(want string) error { return fmt.Errorf("must be %s", want) }
	switch k.Type {
	case TypeString, TypeEnum:
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, nil, typeErr("a string")
		}
		if k.Type == TypeEnum {
			ok := false
			for _, e := range k.Enum {
				ok = ok || e == s
			}
			if !ok {
				return nil, nil, fmt.Errorf("must be one of: %s", strings.Join(k.Enum, ", "))
			}
		}
		value = s
	case TypeBool:
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, nil, typeErr("true or false")
		}
		value = b
	case TypeInt:
		var n json.Number
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&n) != nil {
			return nil, nil, typeErr("a whole number")
		}
		i, cerr := n.Int64()
		if cerr != nil {
			return nil, nil, typeErr("a whole number")
		}
		value = i
	case TypeStringList:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, nil, typeErr("a list of strings")
		}
		list := make([]string, 0, len(items))
		seen := map[string]bool{}
		for i, it := range items {
			var s string
			if json.Unmarshal(it, &s) != nil {
				bad = addBad(bad, i, "must be a string")
				continue
			}
			if k.checkItem != nil {
				if cerr := k.checkItem(s); cerr != nil {
					bad = addBad(bad, i, cerr.Error())
					continue
				}
			}
			if !seen[s] {
				seen[s] = true
				list = append(list, s)
			}
		}
		value = list
	case TypeStringMap:
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m == nil {
			return nil, nil, typeErr("an object of strings")
		}
		out := make(map[string]string, len(m))
		for name, rv := range m {
			var s string
			if json.Unmarshal(rv, &s) != nil {
				// Numbers and booleans are accepted as their text, as
				// environment values usually are.
				var n json.Number
				var b bool
				switch {
				case json.Unmarshal(rv, &b) == nil:
					s = fmt.Sprint(b)
				case json.Unmarshal(rv, &n) == nil:
					s = n.String()
				default:
					return nil, nil, fmt.Errorf("the value of %q must be a string", name)
				}
			}
			out[name] = s
		}
		value = out
	case TypeObject:
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m == nil {
			return nil, nil, typeErr("an object")
		}
		var buf bytes.Buffer
		if json.Compact(&buf, raw) != nil {
			return nil, nil, typeErr("an object")
		}
		value = json.RawMessage(buf.Bytes())
	default:
		return nil, nil, fmt.Errorf("unsupported key type %s", k.Type)
	}
	if k.check != nil {
		if cerr := k.check(value); cerr != nil {
			return nil, nil, cerr
		}
	}
	return value, bad, nil
}

func addBad(m map[int]string, i int, msg string) map[int]string {
	if m == nil {
		m = map[int]string{}
	}
	m[i] = msg
	return m
}
