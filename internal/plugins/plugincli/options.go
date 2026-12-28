package plugincli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/plugins"
)

// Plugin options from the command line, as Claude Code 2.1.351 (capture
// cc-2.1.351/r2-plugopts): `plugin install --config KEY=VALUE` and
// `plugin configure <plugin> [--json] [--values-stdin]`. The values are
// saved by plugins.OptionStore: non-sensitive ones in the user settings'
// pluginConfigs, sensitive ones in the credential store.

// stdinIn is what --values-stdin reads (tests replace it).
var stdinIn io.Reader = os.Stdin

// stdinIsTerminal reports a terminal on stdin: nothing was piped in.
var stdinIsTerminal = func() bool { return isatty.IsTerminal(os.Stdin.Fd()) }

// maxStdinBytes is the cap of --values-stdin.
const maxStdinBytes = 256 << 10

// installedPlugin loads an installed plugin by id; ok=false when no
// install of it counts here.
func (c *cli) installedPlugin(id string) (*plugins.Plugin, bool) {
	list, err := c.mk.List()
	if err != nil {
		return nil, false
	}
	for _, l := range list {
		if l.ID != id || l.ReadFrom == "" {
			continue
		}
		p, err := plugins.Load(l.ReadFrom, plugins.ScopeUser)
		if err != nil {
			return nil, false
		}
		p.Marketplace = l.Marketplace
		return p, true
	}
	return nil, false
}

// configTarget is where one --config key goes: the plugin's options
// (server "") or an MCPB server's.
type configTarget struct {
	server string
	key    string
	field  plugins.OptionField
}

// configValues are the --config values, by server ("" = the plugin).
type configValues map[string]map[string]any

// parseConfig reads the --config pairs of a plugin; the error is Claude
// Code's text after "Installed, but --config not applied: ".
func parseConfig(p *plugins.Plugin, id string, pairs []string) (configValues, error) {
	schema := plugins.PluginOptionSchema(p)
	bundles := plugins.BundleServers(p)
	if schema.Empty() && len(bundles) == 0 {
		return nil, fmt.Errorf("--config was given but plugin %q declares no userConfig options.", id)
	}
	bschema := map[string]plugins.OptionSchema{}
	known := append([]string(nil), schema.Keys...)
	for _, b := range bundles {
		s := plugins.BundleOptionSchema(b)
		bschema[b.Server] = s
		for _, k := range s.Keys {
			known = append(known, b.Server+"."+k)
		}
	}
	resolve := func(key string) (configTarget, error) {
		if f, ok := schema.Fields[key]; ok {
			return configTarget{key: key, field: f}, nil
		}
		if srv, k, ok := strings.Cut(key, "."); ok {
			if s, ok := bschema[srv]; ok {
				if f, ok := s.Fields[k]; ok {
					return configTarget{server: srv, key: k, field: f}, nil
				}
			}
		}
		var hits []string
		var t configTarget
		for _, b := range bundles {
			if f, ok := bschema[b.Server].Fields[key]; ok {
				hits = append(hits, b.Server+"."+key)
				t = configTarget{server: b.Server, key: key, field: f}
			}
		}
		switch len(hits) {
		case 1:
			return t, nil
		case 0:
			where := "this plugin's userConfig"
			if len(bundles) > 0 {
				where += " or by its bundled MCP servers"
			}
			return t, fmt.Errorf("--config key %q isn't declared in %s. Known keys: %s.", key, where, strings.Join(known, ", "))
		}
		return t, fmt.Errorf("--config key %q is declared by more than one bundled MCP server; use %s.", key, quoteOr(hits))
	}
	out := configValues{}
	for _, pair := range pairs {
		key, val, ok := strings.Cut(pair, "=")
		if !ok {
			return nil, fmt.Errorf("--config expects KEY=VALUE, got %q. Use --config key=value (repeatable).", pair)
		}
		if key == "" {
			return nil, errors.New("--config pair has no key. Use --config key=value (repeatable).")
		}
		t, err := resolve(key)
		if err != nil {
			return nil, err
		}
		if val == "" {
			return nil, fmt.Errorf("--config %s: value is empty. Omit the flag to leave %q unset.", key, key)
		}
		v, err := t.field.Coerce(val)
		switch {
		case errors.Is(err, plugins.ErrNotNumber):
			return nil, fmt.Errorf("--config %s: %q is not a number", key, val)
		case errors.Is(err, plugins.ErrNotBool):
			return nil, fmt.Errorf("--config %s: %q is not a boolean (use true/false, 1/0, yes/no, on/off)", key, val)
		}
		if err := t.field.Check(t.key, v); err != nil {
			return nil, fmt.Errorf("--config validation failed: %v", err)
		}
		if out[t.server] == nil {
			out[t.server] = map[string]any{}
		}
		out[t.server][t.key] = v
	}
	return out, nil
}

func quoteOr(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = fmt.Sprintf("%q", s)
	}
	if len(q) <= 1 {
		return strings.Join(q, "")
	}
	return strings.Join(q[:len(q)-1], ", ") + " or " + q[len(q)-1]
}

// applyInstallConfig saves the --config values of an installed plugin
// and prints what is still unset; Claude Code prints its refusal after
// the install, which stands (exit 0).
func (c *cli) applyInstallConfig(id string, pairs []string) {
	p, ok := c.installedPlugin(id)
	if !ok {
		if len(pairs) > 0 {
			c.configNote(false, fmt.Sprintf("‼ Installed, but --config not applied: post-install userConfig step failed: %s does not load", id))
		}
		return
	}
	store := c.mk.Options()
	ctx := context.Background()
	if len(pairs) > 0 {
		vals, err := parseConfig(p, id, pairs)
		if err == nil {
			err = saveConfig(ctx, store, p, id, vals)
		}
		if err != nil {
			c.configNote(false, fmt.Sprintf("‼ Installed, but --config not applied: %v", err))
			return
		}
		// Claude Code 2.1.353 says so, on a first install and on an
		// already installed plugin alike.
		c.configNote(true, "Configuration saved.")
	}
	if schema := plugins.PluginOptionSchema(p); !schema.Empty() {
		saved, _ := store.Values(ctx, id, "")
		unset, required := schema.Unset(saved)
		if n := len(unset); n > 0 {
			word := "options"
			if n == 1 {
				word = "option"
			}
			req := ""
			if required > 0 {
				req = fmt.Sprintf(" (%d required)", required)
			}
			fmt.Fprintf(c.out, "%d userConfig %s not yet set%s — run /plugin configure %s in sxh, or pass --config KEY=VALUE.\n", n, word, req, id)
		}
	}
	for _, b := range plugins.BundleServers(p) {
		saved, _ := store.Values(ctx, id, b.Server)
		missing := plugins.BundleOptionSchema(b).Missing(saved)
		if len(missing) == 0 {
			continue
		}
		keys := make([]string, len(missing))
		for i, k := range missing {
			keys[i] = b.Server + "." + k
		}
		fmt.Fprintf(c.out, "MCP server %q needs configuration before it can start: set %s with --config KEY=VALUE, or in sxh run /plugin, select %q in the Installed tab, and choose Configure.\n", b.Server, strings.Join(keys, ", "), p.Name)
	}
}

// configNote prints what became of --config and adds it to the --json
// line, as Claude Code does: a second line of "message", and
// "configApplied".
func (c *cli) configNote(applied bool, line string) {
	fmt.Fprintln(c.out, line)
	c.last += "\n" + line
	c.said = append(c.said, line)
	c.extra = append(c.extra, jsonField{"configApplied", applied})
}

// saveConfig merges the values into the saved ones and saves them.
func saveConfig(ctx context.Context, store *plugins.OptionStore, p *plugins.Plugin, id string, vals configValues) error {
	if store == nil {
		return errors.New("the settings cannot be written")
	}
	schemas := map[string]plugins.OptionSchema{"": plugins.PluginOptionSchema(p)}
	for _, b := range plugins.BundleServers(p) {
		schemas[b.Server] = plugins.BundleOptionSchema(b)
	}
	for _, srv := range sortedKeys(vals) {
		saved, err := store.Values(ctx, id, srv)
		if err != nil && hasSensitive(schemas[srv]) {
			return err
		}
		for k, v := range vals[srv] {
			saved[k] = v
		}
		if _, err := store.Save(ctx, id, srv, schemas[srv], saved); err != nil {
			return err
		}
	}
	return nil
}

func hasSensitive(s plugins.OptionSchema) bool {
	for _, f := range s.Fields {
		if f.Sensitive {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// configureView is the --json output of `plugin configure`.
type configureView struct {
	PluginID     string               `json:"pluginId"`
	DisplayName  string               `json:"displayName"`
	Schema       plugins.OptionSchema `json:"schema"`
	Inputs       orderedStrings       `json:"inputs"`
	Choices      orderedLists         `json:"choices"`
	Configured   []string             `json:"configured"`
	Unconfigured []string             `json:"unconfigured"`
}

type orderedStrings struct {
	keys []string
	m    map[string]string
}

func (o orderedStrings) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(o.m[k])
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

type orderedLists struct {
	keys []string
	m    map[string][]string
}

func (o orderedLists) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	n := 0
	for _, k := range o.keys {
		v, ok := o.m[k]
		if !ok {
			continue
		}
		if n > 0 {
			b.WriteByte(',')
		}
		n++
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(v)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// optionChoices are the values a field offers: booleans, or a string
// field's options.
func optionChoices(f plugins.OptionField) []string {
	if f.Type == "boolean" {
		return []string{"true", "false"}
	}
	return f.Options
}

// configure is `sxh plugin configure <plugin>`: the plugin's options and
// which are unset, or (--values-stdin) values saved from a JSON object
// of strings on stdin.
func (c *cli) configure(args []string) int {
	o, err := parse(args, map[string]string{"--json": "json", "--values-stdin": "stdin"})
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	if o.bools["stdin"] && stdinIsTerminal() {
		fmt.Fprintln(c.err, "No option values were piped in."+stdinExample)
		return 1
	}
	if len(o.pos) == 0 {
		return c.usage("error: missing required argument 'plugin'")
	}
	id := o.pos[0]
	p, ok := c.installedPlugin(id)
	if !ok {
		fmt.Fprintf(c.err, "No installed plugin has the id %q. Use its full id (name@marketplace), as `sxh plugin list` shows it.\n", id)
		return 1
	}
	ctx := context.Background()
	store := c.mk.Options()
	schema := plugins.PluginOptionSchema(p)
	if o.bools["stdin"] {
		return c.configureFromStdin(ctx, store, schema, id)
	}
	saved := map[string]any{}
	if store != nil {
		if saved, err = store.Values(ctx, id, ""); err != nil && hasSensitive(schema) {
			fmt.Fprintf(c.err, "Could not read the saved options for %q: %v\n", id, err)
			return 1
		}
	}
	unset, _ := schema.Unset(saved)
	isUnset := map[string]bool{}
	for _, k := range unset {
		isUnset[k] = true
	}
	if o.bools["json"] {
		v := configureView{PluginID: id, DisplayName: p.Name, Schema: schema,
			Inputs:     orderedStrings{keys: schema.Keys, m: map[string]string{}},
			Choices:    orderedLists{keys: schema.Keys, m: map[string][]string{}},
			Configured: []string{}, Unconfigured: []string{}}
		for _, k := range schema.Keys {
			f := schema.Fields[k]
			in := ""
			if !f.Sensitive {
				in = plugins.OptionText(saved[k])
			}
			v.Inputs.m[k] = in
			if ch := optionChoices(f); len(ch) > 0 {
				v.Choices.m[k] = ch
			}
			if isUnset[k] {
				v.Unconfigured = append(v.Unconfigured, k)
			} else {
				v.Configured = append(v.Configured, k)
			}
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(c.out, string(b))
		return 0
	}
	if schema.Empty() {
		fmt.Fprintf(c.out, "%s (%s) has no options to set.\n", p.Name, id)
		return 0
	}
	fmt.Fprintf(c.out, "Options for %s (%s):\n", p.Name, id)
	for _, k := range schema.Keys {
		f := schema.Fields[k]
		tags := []string{"optional"}
		if f.Required {
			tags[0] = "required"
		}
		if f.Sensitive {
			tags = append(tags, "sensitive")
		}
		if isUnset[k] {
			tags = append(tags, "not set")
		} else {
			tags = append(tags, "set")
		}
		fmt.Fprintf(c.out, "  > %s — %s (%s)\n", k, f.Label(k), strings.Join(tags, ", "))
	}
	fmt.Fprintln(c.out)
	fmt.Fprintln(c.out, "Set values with /plugin configure <plugin> in sxh, or pipe a JSON object to `sxh plugin configure <plugin> --values-stdin`.")
	return 0
}

// stdinExample ends the refusals of --values-stdin input.
const stdinExample = " Example: sxh plugin configure <plugin> --values-stdin < values.json"

func (c *cli) configureFromStdin(ctx context.Context, store *plugins.OptionStore, schema plugins.OptionSchema, id string) int {
	raw, err := io.ReadAll(io.LimitReader(stdinIn, maxStdinBytes+1))
	if err != nil {
		fmt.Fprintln(c.err, "The input on stdin isn't a JSON object of strings."+stdinExample)
		return 1
	}
	if len(raw) > maxStdinBytes {
		fmt.Fprintln(c.err, "The input on stdin is over the 256 KB limit.")
		return 1
	}
	var in map[string]string
	if json.Unmarshal(raw, &in) != nil || in == nil {
		fmt.Fprintln(c.err, "The input on stdin isn't a JSON object of strings."+stdinExample)
		return 1
	}
	if len(in) == 0 {
		fmt.Fprintln(c.out, "No configuration changes.")
		return 0
	}
	failed := func(format string, a ...any) int {
		fmt.Fprintf(c.err, "Failed to save configuration: "+format+"\n", a...)
		return 1
	}
	if schema.Empty() {
		return failed("This plugin has no options.")
	}
	if store == nil {
		return failed("the settings cannot be written")
	}
	saved, err := store.Values(ctx, id, "")
	if err != nil && hasSensitive(schema) {
		fmt.Fprintf(c.err, "Could not read the saved options for %q: %v\n", id, err)
		return 1
	}
	for _, k := range sortedKeys(in) {
		f, ok := schema.Fields[k]
		if !ok {
			return failed("This plugin has no option %q. Known options: %s.", k, strings.Join(schema.Keys, ", "))
		}
		text := in[k]
		if text == "" {
			delete(saved, k)
			continue
		}
		v, err := f.Coerce(text)
		switch {
		case errors.Is(err, plugins.ErrNotNumber):
			return failed("%s: %s", f.Label(k), f.NumberHint())
		case errors.Is(err, plugins.ErrNotBool):
			return failed("%s must be true or false (or 1/0, yes/no, on/off).", f.Label(k))
		}
		saved[k] = v
	}
	if err := schema.Validate(saved); err != nil {
		return failed("%v", err)
	}
	if _, err := store.Save(ctx, id, "", schema, saved); err != nil {
		return failed("%v", err)
	}
	fmt.Fprintln(c.out, "Configuration saved. Restart sxh to apply it.")
	return 0
}
