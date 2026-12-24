package dto

// Mods DTOs: see docs/protocol/mods.md. A drawing (a RenderElement tree)
// is plain JSON: {type, props, children?} with string children, an
// engine node {type: "engine", ref}, and, on the elements a person acts
// on (Button, Input, Select, Markdown with links, Client, Raster, Image),
// "plugin": the plugin whose hook drew it. Handlers never cross: a press
// comes back as mods.ui_event.

// ModInfo is one loaded mod.
type ModInfo struct {
	Name       string `json:"name"`
	Tier       string `json:"tier"`
	Provenance string `json:"provenance"`
	Version    string `json:"version,omitempty"`
	Root       string `json:"root,omitempty"`
	// State is "loaded", or "failed" for a plugin whose hooks module is
	// not running (it did not load, or the organization's guard left it
	// out): Errors then holds the reason.
	State  string   `json:"state"`
	Errors []string `json:"errors,omitempty"`
	// Note is the guard's note of a loaded mod: the events of its hooks
	// that do not run under the organization's guard.
	Note string `json:"note,omitempty"`
	// Events are the events its hooks select, as `on` named them.
	Events []string `json:"events"`
}

// ModSite is one hooked render site: the TUI asks mods.render only for
// these. Component "*" is any site (a matcher that does not name one);
// Plugin is whose instances the hook hears ("*": every plugin's).
type ModSite struct {
	Component string `json:"component"`
	Plugin    string `json:"plugin"`
	// Hook is the mod whose hook it is; Matcher its matcher as `sxh
	// plugin validate` prints it.
	Hook    string `json:"hook"`
	Matcher string `json:"matcher,omitempty"`
}

// ModKey is one ui.key hook: the keys it names ("*": any key).
type ModKey struct {
	Hook    string   `json:"hook"`
	Plugin  string   `json:"plugin,omitempty"`
	Keys    []string `json:"keys"`
	Matcher string   `json:"matcher,omitempty"`
}

// ModStatus is a plugin's pinned status row ($.ui.status).
type ModStatus struct {
	Plugin string `json:"plugin"`
	Text   string `json:"text"`
}

// ModPane is an open pane ($.ui.open).
type ModPane struct {
	Plugin          string `json:"plugin"`
	ID              string `json:"id"`
	Title           string `json:"title,omitempty"`
	Focus           bool   `json:"focus,omitempty"`
	CloseOnEscape   bool   `json:"close_on_escape,omitempty"`
	HoldToasts      bool   `json:"hold_toasts,omitempty"`
	BackgroundColor string `json:"background_color,omitempty"`
	Rows            int    `json:"rows,omitempty"`
	Columns         int    `json:"columns,omitempty"`
	// Placement is the seat asked for: "" (the surface picks dock or
	// inline), "full" or "widget".
	Placement string `json:"placement,omitempty"`
	// Asked: the person's command, prompt or press opened it (seated at
	// any width); unasked panes seat from 144 columns (110 once asked).
	Asked bool `json:"asked,omitempty"`
	// IsPlaced, IsShown and IsFocused are what the drawing client last
	// reported; the daemon's own record otherwise.
	IsPlaced  bool `json:"is_placed"`
	IsShown   bool `json:"is_shown"`
	IsFocused bool `json:"is_focused"`
}

// ModPlaced is a row $.ui.place put at the transcript's end.
type ModPlaced struct {
	Plugin    string `json:"plugin"`
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
}

// ModToast is a $.ui.toast line.
type ModToast struct {
	Plugin string `json:"plugin"`
	// Text absent (Remove true): take the key's line down.
	Text      string `json:"text,omitempty"`
	Remove    bool   `json:"remove,omitempty"`
	Place     string `json:"place,omitempty"`
	Key       string `json:"key,omitempty"`
	Priority  string `json:"priority,omitempty"`
	TimeoutMS int    `json:"timeout_ms"`
}

// ModsList is the result of mods.list (and the payload of
// mods.changed, with SessionID).
type ModsList struct {
	SessionID string `json:"session_id"`
	// Loaded: the session has a mod host (mods are on for it).
	Loaded       bool        `json:"loaded"`
	Mods         []ModInfo   `json:"mods"`
	Sites        []ModSite   `json:"sites"`
	Keys         []ModKey    `json:"keys"`
	PromptEvents []string    `json:"prompt_events"`
	Statuses     []ModStatus `json:"statuses"`
	Panes        []ModPane   `json:"panes"`
	Placed       []ModPlaced `json:"placed"`
	Bar          []ModToast  `json:"bar"`
	// Theme is the theme $.theme.set stands ($.theme.clear: null); the
	// terminal draws none.
	Theme any `json:"theme"`
	// Builtins are the built-in plugins with their switches, in the
	// order of /plugin's Built-in tab (feature mods_builtins; mods.list
	// only, also for a session with no mod host).
	Builtins []ModBuiltin `json:"builtins,omitempty"`
}

// ModBuiltin is a built-in plugin (cc-plugin-<x>@builtin) as
// mods.list names it (docs/mods/interfaces.md §9.1).
type ModBuiltin struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Group       string           `json:"group"`
	Parts       []ModBuiltinPart `json:"parts,omitempty"`
	// Enabled: no enabledPlugins entry turns it off.
	Enabled bool `json:"enabled"`
}

// ModBuiltinPart is a row under a built-in plugin.
type ModBuiltinPart struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // MCP, skill, command
}

// ModsRenderResult is the result of mods.render.
type ModsRenderResult struct {
	// Engine: draw the site as you would with no mod (nothing hooked, or
	// every hook passed it on unchanged).
	Engine bool `json:"engine,omitempty"`
	// Tree is the validated drawing.
	Tree any `json:"tree,omitempty"`
	// Refs holds the props of each engine node the tree places, by its
	// ref, where a hook passed changed props to next(e).
	Refs map[string]any `json:"refs,omitempty"`
	// Version counts the drawings of this instance; a mods.invalidate
	// names a later one.
	Version int64 `json:"version"`
	// Cached: answered from the cache without running the chain.
	Cached bool `json:"cached,omitempty"`
}
