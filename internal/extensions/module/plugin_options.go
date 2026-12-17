package extmodule

import (
	"context"
	"errors"
	"strings"

	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// plugin.options.get and plugin.options.set: a plugin's options as
// Claude Code 2.1.351's /plugin Configure dialog reads and saves them
// (capture cc-2.1.351/r2-plugopts/tui-configure-*): the plugin.json
// userConfig fields, or an MCPB server's user_config fields; values
// saved by plugins.OptionStore (user settings pluginConfigs, sensitive
// ones in the credential store).

// optionStore is the store of saved options (the user settings and the
// platform's credential store); tests replace it.
var optionStore = func() *plugins.OptionStore {
	return &plugins.OptionStore{Settings: market.NewFileSettings(""), Secrets: plugins.DefaultSecrets()}
}

// optionPlugin finds a plugin of plugin.list by id (name@marketplace)
// or name and loads it.
func (m *Module) optionPlugin(ctx context.Context, sessionID, name string) (*plugins.Plugin, error) {
	if name == "" {
		return nil, invalid("plugin is required")
	}
	list, err := m.PluginList(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, info := range list.Plugins {
		if info.ID != name && info.Name != name {
			continue
		}
		p, err := plugins.Load(info.Dir, plugins.ScopeUser)
		if err != nil {
			return nil, conflict("plugin %q cannot be loaded: %v", name, err)
		}
		if strings.Contains(info.ID, "@") {
			_, p.Marketplace, _ = strings.Cut(info.ID, "@")
		}
		if p.Marketplace == plugins.InlineMarketplace {
			p.Marketplace = ""
		}
		return p, nil
	}
	return nil, notFound("Plugin %q isn't installed in this project", name)
}

// optionSchema is the schema of a plugin's own options (server "") or
// of one of its MCPB servers.
func optionSchema(p *plugins.Plugin, server string) (plugins.OptionSchema, error) {
	if server == "" {
		return plugins.PluginOptionSchema(p), nil
	}
	for _, b := range plugins.BundleServers(p) {
		if b.Server == server {
			return plugins.BundleOptionSchema(b), nil
		}
	}
	return plugins.OptionSchema{}, notFound("plugin %q has no MCP server %q with options", p.Name, server)
}

func optionsView(p *plugins.Plugin, id, server string, schema plugins.OptionSchema, saved map[string]any) dto.PluginOptions {
	out := dto.PluginOptions{Plugin: id, Name: p.Name, Server: server, Fields: []dto.PluginOptionField{}, Missing: nonNil(schema.Missing(saved))}
	for _, k := range schema.Keys {
		f := schema.Fields[k]
		typ := f.Type
		if typ == "" {
			typ = "string"
		}
		v, ok := saved[k]
		field := dto.PluginOptionField{Key: k, Type: typ, Title: f.Label(k), Description: f.Description, Required: f.Required,
			Sensitive: f.Sensitive, Multiple: f.Multiple, Default: f.DefaultValue(), Min: f.Min, Max: f.Max, Options: f.Options,
			Saved: f.IsSet(v, ok)}
		if !f.Sensitive && field.Saved {
			field.Value = plugins.OptionText(v)
		}
		out.Fields = append(out.Fields, field)
	}
	return out
}

// PluginOptionsGet implements plugin.options.get.
func (m *Module) PluginOptionsGet(ctx context.Context, sessionID, name, server string) (dto.PluginOptions, error) {
	p, err := m.optionPlugin(ctx, sessionID, name)
	if err != nil {
		return dto.PluginOptions{}, err
	}
	schema, err := optionSchema(p, server)
	if err != nil {
		return dto.PluginOptions{}, err
	}
	id := plugins.OptionID(p)
	saved, err := optionStore().Values(ctx, id, server)
	if err != nil && optionsSensitive(schema) {
		return dto.PluginOptions{}, conflict("Could not read the saved options for %q: %v", id, err)
	}
	return optionsView(p, id, server, schema, saved), nil
}

func optionsSensitive(s plugins.OptionSchema) bool {
	for _, f := range s.Fields {
		if f.Sensitive {
			return true
		}
	}
	return false
}

// PluginOptionsSet implements plugin.options.set: values are the
// dialog's text by key; a sensitive key left out (or null) keeps its
// saved value, "" clears a value. The whole set is checked against the
// schema before anything is saved.
func (m *Module) PluginOptionsSet(ctx context.Context, sessionID, name, server string, values map[string]*string) (dto.PluginOptions, error) {
	p, err := m.optionPlugin(ctx, sessionID, name)
	if err != nil {
		return dto.PluginOptions{}, err
	}
	schema, err := optionSchema(p, server)
	if err != nil {
		return dto.PluginOptions{}, err
	}
	if schema.Empty() {
		return dto.PluginOptions{}, invalid("Plugin %q has no options.", name)
	}
	st := optionStore()
	id := plugins.OptionID(p)
	saved, err := st.Values(ctx, id, server)
	if err != nil && optionsSensitive(schema) {
		return dto.PluginOptions{}, conflict("Could not read the saved options for %q: %v", id, err)
	}
	for k, text := range values {
		f, ok := schema.Fields[k]
		if !ok {
			return dto.PluginOptions{}, invalid("This plugin has no option %q. Known options: %s.", k, strings.Join(schema.Keys, ", "))
		}
		if text == nil {
			continue
		}
		if *text == "" {
			delete(saved, k)
			continue
		}
		v, err := f.Coerce(*text)
		switch {
		case errors.Is(err, plugins.ErrNotNumber):
			return dto.PluginOptions{}, invalid("%s: %s", f.Label(k), f.NumberHint())
		case errors.Is(err, plugins.ErrNotBool):
			return dto.PluginOptions{}, invalid("%s must be true or false (or 1/0, yes/no, on/off).", f.Label(k))
		}
		saved[k] = v
	}
	if err := schema.Validate(saved); err != nil {
		return dto.PluginOptions{}, invalid("%v", err)
	}
	warning, err := st.Save(ctx, id, server, schema, saved)
	if err != nil {
		return dto.PluginOptions{}, conflict("%v", err)
	}
	out := optionsView(p, id, server, schema, saved)
	out.Warning = warning
	return out, nil
}

// pluginConfigs is the settings' pluginConfigs as a workspace sees them.
func (m *Module) pluginConfigs(ctx context.Context, workspace string) map[string]any {
	ss, err := m.app.Settings(ctx, workspace)
	if err != nil || ss == nil {
		return nil
	}
	v, _ := ss.Lookup("pluginConfigs")
	out, _ := v.(map[string]any)
	return out
}
