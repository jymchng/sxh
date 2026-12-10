package settings

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/config"

	"github.com/sxh-io/sxh/internal/hooks"
)

// Shapes the table (schema_table.go) names, and sxh's own keys.

const uuidRE = `^[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}$`

// priceRow is one entry of modelPricing.overrides.
func priceRow() *node {
	rate := func() *node { return number().gte(0).lte(10000) }
	return obj(
		req("input", rate()), req("output", rate()), req("cacheRead", rate()),
		opt("cacheWrite5m", rate()), opt("cacheWrite1h", rate()), opt("cacheWrite", rate()),
		opt("longPrompt", obj(req("abovePromptTokens", integer().gt(0)),
			req("input", rate()), req("output", rate()), req("cacheRead", rate()),
			req("cacheWrite5m", rate()), req("cacheWrite1h", rate()))),
	)
}

// mcpServerMatch is one entry of allowedMcpServers and deniedMcpServers.
func mcpServerMatch() *node {
	return obj(
		opt("serverName", str().pattern(`^[a-zA-Z0-9_-]+$`, "")),
		opt("serverCommand", arr(str())),
		opt("serverUrl", str()),
	).checked(func(v any) string {
		m, _ := v.(map[string]any)
		n := 0
		for _, name := range []string{"serverName", "serverCommand", "serverUrl"} {
			if _, ok := m[name]; ok {
				n++
			}
		}
		if n != 1 {
			return `Entry must have exactly one of "serverName", "serverCommand", or "serverUrl"`
		}
		if cmd, ok := m["serverCommand"].([]any); ok && len(cmd) == 0 {
			return `Entry must have exactly one of "serverName", "serverCommand", or "serverUrl"`
		}
		return ""
	})
}

// hooksNode is the hooks key: sxh's hook parser decides (it takes Claude
// Code's {matcher, hooks: [{type: "command", command}]} entries and sxh's
// flat {matcher, command, timeout} ones).
func hooksNode() *node {
	return obj().pass().checked(func(v any) string {
		_, warnings, err := hooks.ParseHooksJSON(encodeJSON(v), "")
		if err != nil {
			return strings.TrimPrefix(err.Error(), "hooks: ")
		}
		if len(warnings) > 0 {
			return warnings[0]
		}
		return ""
	})
}

// pluginOption is one value of a plugin's configuration.
func pluginOption() *node {
	return union(str(), number(), boolean(), arr(str()))
}

// sxhKeys are the keys Claude Code does not have.
var sxhKeys = []*Key{
	{Name: KeyTopDefaultMode, Origin: "sxh", Sources: SourceUser | SourceManaged, Lenient: true, schema: str(),
		SourceNote:  "Honoured in the user and managed settings only.",
		Description: "The top-level spelling of permissions.defaultMode that some settings files carry. As in Claude Code 2.1.341, only \"default\" counts: interactive sessions then start in manual mode instead of auto mode."},
	{Name: KeyDefaultProf, Origin: "sxh", Sources: SourceUser | SourceManaged,
		SourceNote: "Honoured in the user and managed settings only.",
		schema: str().checked(func(v any) string {
			if s, _ := v.(string); !ValidProfileName(s) {
				return "not a profile name (lowercase letters, digits, - and _, at most 64 characters)"
			}
			return ""
		}),
		Description: "Profile of sessions that select none."},
	{Name: KeyProviders, Origin: "sxh", Sources: SourceTrusted, schema: obj().pass().checked(daemonKeyCheck(KeyProviders)),
		SourceNote:  "Daemon-level: read from the user, flag and managed settings only.",
		Description: "The model providers of the daemon, by name (docs/daemon-settings.md)."},
	{Name: KeyDaemon, Origin: "sxh", Sources: SourceTrusted, schema: obj().pass().checked(daemonKeyCheck(KeyDaemon)),
		SourceNote:  "Daemon-level: read from the user, flag and managed settings only.",
		Description: "The daemon's own configuration: data directory, socket, limits (docs/daemon-settings.md)."},
	{Name: KeyPush, Origin: "sxh", Sources: SourceTrusted,
		SourceNote: "Read from the user, flag and managed settings only.",
		schema: obj(
			opt("ntfy", obj(req("url", str().url()), req("topic", str().minLength(1)), opt("tokenEnv", envName()))),
			opt("webhook", obj(req("url", str().url()), opt("headerName", str().minLength(1)), opt("headerEnv", envName()))),
		),
		Description: "Channels of PushNotification and of \"Push when actions required\": an ntfy server and topic, a webhook URL; the token and the header value come from the environment variables tokenEnv and headerEnv name. Setting it turns PushNotification on (docs/configuration.md, \"Push notifications\")."},
	{Name: KeyArtifacts, Origin: "sxh", Sources: SourceTrusted,
		SourceNote:  "Read from the user, flag and managed settings only.",
		schema:      obj(opt("publishDir", str().minLength(1)), opt("baseUrl", str().url())),
		Description: "Where the Artifact tool publishes pages: publishDir, a directory a static web server serves at baseUrl, instead of the daemon's HTTP server (docs/configuration.md, \"Artifacts\")."},
	{Name: KeyDesignSync, Origin: "sxh", Sources: SourceTrusted,
		SourceNote:  "Read from the user, flag and managed settings only.",
		schema:      obj(opt("dir", str().minLength(1))),
		Description: "Turns on the DesignSync tool, on a local design store: dir, the folder of its design-system projects (default <data_dir>/design) (docs/configuration.md, \"DesignSync\")."},
}

// envName is the name of an environment variable.
func envName() *node {
	return str().pattern(`^[A-Za-z_][A-Za-z0-9_]*$`, "not an environment variable name")
}

// daemonKeyCheck validates sxh's daemon-level keys ("providers",
// "daemon") with the daemon's own loader (internal/config), so a file
// sxh-daemon would refuse is reported, with the loader's words, wherever
// the settings are checked (settings.get, sxh doctor, the Settings Error
// dialog).
func daemonKeyCheck(key string) func(v any) string {
	return func(v any) string {
		dir, err := os.MkdirTemp("", "sxh-settings-check-")
		if err != nil {
			return ""
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "settings.json")
		doc := encodeJSON(map[string]any{key: v})
		if os.WriteFile(path, doc, 0o600) != nil {
			return ""
		}
		_, err = config.Load(path, nil)
		if err == nil {
			return ""
		}
		msg := err.Error()
		for {
			trimmed := strings.TrimPrefix(msg, "config: ")
			trimmed = strings.TrimPrefix(trimmed, path+": ")
			if trimmed == msg {
				break
			}
			msg = trimmed
		}
		msg = strings.TrimPrefix(msg, key+".")
		msg = strings.TrimPrefix(msg, key+": ")
		return strings.ReplaceAll(msg, path, "the settings file")
	}
}
