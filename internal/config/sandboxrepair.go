package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Invalid "sandbox" values in managed settings (Claude Code 2.1.345,
// breaking: "managed sandbox settings that hold an invalid value:
// they're no longer ignored, and can restrict commands or stop startup.
// claude doctor lists most such values").
//
// A settings file with a schema error is skipped whole. For the managed
// files that rule let a typo loosen the policy: {"sandbox": {"enabled":
// "yes"}} left the sandbox off. So the "sandbox" object of a managed
// source is read value by value instead, as Claude Code 2.1.346 reads
// it (measured on the live binary with --managed-settings and `claude
// doctor`, docs/cc-parity/captures/cc-2.1.346/managed-sandbox-invalid/):
//
//   - an invalid switch takes its restrictive value (enabled: true,
//     allowUnsandboxedCommands: false, network.strictAllowlist: true, …;
//     sandboxLocks);
//   - failIfUnavailable is ignored, "not treated as true";
//   - an invalid list, number, record, path or object is ignored, and an
//     invalid element of a list is dropped alone;
//   - a member that should be an object and is not (sandbox, network,
//     filesystem) gives every switch below it its restrictive value;
//   - credentials degrade to their fail-closed reading (preset
//     "standard").
//
// Each repair is reported as a warning with Claude Code's words; the
// rest of the file is in effect. With enabled read as true and
// failIfUnavailable set, a machine without a working sandbox refuses
// shell commands (docs/protocol/sandbox.md): that is "stop startup".

// sandboxLocks are the switches of the sandbox object with their
// restrictive values, in Claude Code's order, by object ("" is sandbox
// itself).
var sandboxLocks = map[string][]sandboxLock{
	"": {
		{"enabled", true}, {"autoAllowBashIfSandboxed", false}, {"allowUnsandboxedCommands", false},
		{"enableWeakerNestedSandbox", false}, {"allowNestedUserNamespaces", false}, {"allowNewRepositories", false},
		{"enableWeakerNetworkIsolation", false}, {"allowAppleEvents", false}, {"allowManagedExcludedCommandsOnly", true},
	},
	"network": {
		{"strictAllowlist", true}, {"allowManagedDomainsOnly", true}, {"allowAllUnixSockets", false}, {"allowLocalBinding", false},
	},
	"filesystem": {{"allowManagedReadPathsOnly", true}, {"disabled", false}},
}

type sandboxLock struct {
	name  string
	value bool
}

// sandboxLists, sandboxNumbers and sandboxPaths are the other members,
// by object.
var (
	sandboxLists = map[string][]string{
		"":           {"excludedCommands"},
		"network":    {"allowedDomains", "deniedDomains", "allowUnixSockets", "allowMachLookup"},
		"filesystem": {"allowWrite", "denyWrite", "denyRead", "allowRead"},
	}
	sandboxNumbers = map[string][]string{"network": {"httpProxyPort", "socksProxyPort"}}
	sandboxPathKey = []string{"bwrapPath", "socatPath"}
)

// sandboxRootLocks is what a "sandbox" that is not an object locks, as
// Claude Code names it (enabled is not among them: such a value turns
// nothing on).
var sandboxRootLocks = []string{
	"autoAllowBashIfSandboxed", "allowUnsandboxedCommands", "network", "filesystem", "credentials", "windows",
	"enableWeakerNestedSandbox", "allowNestedUserNamespaces", "allowNewRepositories", "enableWeakerNetworkIsolation",
	"allowAppleEvents", "allowManagedExcludedCommandsOnly",
}

// sandboxGrants names, by object, the lists that restrict and the lists
// that grant (Claude Code 2.1.337 `Tp`): when a restricting list cannot
// be read, or loses an entry, the granting lists of the same object are
// withheld, so a typo in a deny list never leaves the allow list
// standing alone.
var sandboxGrants = map[string]GrantBlock{
	"network":    {Restrictions: []string{"deniedDomains"}, Grants: []string{"allowedDomains"}, OnEntryDrop: true},
	"filesystem": {Restrictions: []string{"denyWrite", "denyRead", "deny"}, Grants: []string{"allowWrite", "allowRead", "allow"}, OnEntryDrop: true},
}

// GrantBlock is one object of the managed settings whose granting
// members depend on its restricting members.
type GrantBlock struct {
	Restrictions, Grants []string
	// OnEntryDrop: a restricting list that lost an entry withholds too.
	OnEntryDrop bool
}

// WithheldBecause names the restricting members that could not be read
// as Claude Code does ("\"deny\" and an entry of \"ask\""); "" when
// none.
func (b GrantBlock) WithheldBecause(state map[string]string) string {
	var why []string
	for _, r := range b.Restrictions {
		switch state[r] {
		case "unreadable":
			why = append(why, `"`+r+`"`)
		case "trimmed":
			if b.OnEntryDrop {
				why = append(why, `an entry of "`+r+`"`)
			}
		}
	}
	return strings.Join(why, " and ")
}

func withholdGrants(at string, m map[string]any, b GrantBlock, state map[string]string, add func(path, format string, args ...any)) {
	why := b.WithheldBecause(state)
	if why == "" {
		return
	}
	for _, g := range b.Grants {
		if _, has := m[g]; !has {
			continue
		}
		delete(m, g)
		add(at+"."+g, `"%s" was withheld because %s in the same block could not be read; it takes effect again once that is fixed.`, g, why)
	}
}

// SandboxRepair is one repaired value: its path and Claude Code's
// message.
type SandboxRepair struct{ Path, Message string }

// lockedObject is an object with every switch at its restrictive value.
func lockedObject(obj string) map[string]any {
	out := map[string]any{}
	for _, l := range sandboxLocks[obj] {
		if obj == "" && l.name == "enabled" {
			continue
		}
		out[l.name] = l.value
	}
	return out
}

func lockNames(obj string) string {
	var names []string
	for _, l := range sandboxLocks[obj] {
		names = append(names, l.name)
	}
	return strings.Join(names, ", ")
}

// RepairManagedSandbox reads the "sandbox" member of a managed settings
// document value by value. It changes top in place and returns what it
// repaired; onlyFailClosed is true when nothing of the object could be
// applied as written and the document holds no other key.
func RepairManagedSandbox(top map[string]any) (repairs []SandboxRepair, onlyFailClosed bool) {
	raw, has := top[KeySandbox]
	if !has || raw == nil {
		return nil, false
	}
	add := func(path, format string, args ...any) {
		repairs = append(repairs, SandboxRepair{path, fmt.Sprintf(format, args...)})
	}
	sb, isObj := raw.(map[string]any)
	if !isObj {
		add(KeySandbox, `"sandbox" was present but not an object; treating its locks as their restrictive values (%s) until it is fixed.`, strings.Join(sandboxRootLocks, ", "))
		locked := lockedObject("")
		locked["network"] = lockedObject("network")
		locked["filesystem"] = lockedObject("filesystem")
		locked["credentials"] = map[string]any{"preset": "standard"}
		top[KeySandbox] = locked
		return repairs, len(top) == 1
	}
	applied := 0 // members applied as written
	object := func(obj string, m map[string]any) {
		at := KeySandbox
		if obj != "" {
			at += "." + obj
		}
		state := map[string]string{} // list -> "unreadable" | "trimmed"
		defer func() { withholdGrants(at, m, sandboxGrants[obj], state, add) }()
		for _, l := range sandboxLocks[obj] {
			v, has := m[l.name]
			if !has {
				continue
			}
			if _, isBool := v.(bool); isBool {
				applied++
				continue
			}
			m[l.name] = l.value
			add(at+"."+l.name, `"%s" was present but invalid (expected boolean); treating it as %t, its restrictive value, until it is fixed.`, l.name, l.value)
		}
		for _, name := range sandboxLists[obj] {
			v, has := m[name]
			if !has {
				continue
			}
			list, isList := v.([]any)
			if !isList {
				delete(m, name)
				state[name] = "unreadable"
				add(at+"."+name, `"%s" was present but invalid (expected array) and was ignored; it cannot take effect until it is fixed.`, name)
				continue
			}
			kept := make([]any, 0, len(list))
			for i, e := range list {
				if _, isStr := e.(string); isStr {
					kept = append(kept, e)
					continue
				}
				add(fmt.Sprintf("%s.%s[%d]", at, name, i), "Invalid entry was ignored (expected string); it cannot take effect until it is fixed.")
			}
			if len(kept) == len(list) {
				applied++
			} else {
				state[name] = "trimmed"
			}
			m[name] = kept
		}
		if list, isList := m["deny"].([]any); isList && obj == "filesystem" {
			// An entry that names no path (Claude Code 2.1.354, live:
			// captures sandbox-allow-deny, mg2 and mg3). It counts them
			// from 1. The other forms are RepairSandboxAsk's.
			_, problems := ParseSandboxDeny(list)
			bad := map[int]bool{}
			for _, p := range problems {
				if p.Pathless {
					bad[p.Index] = true
				}
			}
			kept := make([]any, 0, len(list))
			for i, e := range list {
				if !bad[i] {
					kept = append(kept, e)
					continue
				}
				why := "failed validation"
				if _, isObj := e.(map[string]any); isObj {
					why = "nested value: failed validation"
				}
				add(fmt.Sprintf("%s.deny[%d]", at, i+1), "Invalid entry was ignored (%s); it cannot take effect until it is fixed.", why)
				state["deny"] = "trimmed"
			}
			m["deny"] = kept
		}
		for _, name := range sandboxNumbers[obj] {
			v, has := m[name]
			if !has {
				continue
			}
			if _, isNum := v.(json.Number); isNum {
				applied++
				continue
			}
			delete(m, name)
			add(at+"."+name, `"%s" was present but invalid (expected number) and was ignored; it cannot take effect until it is fixed.`, name)
		}
	}
	object("", sb)
	if v, has := sb["failIfUnavailable"]; has {
		if _, isBool := v.(bool); isBool {
			applied++
		} else {
			delete(sb, "failIfUnavailable")
			add("sandbox.failIfUnavailable", `"failIfUnavailable" was present but invalid (expected boolean) and was ignored, not treated as true; it cannot take effect until it is fixed.`)
		}
	}
	for _, obj := range []string{"network", "filesystem"} {
		v, has := sb[obj]
		if !has {
			continue
		}
		m, isObj := v.(map[string]any)
		if !isObj {
			sb[obj] = lockedObject(obj)
			add(KeySandbox+"."+obj, `"%s" was present but not an object; treating its locks as their restrictive values (%s) until it is fixed.`, obj, lockNames(obj))
			continue
		}
		object(obj, m)
	}
	if net, isObj := sb["network"].(map[string]any); isObj {
		if v, has := net["tlsTerminate"]; has {
			switch why := tlsTerminateProblem(v); why {
			case "":
				applied++
			default:
				delete(net, "tlsTerminate")
				add("sandbox.network.tlsTerminate", `"tlsTerminate" was present but invalid (%s) and was ignored; it cannot take effect until it is fixed.`, why)
			}
		}
	}
	if v, has := sb["credentials"]; has {
		if repairCredentials(sb, v, add) {
			applied++
		}
	}
	if v, has := sb["windows"]; has {
		switch w := v.(type) {
		case map[string]any:
			if b, has := w["backend"]; has && b != "sandboxuser" && b != "mxc" {
				w["backend"] = "sandboxuser"
				add("sandbox.windows.backend", `"backend" was present but invalid (expected "sandboxuser" or "mxc"); treating it as "sandboxuser", its restrictive value, until it is fixed.`)
			} else {
				applied++
			}
		default:
			sb["windows"] = map[string]any{"backend": "sandboxuser"}
			add("sandbox.windows", `"windows" was present but not an object; treating its locks as their restrictive values (backend) until it is fixed.`)
		}
	}
	if v, has := sb["ignoreViolations"]; has {
		why := ""
		if rec, isObj := v.(map[string]any); !isObj {
			why = "expected record"
		} else {
			for _, k := range sortedNames(rec) {
				list, isList := rec[k].([]any)
				if !isList {
					why = "nested value: expected array"
					break
				}
				for _, e := range list {
					if _, isStr := e.(string); !isStr {
						why = "nested value: expected string"
					}
				}
			}
		}
		if why == "" {
			applied++
		} else {
			delete(sb, "ignoreViolations")
			add("sandbox.ignoreViolations", `"ignoreViolations" was present but invalid (%s) and was ignored; it cannot take effect until it is fixed.`, why)
		}
	}
	if v, has := sb["ripgrep"]; has {
		why := ""
		if rg, isObj := v.(map[string]any); !isObj {
			why = "expected object"
		} else {
			if _, isStr := rg["command"].(string); !isStr {
				why = "nested value: expected string"
			}
			if args, has := rg["args"]; has {
				list, isList := args.([]any)
				if !isList {
					why = "nested value: expected array"
				}
				for _, e := range list {
					if _, isStr := e.(string); !isStr {
						why = "nested value: expected string"
					}
				}
			}
		}
		if why == "" {
			applied++
		} else {
			delete(sb, "ripgrep")
			add("sandbox.ripgrep", `"ripgrep" was present but invalid (%s) and was ignored; it cannot take effect until it is fixed.`, why)
		}
	}
	for _, name := range sandboxPathKey {
		v, has := sb[name]
		if !has {
			continue
		}
		if s, isStr := v.(string); isStr && s != "" {
			applied++
			continue
		}
		delete(sb, name)
		add("sandbox."+name, `"%s" was present but invalid (failed validation) and was ignored; it cannot take effect until it is fixed.`, name)
	}
	return repairs, len(repairs) > 0 && applied == 0 && len(top) == 1
}

// tlsTerminateProblem says why a network.tlsTerminate value is invalid
// ("" when it is valid).
func tlsTerminateProblem(v any) string {
	m, isObj := v.(map[string]any)
	if !isObj {
		return "expected object"
	}
	for _, k := range []string{"caCertPath", "caKeyPath"} {
		if e, has := m[k]; has {
			if s, isStr := e.(string); !isStr || s == "" {
				return "nested value: failed validation"
			}
		}
	}
	return ""
}

// repairCredentials reads sandbox.credentials member by member. It
// reports whether everything in it applied as written.
func repairCredentials(sb map[string]any, v any, add func(path, format string, args ...any)) bool {
	const at = "sandbox.credentials"
	c, isObj := v.(map[string]any)
	if !isObj {
		sb["credentials"] = map[string]any{"preset": "standard"}
		add(at, `Failed schema validation. The credentials block was degraded to a fail-closed skeleton (all-deny sigv4, implicit AWS auto-pairing suppressed, no masking, preset "standard") until it is fixed.`)
		return false
	}
	ok := true
	if p, has := c["preset"]; has && p != "standard" && p != "none" {
		c["preset"] = "standard"
		add(at+".preset", `Invalid value. "preset" was read as "standard". Sandboxed commands cannot read the known credential stores until it is fixed.`)
		ok = false
	}
	entries := func(name, key string) {
		v, has := c[name]
		if !has {
			return
		}
		list, isList := v.([]any)
		if !isList {
			delete(c, name)
			add(at+"."+name, `Invalid value. "%s" was ignored; these credential entries are NOT protected until it is fixed.`, name)
			ok = false
			return
		}
		kept := make([]any, 0, len(list))
		for _, e := range list {
			m, isObj := e.(map[string]any)
			_, named := m[key].(string)
			if isObj && named && (m["mode"] == "deny" || m["mode"] == "mask") {
				kept = append(kept, e)
				continue
			}
			add(at+"."+name+"[]", "Invalid entry was ignored: failed validation. This credential is NOT protected until the entry is fixed.")
			ok = false
		}
		c[name] = kept
	}
	entries("files", "path")
	entries("envVars", "name")
	if v, has := c["allowPlaintextInject"]; has {
		if _, isBool := v.(bool); !isBool {
			c["allowPlaintextInject"] = false
			add(at+".allowPlaintextInject", `Invalid value. "allowPlaintextInject" was degraded to an explicit false; plaintext credential injection stays disabled (lower-precedence values cannot enable it) until it is fixed.`)
			ok = false
		}
	}
	if v, has := c["awsPairs"]; has {
		list, isList := v.([]any)
		if !isList {
			// sxh re-signs nothing, so the suppressor pairs Claude Code
			// keeps have no counterpart: the member is left out.
			delete(c, "awsPairs")
			add(at+".awsPairs", `Invalid value. "awsPairs" was degraded to non-functional suppressor pair(s); implicit AWS auto-pairing stays suppressed but nothing re-signs until it is fixed.`)
			ok = false
		} else {
			kept := make([]any, 0, len(list))
			for _, e := range list {
				m, isObj := e.(map[string]any)
				_, a := m["accessKeyIdVar"].(string)
				_, s := m["secretAccessKeyVar"].(string)
				_, hasT := m["sessionTokenVar"]
				_, t := m["sessionTokenVar"].(string)
				if isObj && a && s && (!hasT || t) {
					kept = append(kept, e)
					continue
				}
				add(at+".awsPairs[]", "Invalid pair was ignored: failed validation. SigV4 re-signing stays unconfigured for this pair until it is fixed.")
				ok = false
			}
			c["awsPairs"] = kept
		}
	}
	if v, has := c["sigv4"]; has {
		shapes := []string{"streaming", "presigned", "sigv4a"}
		m, isObj := v.(map[string]any)
		if !isObj {
			deny := map[string]any{}
			for _, s := range shapes {
				deny[s] = "deny"
			}
			c["sigv4"] = deny
			add(at+".sigv4", `Invalid value. "sigv4" was degraded to an all-deny block (all shapes stay denied, and lower-precedence sigv4 values cannot take effect) until it is fixed.`)
			ok = false
		} else {
			for _, s := range shapes {
				if e, has := m[s]; has && e != "deny" && e != "passthrough" {
					m[s] = "deny"
					add(at+".sigv4."+s, `Invalid value. "%s" was degraded to an explicit deny; this SigV4 request shape stays denied until it is fixed.`, s)
					ok = false
				}
			}
		}
	}
	return ok
}

// SandboxFailClosedNote is the line Claude Code's doctor adds below the
// repairs of a managed source that holds nothing else.
const SandboxFailClosedNote = `"sandbox" holds nothing that could be applied as written and is this source's only policy content; its fail-closed reading binds (beside a lower managed settings source's policy, when one supplies it) until it is fixed.`

func sortedNames(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// repairManagedDoc applies RepairManagedSandbox to a managed settings
// document as the daemon reads it: the repaired document, or doc itself
// when nothing was repaired (or it is not an object).
func repairManagedDoc(doc json.RawMessage) (json.RawMessage, []SandboxRepair) {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var top map[string]any
	if dec.Decode(&top) != nil || top == nil {
		return doc, nil
	}
	repairs, _ := RepairManagedSandbox(top)
	if len(repairs) == 0 {
		return doc, nil
	}
	out, err := json.Marshal(top)
	if err != nil {
		return doc, nil
	}
	return out, repairs
}
