package nouns

import (
	"errors"
	"fmt"
	"os"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.env: the daemon process's environment, which every Bash child, MCP
// server and $.process command started after inherits. A name is read
// off the module's source: one it does not spell as a string literal is
// refused.
func init() {
	host.RegisterNoun(host.NounFunc{N: "env", M: []host.Method{
		{Name: "get", Event: host.EventSame, Input: envInput("get"), Call: envGet},
		{Name: "set", Event: host.EventSame, Input: envInput("set"), Call: envSet},
	}})
	host.RegisterEvent(host.EventSpec{Name: "env.get", Kind: host.OpEvent, Pinned: []string{"name"}})
	host.RegisterEvent(host.EventSpec{Name: "env.set", Kind: host.OpEvent, Pinned: []string{"name"}})
}

// launchOnly are names that take effect only when the program starts:
// setting them later would mislead, so set answers { deny }.
var launchOnly = map[string]bool{
	"CLAUDE_CONFIG_DIR": true, "SXH_CONFIG_DIR": true, "SXH_HOME": true, "HOME": true,
	"CLAUDE_CODE_PLUGIN_DIRS": true, "SXH_PLUGIN_DIRS": true, "CLAUDE_CODE_HOOKS_SAME_THREAD": true,
	"SXH_HOOKS_SAME_THREAD": true, "CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS": true, "SXH_HOOK_HEARTBEAT_INTERVAL_MS": true,
}

func envInput(kind string) func(c *host.Call) (host.Value, error) {
	return func(c *host.Call) (host.Value, error) {
		name, ok := c.Arg(0).(string)
		if !ok || name == "" {
			return nil, errors.New("takes the variable's name as a string literal")
		}
		if r := c.Report(); r != nil {
			list := r.EnvReads
			if kind == "set" {
				list = r.EnvWrites
			}
			spelled := false
			for _, n := range list {
				spelled = spelled || n == name
			}
			if !spelled {
				return nil, fmt.Errorf("%q is a name the module does not spell: $.env.%s takes its name as a string literal", name, kind)
			}
		}
		e := jsrt.NewObject("name", name)
		if kind == "set" {
			switch v := c.Arg(1).(type) {
			case string:
				e.Set("value", v)
			case jsrt.Undefined, nil:
			default:
				return nil, errors.New("value is a string, or undefined to unset")
			}
		}
		return e, nil
	}
}

func envGet(c *host.Call) (host.Value, error) {
	v, ok := os.LookupEnv(jsrt.StringField(c.Input, "name"))
	if !ok {
		return jsrt.Undefined{}, nil
	}
	return v, nil
}

func envSet(c *host.Call) (host.Value, error) {
	name := jsrt.StringField(c.Input, "name")
	if launchOnly[name] {
		return jsrt.NewObject("deny", name+" is read once, when the program starts; setting it now changes nothing"), nil
	}
	var err error
	if v, ok := jsrt.Field(c.Input, "value"); ok {
		if s, isStr := v.(string); isStr {
			err = os.Setenv(name, s)
		} else {
			err = os.Unsetenv(name)
		}
	} else {
		err = os.Unsetenv(name)
	}
	if err != nil {
		return jsrt.NewObject("deny", err.Error()), nil
	}
	return jsrt.NewObject(), nil
}
