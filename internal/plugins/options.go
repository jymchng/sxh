package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/hooks"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/mcp"
)

// Plugin options as Claude Code 2.1.351 keeps them (capture
// cc-2.1.351/r2-plugopts): the fields of plugin.json userConfig, and the
// user_config fields of a plugin's MCPB servers. Values are saved by
// `plugin install --config`, `plugin configure --values-stdin` and the
// /plugin Configure dialog: non-sensitive ones in the user settings'
// pluginConfigs["<id>"].options (an MCPB server's under
// .mcpServers["<server>"]), sensitive ones in the credential store's
// plugin secrets under "<id>" (an MCPB server's under "<id>/<server>").
// Uninstalling a plugin, or removing its marketplace, deletes both.

// OptionField is one option of a plugin (plugin.json userConfig) or of an
// MCPB server (manifest user_config).
type OptionField struct {
	// Type is string (default), number, boolean, directory or file.
	Type        string          `json:"type,omitempty"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	Required    bool            `json:"required,omitempty"`
	Sensitive   bool            `json:"sensitive,omitempty"`
	Multiple    bool            `json:"multiple,omitempty"`
	Default     json.RawMessage `json:"default,omitempty"`
	Min         *float64        `json:"min,omitempty"`
	Max         *float64        `json:"max,omitempty"`
	// Options are the only values a string field takes.
	Options []string `json:"options,omitempty"`
}

// Label is the field's title, else its key.
func (f OptionField) Label(key string) string {
	if f.Title != "" {
		return f.Title
	}
	return key
}

// OptionSchema is a set of option fields in their declared order.
type OptionSchema struct {
	Keys   []string
	Fields map[string]OptionField
}

// Empty reports a schema without fields.
func (s OptionSchema) Empty() bool { return len(s.Keys) == 0 }

// MarshalJSON writes the fields as an object in their order (the
// --json output of `plugin configure`).
func (s OptionSchema) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range s.Keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, err := json.Marshal(s.Fields[k])
		if err != nil {
			return nil, err
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// ParseOptionSchema reads a userConfig object.
func ParseOptionSchema(raw []byte) OptionSchema {
	s := OptionSchema{Fields: map[string]OptionField{}}
	var m map[string]OptionField
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
		return s
	}
	for _, k := range mcp.ObjectKeys(raw) {
		if _, ok := m[k]; ok {
			if _, dup := s.Fields[k]; !dup {
				s.Keys = append(s.Keys, k)
			}
			s.Fields[k] = m[k]
		}
	}
	return s
}

// PluginOptionSchema is the userConfig of a plugin's plugin.json.
func PluginOptionSchema(p *Plugin) OptionSchema {
	raw, err := os.ReadFile(p.ManifestPath)
	if err != nil {
		return OptionSchema{Fields: map[string]OptionField{}}
	}
	var m struct {
		UserConfig json.RawMessage `json:"userConfig"`
	}
	_ = json.Unmarshal(raw, &m)
	return ParseOptionSchema(m.UserConfig)
}

// BundleOptionSchema is the user_config of an MCPB server.
func BundleOptionSchema(b *mcp.Bundle) OptionSchema {
	s := OptionSchema{Fields: map[string]OptionField{}}
	keys := b.Order
	if len(keys) != len(b.Fields) {
		keys = keys[:0:0]
		for k := range b.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
	}
	for _, k := range keys {
		f, ok := b.Fields[k]
		if !ok {
			continue
		}
		s.Keys = append(s.Keys, k)
		s.Fields[k] = OptionField{Type: f.Type, Title: f.Title, Description: f.Description, Required: f.Required,
			Sensitive: f.Sensitive, Multiple: f.Multiple, Default: f.Default, Min: f.Min, Max: f.Max, Options: f.Options}
	}
	return s
}

// BundleServers are a plugin's MCPB servers that declare options, in
// the plugin's order.
func BundleServers(p *Plugin) []*mcp.Bundle {
	var out []*mcp.Bundle
	for _, s := range p.MCPServers {
		if s.Bundle != nil && len(s.Bundle.Fields) > 0 {
			out = append(out, s.Bundle)
		}
	}
	return out
}

// OptionID is the id a plugin's options are saved under: name@marketplace,
// or name@inline for a --plugin-dir or folder plugin.
func OptionID(p *Plugin) string {
	if p.Marketplace == "" {
		return p.Name + "@" + InlineMarketplace
	}
	return p.ID()
}

// ServerSecretsKey is the plugin secrets entry of an MCPB server's
// sensitive values.
func ServerSecretsKey(id, server string) string { return id + "/" + server }

// ---- values ----

// ParseBool is Claude Code's reading of a boolean option typed as text:
// true/false, 1/0, yes/no, on/off.
func ParseBool(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "on":
		return true, true
	case "false", "0", "no", "off":
		return false, true
	}
	return false, false
}

// OptionText is a stored value as the configure output shows it.
func OptionText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			parts = append(parts, OptionText(e))
		}
		return strings.Join(parts, ",")
	case []string:
		return strings.Join(x, ",")
	}
	return fmt.Sprint(v)
}

// ErrNotNumber and ErrNotBool are the refusals of a value typed as text.
var (
	ErrNotNumber = errors.New("is not a number")
	ErrNotBool   = errors.New("is not a boolean")
)

// maxOptionBytes is the size cap of one value.
const maxOptionBytes = 64 << 10

// Coerce turns a value typed as text into the field's type: a number,
// a boolean, a list for a multiple field (comma-separated), else the text.
func (f OptionField) Coerce(text string) (any, error) {
	switch f.Type {
	case "number":
		n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, ErrNotNumber
		}
		return n, nil
	case "boolean":
		b, ok := ParseBool(text)
		if !ok {
			return nil, ErrNotBool
		}
		return b, nil
	}
	if f.Multiple {
		var out []any
		for _, p := range strings.Split(text, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out, nil
	}
	return text, nil
}

// Check is a value's fit to its field (nil: fits): Claude Code's
// "<Title> must be at most 9".
func (f OptionField) Check(key string, v any) error {
	title := f.Label(key)
	one := func(x any) error {
		switch f.Type {
		case "number":
			n, ok := x.(float64)
			if !ok {
				return fmt.Errorf("%s must be a number", title)
			}
			if f.Min != nil && n < *f.Min {
				return fmt.Errorf("%s must be at least %s", title, OptionText(*f.Min))
			}
			if f.Max != nil && n > *f.Max {
				return fmt.Errorf("%s must be at most %s", title, OptionText(*f.Max))
			}
		case "boolean":
			if _, ok := x.(bool); !ok {
				return fmt.Errorf("%s must be true or false (or 1/0, yes/no, on/off).", title)
			}
		default:
			s, ok := x.(string)
			if !ok {
				return fmt.Errorf("%s must be a string", title)
			}
			if len(s) > maxOptionBytes {
				return fmt.Errorf("%s is too long (over 64 KB).", title)
			}
			if strings.ContainsAny(s, "\r\n") {
				return fmt.Errorf("%s must be a single line.", title)
			}
			if len(f.Options) > 0 && !containsFold(f.Options, s) {
				return fmt.Errorf("%s must be one of: %s", title, strings.Join(f.Options, ", "))
			}
		}
		return nil
	}
	if list, ok := v.([]any); ok && f.Multiple {
		for _, x := range list {
			if err := one(x); err != nil {
				return err
			}
		}
		return nil
	}
	return one(v)
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// IsSet reports a stored value that counts as set (an option whose
// value is outside its options counts as unset).
func (f OptionField) IsSet(v any, ok bool) bool {
	if !ok || v == nil || v == "" {
		return false
	}
	if s, isStr := v.(string); isStr && len(f.Options) > 0 && !containsFold(f.Options, s) {
		return false
	}
	return true
}

// NumberHint is Claude Code's hint of a number field whose text is not
// a number in its range: "It takes a number between 1 and 9."
func (f OptionField) NumberHint() string {
	switch {
	case f.Min != nil && f.Max != nil:
		return fmt.Sprintf("It takes a number between %s and %s.", OptionText(*f.Min), OptionText(*f.Max))
	case f.Min != nil:
		return fmt.Sprintf("It takes a number of at least %s.", OptionText(*f.Min))
	case f.Max != nil:
		return fmt.Sprintf("It takes a number of at most %s.", OptionText(*f.Max))
	}
	return "It takes a number."
}

// DefaultValue is the field's default (nil when none).
func (f OptionField) DefaultValue() any {
	var v any
	if len(f.Default) > 0 {
		_ = json.Unmarshal(f.Default, &v)
	}
	return v
}

// Validate checks a complete set of values against the schema: each
// value fits, and each required field has a value (or a default).
func (s OptionSchema) Validate(values map[string]any) error {
	for _, k := range s.Keys {
		f := s.Fields[k]
		v, ok := values[k]
		if !f.IsSet(v, ok) {
			if f.Required && f.DefaultValue() == nil {
				return fmt.Errorf("%s is required but not provided", f.Label(k))
			}
			continue
		}
		if err := f.Check(k, v); err != nil {
			return err
		}
	}
	return nil
}

// Unset lists the fields without a saved value (defaults do not
// count, as Claude Code counts them), and how many of them are
// required.
func (s OptionSchema) Unset(values map[string]any) (unset []string, required int) {
	for _, k := range s.Keys {
		f := s.Fields[k]
		v, ok := values[k]
		if !f.IsSet(v, ok) {
			unset = append(unset, k)
			if f.Required {
				required++
			}
		}
	}
	return unset, required
}

// Missing lists the required fields without a value or a default: what
// keeps an MCPB server from starting.
func (s OptionSchema) Missing(values map[string]any) []string {
	var out []string
	for _, k := range s.Keys {
		f := s.Fields[k]
		v, ok := values[k]
		if f.Required && !f.IsSet(v, ok) && f.DefaultValue() == nil {
			out = append(out, k)
		}
	}
	return out
}

// ---- storage ----

// SettingsFile is the access to the user settings file (the
// market.Settings of internal/plugins/market).
type SettingsFile interface {
	Record(scope, key string) map[string]json.RawMessage
	SetEntry(scope, key, entry string, value any) error
}

// SecretStore keeps the plugin secrets (credstore.Store).
type SecretStore interface {
	PluginSecrets(ctx context.Context) (map[string]map[string]string, error)
	SetPluginSecrets(ctx context.Context, all map[string]map[string]string) (warning string, err error)
}

// KeyPluginConfigs is the settings key of the saved options.
const KeyPluginConfigs = "pluginConfigs"

// OptionStore reads and writes saved plugin options.
type OptionStore struct {
	// Settings is the settings files (the user scope is written).
	Settings SettingsFile
	// Secrets is the credential store (nil: sensitive values cannot be
	// saved, and none are read).
	Secrets SecretStore
}

// NewOptionStore is the store over settings and the platform's
// credential store.
func NewOptionStore(settings SettingsFile) *OptionStore {
	return &OptionStore{Settings: settings, Secrets: DefaultSecrets()}
}

type pluginConfig struct {
	Options    map[string]any            `json:"options,omitempty"`
	MCPServers map[string]map[string]any `json:"mcpServers,omitempty"`
	// Extra keeps the other members of the entry.
	Extra map[string]json.RawMessage `json:"-"`
}

func (s *OptionStore) entry(id string) pluginConfig {
	var c pluginConfig
	raw := s.Settings.Record("user", KeyPluginConfigs)[id]
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return c
	}
	if v, ok := all["options"]; ok {
		_ = json.Unmarshal(v, &c.Options)
		delete(all, "options")
	}
	if v, ok := all["mcpServers"]; ok {
		_ = json.Unmarshal(v, &c.MCPServers)
		delete(all, "mcpServers")
	}
	c.Extra = all
	return c
}

func (s *OptionStore) putEntry(id string, c pluginConfig) error {
	out := map[string]any{}
	for k, v := range c.Extra {
		out[k] = v
	}
	if len(c.Options) > 0 {
		out["options"] = c.Options
	}
	if len(c.MCPServers) > 0 {
		out["mcpServers"] = c.MCPServers
	}
	if len(out) == 0 {
		if _, ok := s.Settings.Record("user", KeyPluginConfigs)[id]; !ok {
			return nil
		}
		return s.Settings.SetEntry("user", KeyPluginConfigs, id, nil)
	}
	return s.Settings.SetEntry("user", KeyPluginConfigs, id, out)
}

func (s *OptionStore) secrets(ctx context.Context) (map[string]map[string]string, error) {
	if s.Secrets == nil {
		return map[string]map[string]string{}, nil
	}
	return s.Secrets.PluginSecrets(ctx)
}

// Values are a plugin's saved option values (sensitive ones included);
// server "" is the plugin's own options, else an MCPB server's.
func (s *OptionStore) Values(ctx context.Context, id, server string) (map[string]any, error) {
	c := s.entry(id)
	out := map[string]any{}
	src := c.Options
	key := id
	if server != "" {
		src = c.MCPServers[server]
		key = ServerSecretsKey(id, server)
	}
	for k, v := range src {
		out[k] = v
	}
	sec, err := s.secrets(ctx)
	for k, v := range sec[key] {
		out[k] = v
	}
	return out, err
}

// Save replaces the saved values of a plugin's options (server ""),
// or of one of its MCPB servers, with values: non-sensitive ones in the
// user settings, sensitive ones in the credential store. A value of a
// key the schema does not declare is dropped; a nil or "" value
// removes the key. It returns a warning when the credential store fell
// back to its file.
func (s *OptionStore) Save(ctx context.Context, id, server string, schema OptionSchema, values map[string]any) (warning string, err error) {
	plain, secret := map[string]any{}, map[string]string{}
	for _, k := range schema.Keys {
		v, ok := values[k]
		if !ok || v == nil || v == "" {
			continue
		}
		if schema.Fields[k].Sensitive {
			secret[k] = OptionText(v)
		} else {
			plain[k] = v
		}
	}
	key := id
	if server != "" {
		key = ServerSecretsKey(id, server)
	}
	sec, rerr := s.secrets(ctx)
	if rerr != nil && len(secret) > 0 {
		return "", fmt.Errorf("Failed to save sensitive plugin options for %s: %v", id, rerr)
	}
	if rerr == nil && !sameSecrets(sec[key], secret) {
		if len(secret) > 0 && s.Secrets == nil {
			return "", fmt.Errorf("Failed to save sensitive plugin options for %s: no credential store", id)
		}
		if len(secret) == 0 {
			delete(sec, key)
		} else {
			sec[key] = secret
		}
		if s.Secrets != nil {
			if warning, err = s.Secrets.SetPluginSecrets(ctx, sec); err != nil {
				return "", fmt.Errorf("Failed to save sensitive plugin options for %s: %v", id, err)
			}
			forgetSecrets()
		}
	}
	c := s.entry(id)
	if server == "" {
		c.Options = plain
	} else {
		if c.MCPServers == nil {
			c.MCPServers = map[string]map[string]any{}
		}
		if len(plain) == 0 {
			delete(c.MCPServers, server)
		} else {
			c.MCPServers[server] = plain
		}
	}
	if err := s.putEntry(id, c); err != nil {
		return warning, fmt.Errorf("Failed to save plugin options for %s to settings.json: %v", id, err)
	}
	return warning, nil
}

func sameSecrets(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// Delete removes a plugin's saved options and secrets (its own and its
// MCPB servers').
func (s *OptionStore) Delete(ctx context.Context, id string) error {
	var first error
	if _, ok := s.Settings.Record("user", KeyPluginConfigs)[id]; ok {
		first = s.Settings.SetEntry("user", KeyPluginConfigs, id, nil)
	}
	if s.Secrets == nil {
		return first
	}
	sec, err := s.Secrets.PluginSecrets(ctx)
	if err != nil {
		if first == nil {
			first = err
		}
		return first
	}
	changed := false
	for k := range sec {
		if k == id || strings.HasPrefix(k, id+"/") {
			delete(sec, k)
			changed = true
		}
	}
	if changed {
		if _, err := s.Secrets.SetPluginSecrets(ctx, sec); err != nil && first == nil {
			first = err
		}
		forgetSecrets()
	}
	return first
}

// ---- reading secrets in a session ----

// secretsCache keeps the plugin secrets a short while, so a reload of
// many plugins asks the credential store once.
var secretsCache struct {
	sync.Mutex
	at  time.Time
	all map[string]map[string]string
}

// LoadSecrets reads the plugin secrets (tests replace it).
var LoadSecrets = func() map[string]map[string]string {
	all, _ := credstore.Open().PluginSecrets(context.Background())
	return all
}

// StoredSecrets is the plugin secrets, read at most every 10 seconds.
func StoredSecrets() map[string]map[string]string {
	secretsCache.Lock()
	defer secretsCache.Unlock()
	if secretsCache.all == nil || time.Since(secretsCache.at) > 10*time.Second {
		secretsCache.all = LoadSecrets()
		if secretsCache.all == nil {
			secretsCache.all = map[string]map[string]string{}
		}
		secretsCache.at = time.Now()
	}
	return secretsCache.all
}

func forgetSecrets() {
	secretsCache.Lock()
	secretsCache.all = nil
	secretsCache.Unlock()
}

// ---- ${user_config.KEY} in a plugin's MCP servers ----

var userConfigRefRE = regexp.MustCompile(`\$\{user_config\.([^}]+)\}`)

// SavedOptions are a plugin's own option values as a session sees them:
// pluginConfigs["<id>" or "<name>"].options, the secrets of "<id>", and
// the schema's defaults.
func SavedOptions(p *Plugin, pluginConfigs map[string]any, secrets map[string]map[string]string) map[string]any {
	out := map[string]any{}
	schema := PluginOptionSchema(p)
	for _, k := range schema.Keys {
		if d := schema.Fields[k].DefaultValue(); d != nil {
			out[k] = d
		}
	}
	id := OptionID(p)
	for _, key := range []string{p.Name, id} {
		c, _ := pluginConfigs[key].(map[string]any)
		opts, _ := c["options"].(map[string]any)
		for k, v := range opts {
			out[k] = v
		}
	}
	for k, v := range secrets[id] {
		out[k] = v
	}
	return out
}

// substUserConfig replaces ${user_config.KEY} in s; unset collects the
// keys without a value.
func substUserConfig(s string, values map[string]any, unset map[string]bool) string {
	return userConfigRefRE.ReplaceAllStringFunc(s, func(m string) string {
		k := m[len("${user_config.") : len(m)-1]
		v, ok := values[k]
		if !ok || v == nil || v == "" {
			if unset != nil {
				unset[k] = true
			}
			return ""
		}
		return OptionText(v)
	})
}

// firstUnset is the unset key that comes first in the schema (then by
// name).
func firstUnset(schema OptionSchema, unset map[string]bool) string {
	for _, k := range schema.Keys {
		if unset[k] {
			return k
		}
	}
	keys := make([]string, 0, len(unset))
	for k := range unset {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

// UnsetOptionMessage is Claude Code's error of a server that names an
// option without a value.
func UnsetOptionMessage(key string) string { return hooks.UnsetOptionMessage(key) }

// HookOptions are the values a plugin's hooks get (Claude Code 2.1.351,
// capture cc-2.1.351/r2-plugopts/hooks-skills.txt): the saved options
// only, sensitive ones included, not the defaults. nil when the plugin
// declares no options.
func HookOptions(p *Plugin, pluginConfigs map[string]any) map[string]string {
	schema := PluginOptionSchema(p)
	if schema.Empty() {
		return nil
	}
	out := map[string]string{}
	id := OptionID(p)
	for _, key := range []string{p.Name, id} {
		c, _ := pluginConfigs[key].(map[string]any)
		opts, _ := c["options"].(map[string]any)
		for k, v := range opts {
			if v != nil && v != "" {
				out[k] = OptionText(v)
			}
		}
	}
	for _, k := range schema.Keys {
		if schema.Fields[k].Sensitive {
			for k, v := range StoredSecrets()[id] {
				if v != "" {
					out[k] = v
				}
			}
			break
		}
	}
	return out
}

// ContentOptions are the ${user_config.KEY} values of a plugin's skill,
// command and agent content, as Claude Code 2.1.351 substitutes them:
// a plain option's saved value or default; a sensitive option reads
// "[sensitive option 'KEY' not available in skill content]"; an option
// without a value is left as written. Keys are "user_config.KEY".
func ContentOptions(p *Plugin, pluginConfigs map[string]any) map[string]string {
	schema := PluginOptionSchema(p)
	if schema.Empty() {
		return nil
	}
	saved := SavedOptions(p, pluginConfigs, nil)
	out := map[string]string{}
	for _, k := range schema.Keys {
		switch v, ok := saved[k]; {
		case schema.Fields[k].Sensitive:
			out["user_config."+k] = "[sensitive option '" + k + "' not available in skill content]"
		case ok && v != nil && v != "":
			out["user_config."+k] = OptionText(v)
		}
	}
	return out
}

// SubstContent replaces the ${user_config.KEY} of ContentOptions in s.
func SubstContent(s string, values map[string]string) string {
	if len(values) == 0 {
		return s
	}
	return userConfigRefRE.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := values[m[2:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

// lazySecrets opens the platform's credential store at its first use
// (opening it may run secret-tool).
type lazySecrets struct {
	once sync.Once
	s    *credstore.Store
}

func (l *lazySecrets) store() *credstore.Store {
	l.once.Do(func() { l.s = credstore.Open() })
	return l.s
}

func (l *lazySecrets) PluginSecrets(ctx context.Context) (map[string]map[string]string, error) {
	return l.store().PluginSecrets(ctx)
}

func (l *lazySecrets) SetPluginSecrets(ctx context.Context, all map[string]map[string]string) (string, error) {
	return l.store().SetPluginSecrets(ctx, all)
}

// DefaultSecrets is the platform's credential store, opened when first
// used.
func DefaultSecrets() SecretStore { return &lazySecrets{} }
