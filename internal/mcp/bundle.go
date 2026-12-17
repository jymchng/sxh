package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// Bundle is an MCP server a plugin ships as an MCPB (.mcpb, formerly
// .dxt) archive: the manifest's server.mcp_config, unpacked in Dir,
// with the manifest's user_config fields. Its definition is generated
// with the saved option values (Claude Code 2.1.351: settings
// pluginConfigs["<plugin id>"].mcpServers["<server>"]), defaults filled
// in (capture cc-2.1.351/r2-gaps-b/mcpb-plugin-no-args.txt).
type Bundle struct {
	// Source is the path or URL as the plugin wrote it.
	Source string
	// Dir is the folder the archive was unpacked in (${__dirname}).
	Dir string
	// Server is the manifest's name: the server's name in the plugin.
	Server string
	// Command, Args and Env are server.mcp_config, the platform's
	// override merged in; Args may be absent (D349-27).
	Command string
	Args    []string
	Env     map[string]string
	// Fields are the manifest's user_config, by key; Order is their
	// keys in the manifest's order (the configure dialog's rows).
	Fields map[string]BundleField
	Order  []string
}

// BundleField is one user_config field of an MCPB manifest.
type BundleField struct {
	Type        string          `json:"type"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Required    bool            `json:"required"`
	Sensitive   bool            `json:"sensitive"`
	Multiple    bool            `json:"multiple"`
	Default     json.RawMessage `json:"default"`
	Min         *float64        `json:"min,omitempty"`
	Max         *float64        `json:"max,omitempty"`
	Options     []string        `json:"options,omitempty"`
}

// BundleManifest is the part of an MCPB manifest.json the loader reads.
type BundleManifest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Author  struct {
		Name string `json:"name"`
	} `json:"author"`
	Server *struct {
		Type       string           `json:"type"`
		EntryPoint string           `json:"entry_point"`
		MCPConfig  *bundleMCPConfig `json:"mcp_config"`
	} `json:"server"`
	UserConfig map[string]BundleField `json:"user_config"`
}

type bundleMCPConfig struct {
	Command           string                     `json:"command"`
	Args              []string                   `json:"args"`
	Env               map[string]string          `json:"env"`
	PlatformOverrides map[string]bundleMCPConfig `json:"platform_overrides"`
}

// ErrNoBundleServer is Claude Code's refusal of a manifest without
// server.mcp_config.
var ErrNoBundleServer = fmt.Errorf("MCPB manifest does not define a server configuration")

// NewBundle reads the manifest of a bundle unpacked in dir.
func NewBundle(source, dir string, raw []byte) (*Bundle, error) {
	var m BundleManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("Invalid manifest: Invalid JSON in manifest.json: %v", err)
	}
	if m.Server == nil || m.Server.MCPConfig == nil || m.Server.MCPConfig.Command == "" {
		return nil, ErrNoBundleServer
	}
	if m.Name == "" {
		return nil, fmt.Errorf("MCPB manifest invalid at name: Required")
	}
	c := *m.Server.MCPConfig
	if o, ok := c.PlatformOverrides[bundlePlatform()]; ok {
		if o.Command != "" {
			c.Command = o.Command
		}
		if o.Args != nil {
			c.Args = o.Args
		}
		if o.Env != nil {
			env := map[string]string{}
			for k, v := range c.Env {
				env[k] = v
			}
			for k, v := range o.Env {
				env[k] = v
			}
			c.Env = env
		}
	}
	var order struct {
		UserConfig json.RawMessage `json:"user_config"`
	}
	_ = json.Unmarshal(raw, &order)
	return &Bundle{Source: source, Dir: dir, Server: m.Name, Command: c.Command, Args: c.Args, Env: c.Env, Fields: m.UserConfig, Order: ObjectKeys(order.UserConfig)}, nil
}

// ObjectKeys is the keys of a JSON object in their order (nil when raw
// is not an object).
func ObjectKeys(raw []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return keys
		}
		k, _ := t.(string)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return keys
		}
		keys = append(keys, k)
	}
	return keys
}

// bundlePlatform is the platform_overrides key of this system (MCPB
// uses Node's process.platform names).
func bundlePlatform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

var bundleVarRE = regexp.MustCompile(`\$\{([^}]+)\}`)

// Config generates the server's definition from the saved option
// values; missing names the required fields without a value or a
// default (the server is then not started).
func (b *Bundle) Config(values map[string]any) (srv config.MCPServer, missing []string) {
	opts := map[string]any{}
	keys := make([]string, 0, len(b.Fields))
	for k := range b.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f := b.Fields[k]
		v, ok := values[k]
		if (!ok || v == nil) && len(f.Default) > 0 {
			ok = json.Unmarshal(f.Default, &v) == nil && v != nil
		}
		if !ok || v == nil || v == "" {
			if f.Required {
				missing = append(missing, k)
			}
			continue
		}
		opts[k] = v
	}
	home, _ := os.UserHomeDir()
	str := func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case []any:
			parts := make([]string, 0, len(x))
			for _, e := range x {
				parts = append(parts, fmt.Sprint(e))
			}
			return strings.Join(parts, ",")
		case float64:
			return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%f", x), "0"), ".")
		}
		return fmt.Sprint(v)
	}
	subst := func(s string) string {
		return bundleVarRE.ReplaceAllStringFunc(s, func(m string) string {
			name := m[2 : len(m)-1]
			switch name {
			case "__dirname":
				return b.Dir
			case "HOME":
				return home
			case "DESKTOP":
				return filepath.Join(home, "Desktop")
			case "DOCUMENTS":
				return filepath.Join(home, "Documents")
			case "DOWNLOADS":
				return filepath.Join(home, "Downloads")
			case "pathSeparator", "/":
				return string(filepath.Separator)
			}
			if k, ok := strings.CutPrefix(name, "user_config."); ok {
				if v, ok := opts[k]; ok {
					return str(v)
				}
				return ""
			}
			return m
		})
	}
	srv.Type = "stdio"
	srv.Command = subst(b.Command)
	// A manifest without args starts the command with none (Claude Code
	// 2.1.349 fixed its failure to start, D349-27).
	srv.Args = []string{}
	for _, a := range b.Args {
		// An argument that is only a multiple field's reference becomes
		// one argument per value.
		if m := bundleVarRE.FindStringSubmatch(a); m != nil && m[0] == a {
			if k, ok := strings.CutPrefix(m[1], "user_config."); ok {
				if list, ok := opts[k].([]any); ok {
					for _, e := range list {
						srv.Args = append(srv.Args, fmt.Sprint(e))
					}
					continue
				}
			}
		}
		srv.Args = append(srv.Args, subst(a))
	}
	if len(b.Env) > 0 {
		srv.Env = map[string]string{}
		for k, v := range b.Env {
			srv.Env[k] = subst(v)
		}
	}
	return srv, missing
}
