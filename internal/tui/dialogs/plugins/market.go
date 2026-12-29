package plugins

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The Discover and Marketplaces tabs, as Claude Code 2.1.339 draws them
// (captured):
//
//	Plugins  Discover   Installed   Marketplaces   Errors
//	⌕ Search plugins…
//	❯ [ ] alpha   git-mkt
//	      Alpha plugin
//
//	❯ + Add marketplace
//	  ✔ git-mkt               2 available · updated 2h ago
//	    /path/to/.claude-plugin/marketplace.json
//
// Claude Code also has the Anthropic Directory rows; sxh has none. The
// Built-in tab is builtin.go.

const (
	tabDiscover = iota
	tabInstalled
	tabBuiltin
	tabMarkets
	tabErrors
)

const (
	discoverPrefix = "discover:"
	marketPrefix   = "market:"
	removePrefix   = "market-remove:"
	addMarketKey   = "market-add"
	discoverSearch = "Search plugins…"
)

// TrustWarning is Claude Code's warning in a marketplace plugin's view.
const TrustWarning = "Plugins can run code on your computer, with access to your files and shell. Make sure you trust a plugin before installing, updating, or using it. Anthropic does not control what MCP servers, files, or other software are included in plugins and cannot verify that they will work as intended or that they won't change. See each plugin's homepage for more information."

// Marketplace is one configured marketplace (plugin.list marketplaces).
type Marketplace struct {
	Name            string  `json:"name"`
	Source          string  `json:"source"`
	SourceLabel     string  `json:"source_label"`
	InstallLocation string  `json:"install_location"`
	LastUpdated     string  `json:"last_updated"`
	Error           string  `json:"error"`
	Plugins         []Offer `json:"plugins"`
	// AutoUpdate: the marketplace auto-updates at start-up.
	AutoUpdate bool `json:"auto_update"`
}

// Offer is one plugin a marketplace lists.
type Offer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Author      string `json:"author"`
	Installed   bool   `json:"installed"`
}

func (d *Dialog) searchFor() string {
	switch d.Tabs.Index {
	case tabInstalled:
		return searchHint
	case tabBuiltin:
		return builtinSearch
	case tabDiscover:
		if len(d.discoverable()) > 0 {
			return discoverSearch
		}
	}
	return ""
}

// discoverable lists the plugins the marketplaces offer that are not
// installed.
func (d *Dialog) discoverable() []Offer {
	var out []Offer
	for _, m := range d.list.Marketplaces {
		for _, o := range m.Plugins {
			if !o.Installed {
				out = append(out, o)
			}
		}
	}
	return out
}

func (d *Dialog) findOffer(id string) (Offer, Marketplace, bool) {
	for _, m := range d.list.Marketplaces {
		for _, o := range m.Plugins {
			if o.ID == id {
				return o, m, true
			}
		}
	}
	return Offer{}, Marketplace{}, false
}

func (d *Dialog) findMarket(name string) (Marketplace, bool) {
	for _, m := range d.list.Marketplaces {
		if m.Name == name {
			return m, true
		}
	}
	return Marketplace{}, false
}

func (d *Dialog) discoverRows() []kit.Row {
	var out []kit.Row
	for _, m := range d.list.Marketplaces {
		for _, o := range m.Plugins {
			if o.Installed {
				continue
			}
			box := "[ ]"
			if d.picked[o.ID] {
				box = "[✔]"
			}
			out = append(out, kit.Row{Key: discoverPrefix + o.ID, Text: box + " " + kit.Clean(o.Name), Detail: kit.Clean(m.Name)})
			if o.Description != "" {
				// Right under its plugin (Claude Code 2.1.358, live).
				out = append(out, kit.Row{Tight: true, Text: "      " + kit.Clean(o.Description)})
			}
		}
	}
	return out
}

func (d *Dialog) discoverNotes(env dialogs.Env, w int) []string {
	var out []string
	for _, m := range d.list.Marketplaces {
		if m.Error != "" {
			out = append(out, kit.Para(env, "⚠ Couldn't load marketplace '"+kit.Clean(m.Name)+"': "+kit.Clean(m.Error), w, 2, theme.Warning)...)
		}
	}
	switch {
	case len(d.list.Marketplaces) == 0:
		out = append(out, kit.Para(env, "No marketplaces configured. Add one in the Marketplaces tab or with sxh plugin marketplace add <source>.", w, 2, theme.Subtle)...)
	case len(d.discoverable()) == 0:
		out = append(out, kit.Para(env, "Every plugin of your marketplaces is installed.", w, 2, theme.Subtle)...)
	}
	return out
}

func (d *Dialog) marketRows(env dialogs.Env) []kit.Row {
	out := []kit.Row{{Key: addMarketKey, Text: "+ Add marketplace"}}
	for _, m := range d.list.Marketplaces {
		g, tok, detail := "✔", theme.Success, ""
		if m.Error != "" {
			g, tok, detail = "⚠", theme.Warning, "not loaded"
		} else {
			detail = itoa(len(m.Plugins)) + " available"
			// Claude Code 2.1.358 (live): "5 available · 1 installed ·
			// updated 1m ago".
			installed := 0
			for _, o := range m.Plugins {
				if o.Installed {
					installed++
				}
			}
			if installed > 0 {
				detail += " · " + itoa(installed) + " installed"
			}
			if ago := updatedAgo(m.LastUpdated, env.Now); ago != "" {
				detail += " · updated " + ago
			}
		}
		out = append(out, kit.Row{Key: marketPrefix + m.Name, Glyph: g, Tok: tok, Text: kit.Clean(m.Name), Detail: detail})
		if loc := marketLocation(m); loc != "" {
			out = append(out, kit.Row{Tight: true, Text: "    " + kit.Clean(loc)}) // under the name, as Claude Code 2.1.358
		}
	}
	return out
}

// track remembers the marketplace under the Marketplaces cursor (the
// hint offers "u to update · d to remove" on one).
func (d *Dialog) track(env dialogs.Env) {
	d.onMarket = ""
	if d.Tabs.Index == tabMarkets && d.Opened() == "" {
		// "+ Add marketplace" is not one (Claude Code 2.1.358, live:
		// its footer has no "u to update · d to remove").
		if name, ok := strings.CutPrefix(d.Current(env), marketPrefix); ok {
			d.onMarket = name
		}
	}
}

func marketLocation(m Marketplace) string {
	// A local marketplace shows where it is; a fetched one its source.
	if (m.Source == "directory" || m.Source == "file") && m.InstallLocation != "" || m.SourceLabel == "" {
		return m.InstallLocation
	}
	return m.SourceLabel
}

// updatedAgo is Claude Code's "2h ago" for a marketplace's last update.
func updatedAgo(stamp string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil || now.IsZero() {
		return ""
	}
	age := now.Sub(t)
	switch {
	case age < time.Minute:
		// Claude Code 2.1.358 (live): "updated 42s ago", "55s ago".
		return itoa(int(max(age, 0)/time.Second)) + "s ago"
	case age < time.Hour:
		return itoa(int(age/time.Minute)) + "m ago"
	case age < 24*time.Hour:
		return itoa(int(age/time.Hour)) + "h ago"
	}
	return itoa(int(age/(24*time.Hour))) + "d ago"
}

// updatedOn is Claude Code's date of the last update ("12/9/2026").
func updatedOn(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return ""
	}
	t = t.Local()
	return itoa(int(t.Month())) + "/" + itoa(t.Day()) + "/" + itoa(t.Year())
}

// marketKey handles the keys of the Discover and Marketplaces lists.
func (d *Dialog) marketKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	cur := d.Current(env)
	switch d.Tabs.Index {
	case tabDiscover:
		id, on := strings.CutPrefix(cur, discoverPrefix)
		switch {
		case msg.String() == "space":
			if !on {
				return true, nil
			}
			if d.picked == nil {
				d.picked = map[string]bool{}
			}
			if d.picked[id] {
				delete(d.picked, id)
			} else {
				d.picked[id] = true
			}
			return true, nil
		case msg.String() == "i" && len(d.picked) > 0 && d.Query() == "":
			var ids []string
			for _, o := range d.discoverable() {
				if d.picked[o.ID] {
					ids = append(ids, o.ID)
				}
			}
			d.picked = nil
			return true, func() tea.Msg { return Install{IDs: ids, Scope: "user"} }
		}
	case tabMarkets:
		name, on := strings.CutPrefix(cur, marketPrefix)
		switch {
		case !on:
		case msg.String() == "u":
			return true, func() tea.Msg { return UpdateMarketplace{Name: name} }
		case msg.String() == "d":
			d.Open(removePrefix + name)
			return true, nil
		}
		if msg.String() != "enter" && msg.String() != "up" && msg.String() != "down" {
			// The Marketplaces list has no search: other keys do nothing.
			if len(msg.String()) == 1 {
				return true, nil
			}
		}
	}
	return false, nil
}

func row(label, value string) string {
	return "  " + label + strings.Repeat(" ", max(1, 14-len(label))) + kit.Clean(value)
}

// marketDetail builds the views of the two tabs; mine is false for the
// keys of the other tabs.
func (d *Dialog) marketDetail(env dialogs.Env, w int, k string) (doc kit.Doc, ok, mine bool) {
	if k == addMarketKey {
		// The field is the app's (a text input): ask for it.
		return kit.Doc{}, false, true
	}
	if id, is := strings.CutPrefix(k, discoverPrefix); is {
		o, m, found := d.findOffer(id)
		if !found {
			return kit.Doc{}, false, true
		}
		head := []string{row("Marketplace:", m.Name)}
		if o.Version != "" {
			head = append(head, row("Version:", o.Version))
		}
		if o.Author != "" {
			head = append(head, row("Author:", o.Author))
		}
		if o.Description != "" {
			head = append(head, "")
			head = append(head, kit.Para(env, o.Description, w, 2, theme.Text)...)
		}
		head = append(head, "", "  Will install:", "  "+kit.Dim(env, "Components will be discovered at installation"), "")
		warning := TrustWarning
		if msg := strings.TrimSpace(kit.Clean(d.list.TrustMessage)); msg != "" {
			// Claude Code appends the managed pluginTrustMessage.
			warning += " " + msg
		}
		head = append(head, kit.Para(env, "⚠ "+warning, w, 2, theme.Warning)...)
		return kit.Doc{Title: kit.Clean(o.Name), Head: head, HideIndexes: true, Actions: []dialogs.Option{
			{Label: "Install for you (user scope)", Value: "install-user"},
			{Label: "Install for all collaborators on this repository (project scope)", Value: "install-project"},
			{Label: "Install for you, in this repo only (local scope)", Value: "install-local"},
			{Label: "Not now", Value: "back"},
		}}, true, true
	}
	if name, is := strings.CutPrefix(k, removePrefix); is {
		if _, found := d.findMarket(name); !found {
			return kit.Doc{}, false, true
		}
		return kit.Doc{Title: "Remove marketplace " + kit.Clean(name) + "?", HideIndexes: true,
			Head:    kit.Para(env, "Its installed plugins are uninstalled.", w, 2, theme.Text),
			Actions: []dialogs.Option{{Label: "Remove marketplace", Value: "remove"}, {Label: "Cancel", Value: "back"}}}, true, true
	}
	if name, is := strings.CutPrefix(k, marketPrefix); is {
		m, found := d.findMarket(name)
		if !found {
			return kit.Doc{}, false, true
		}
		noun := "plugins"
		if len(m.Plugins) == 1 {
			noun = "plugin"
		}
		head := []string{row("Source:", marketLocation(m)), row("Available:", itoa(len(m.Plugins))+" "+noun)}
		if m.Error != "" {
			head = append(head, "")
			head = append(head, kit.Para(env, m.Error, w, 2, theme.Error)...)
		}
		update := "Update marketplace"
		if on := updatedOn(m.LastUpdated); on != "" {
			update += " (last updated " + on + ")"
		}
		return kit.Doc{Title: kit.Clean(m.Name), Head: head, HideIndexes: true, Actions: []dialogs.Option{
			{Label: "Browse plugins (" + itoa(len(m.Plugins)) + ")", Value: "browse"},
			{Label: update, Value: "update"},
			{Label: autoUpdateLabel(m.AutoUpdate), Value: "toggle-auto-update"},
			{Label: "Remove marketplace", Value: "ask-remove"},
		}}, true, true
	}
	return kit.Doc{}, false, false
}

// marketChoose runs an action of the two tabs' views.
func (d *Dialog) marketChoose(k string, o dialogs.Option) (tea.Cmd, bool) {
	if id, is := strings.CutPrefix(k, discoverPrefix); is {
		d.Open("")
		if scope, ok := strings.CutPrefix(o.Value, "install-"); ok {
			delete(d.picked, id)
			return func() tea.Msg { return Install{IDs: []string{id}, Scope: scope} }, true
		}
		return nil, true
	}
	if name, is := strings.CutPrefix(k, removePrefix); is {
		d.Open("")
		if o.Value == "remove" {
			return func() tea.Msg { return RemoveMarketplace{Name: name} }, true
		}
		return nil, true
	}
	if name, is := strings.CutPrefix(k, marketPrefix); is {
		switch o.Value {
		case "browse":
			d.Open("")
			d.Tabs.Index = tabDiscover
			d.Search = d.searchFor()
			d.SetQuery("")
		case "update":
			d.Open("")
			return func() tea.Msg { return UpdateMarketplace{Name: name} }, true
		case "toggle-auto-update":
			// Claude Code flips the switch and stays in the view.
			for i := range d.list.Marketplaces {
				if mk := &d.list.Marketplaces[i]; mk.Name == name {
					mk.AutoUpdate = !mk.AutoUpdate
					on := mk.AutoUpdate
					return func() tea.Msg { return SetAutoUpdate{Name: name, On: on} }, true
				}
			}
		case "ask-remove":
			d.Open(removePrefix + name)
		}
		return nil, true
	}
	return nil, false
}

// autoUpdateLabel is Claude Code's action for a marketplace's
// auto-update switch.
func autoUpdateLabel(on bool) string {
	if on {
		return "Turn off auto-update"
	}
	return "Turn on auto-update"
}
