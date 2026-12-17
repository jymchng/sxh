package hooks

import (
	"fmt"
	"regexp"
	"strings"
)

// Plugin options in hooks, as Claude Code 2.1.351 runs them (capture
// cc-2.1.351/r2-plugopts/hooks-skills.txt): a plugin hook's environment
// has $CLAUDE_PLUGIN_OPTION_<KEY> (and sxh's $SXH_PLUGIN_OPTION_<KEY>)
// for each saved option; an exec-form command gets ${user_config.KEY}
// replaced, and fails when an option it names has no saved value; a
// shell-form command that names one fails (the value would be re-parsed
// by the shell). A failure is exit status 1 with "Failed to run: …" on
// stderr.

var userConfigRef = regexp.MustCompile(`\$\{user_config\.([^}]+)\}`)

// UnsetOptionMessage is Claude Code's text for a ${user_config.KEY}
// without a value.
func UnsetOptionMessage(key string) string {
	return fmt.Sprintf("Plugin option %q isn't set. Open /plugin manage to configure it, or check that the plugin's userConfig schema declares %q.", key, key)
}

// pluginID is the plugin's id as Claude Code names it in messages.
func (h Hook) pluginID() string {
	if h.PluginMarketplace != "" {
		return h.Plugin + "@" + h.PluginMarketplace
	}
	return h.Plugin + "@inline"
}

// optionRefusal is why a plugin command hook cannot run ("" = it can).
func (h Hook) optionRefusal() string {
	if h.Plugin == "" {
		return ""
	}
	if len(h.Args) == 0 {
		if strings.Contains(h.Command, "${user_config.") {
			return "Hook from plugin " + h.pluginID() + " references ${user_config.*} in a shell-form command. The substituted value would be re-parsed by the shell. Use exec form instead — {\"command\": \"<executable>\", \"args\": [\"${user_config.KEY}\", ...]} — or read $CLAUDE_PLUGIN_OPTION_<KEY> from the hook's environment. Command: " + h.Command
		}
		return ""
	}
	for _, s := range append([]string{h.Command}, h.Args...) {
		for _, m := range userConfigRef.FindAllStringSubmatch(s, -1) {
			if v := h.Options[m[1]]; v == "" {
				return UnsetOptionMessage(m[1])
			}
		}
	}
	return ""
}

// substOptions replaces ${user_config.KEY} in an exec-form element.
func substOptions(s string, h Hook) string {
	if h.Plugin == "" || !strings.Contains(s, "${user_config.") {
		return s
	}
	return userConfigRef.ReplaceAllStringFunc(s, func(m string) string {
		return h.Options[m[len("${user_config."):len(m)-1]]
	})
}

// optionEnv is the plugin options' environment of a hook.
func optionEnv(h Hook) []string {
	var out []string
	for k, v := range h.Options {
		name := strings.ToUpper(k)
		out = append(out, "CLAUDE_PLUGIN_OPTION_"+name+"="+v, "SXH_PLUGIN_OPTION_"+name+"="+v)
	}
	return out
}
