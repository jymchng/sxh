package config

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// config.json, the daemon configuration file of sxh up to 0.1.27, is not
// read any more and nothing converts it: its content is written by hand
// into the settings files (docs/configuration.md, "Coming from
// config.json"). What is left here is the courtesy of saying so: a
// settings file that still carries a config.json section is refused with
// the place the section has now, instead of being silently ignored.

// formerSections maps the top-level keys only config.json had to where
// their content goes.
var formerSections = map[string]string{
	"data_dir": "daemon.dataDir", "shutdown_timeout": "daemon.shutdownTimeout",
	"database": "daemon.database", "socket": "daemon.socket", "http": "daemon.http",
	"actor": "daemon.actor", "workers": "daemon.workers", "tools": "daemon.tools",
	"log": "daemon.log", "auth": "daemon.auth",
	"mcp": "daemon.mcp (servers: mcpServers in ~/.sxh.json)", "agents": "daemon.agents",
	"workspace": "daemon.workspace", "debug": "daemon.debug", "history": "daemon.history",
	"instructions": "daemon.instructions", "memory": "daemon.memory",
	"extensions": "daemon.extensions", "processes": "daemon.processes",
	"monitors": "daemon.monitors", "schedules": "daemon.schedules", "goals": "daemon.goals",
	"network": "daemon.network", "web": "daemon.web",
}

// formerKeys lists, per top-level key both formats have, the nested keys
// only config.json had.
var formerKeys = map[string]map[string]string{
	"providers": {
		"registry": "providers.<name> (one entry per provider, directly under providers)",
		"default":  `model ("<provider>/<model>")`,
	},
	"permissions": {
		"default_effect": "daemon.permissions.defaultEffect", "rules": "daemon.permissions.rules",
		"default_mode": "permissions.defaultMode", "allow_bypass": "daemon.permissions.allowBypass",
		"interaction_timeout": "daemon.permissions.interactionTimeout",
	},
	"sandbox": {
		"fail_if_unavailable": "sandbox.failIfUnavailable", "auto_allow": "sandbox.autoAllowBashIfSandboxed",
		"allow_unsandboxed_commands": "sandbox.allowUnsandboxedCommands", "excluded_commands": "sandbox.excludedCommands",
		"bwrap_path": "sandbox.bwrapPath",
	},
	"worktree": {"base_ref": "daemon.worktree.baseRef"},
	// artifacts is also a settings key (publishDir, baseUrl): only
	// config.json's keys are refused.
	"artifacts": {"dir": "daemon.artifacts.dir", "max_bytes": "daemon.artifacts.maxBytes"},
}

// formerGuide is where the hand conversion is described.
const formerGuide = `docs/configuration.md, "Coming from config.json"`

// FormerFlagMessage answers the --config flag sxh and sxh-daemon had.
const FormerFlagMessage = "--config is gone with config.json: name a settings file with --settings (sxh-daemon, sxh daemon start) or --daemon-settings (sxh); " + formerGuide

// checkFormerKeys refuses a settings document that carries config.json
// sections.
func checkFormerKeys(top map[string]json.RawMessage) error {
	for k, v := range top {
		if to, ok := formerSections[k]; ok {
			return fmt.Errorf("%s: this is a key of config.json, which sxh no longer reads; in a settings file it is %s (%s)", k, to, formerGuide)
		}
		nested, ok := formerKeys[k]
		if !ok {
			continue
		}
		_, obj, err := orderedObject(v)
		if err != nil {
			continue
		}
		for name, to := range nested {
			val, has := obj[name]
			if !has {
				continue
			}
			if k == "providers" {
				// A provider may be called "default" or "registry": only
				// config.json's shapes are refused.
				var s string
				isString := json.Unmarshal(val, &s) == nil
				if name == "default" && !isString {
					continue
				}
				if name == "registry" && looksLikeProvider(val) {
					continue
				}
			}
			return fmt.Errorf("%s.%s: this is a key of config.json, which sxh no longer reads; in a settings file it is %s (%s)", k, name, to, formerGuide)
		}
	}
	return nil
}

// looksLikeProvider reports whether a JSON object is a provider entry
// (it has a string "type").
func looksLikeProvider(raw json.RawMessage) bool {
	var p struct {
		Type *string `json:"type"`
	}
	return json.Unmarshal(raw, &p) == nil && p.Type != nil
}

func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// object builds a JSON object keeping insertion order.
type object struct {
	keys   []string
	values map[string]json.RawMessage
	subs   map[string]*object
}

func newObject() *object {
	return &object{values: map[string]json.RawMessage{}, subs: map[string]*object{}}
}

func (o *object) set(key string, v json.RawMessage) {
	if _, ok := o.values[key]; !ok {
		if _, sub := o.subs[key]; !sub {
			o.keys = append(o.keys, key)
		}
	}
	delete(o.subs, key)
	o.values[key] = v
}

// sub returns the nested object at key, creating it.
func (o *object) sub(key string) *object {
	if s, ok := o.subs[key]; ok {
		return s
	}
	s := newObject()
	if cur, ok := o.values[key]; ok {
		if keys, values, err := orderedObject(cur); err == nil {
			s.keys, s.values = keys, values
		}
		delete(o.values, key)
	} else {
		o.keys = append(o.keys, key)
	}
	o.subs[key] = s
	return s
}

func (o *object) raw() json.RawMessage {
	values := make(map[string]json.RawMessage, len(o.keys))
	for _, k := range o.keys {
		if s, ok := o.subs[k]; ok {
			values[k] = s.raw()
			continue
		}
		values[k] = o.values[k]
	}
	return encodeObject(o.keys, values)
}
