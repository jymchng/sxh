package methods

// Mods methods (hooks modules: plugins of function hooks, Claude Code's
// Mod API). Parameters, results, roles and events are documented in
// docs/protocol/mods.md. Feature strings: mods, mods_render,
// mods_client.
const (
	// ModsList lists a session's loaded mods with what each hooks, the
	// render sites, keys and prompt events hooked (so a client asks only
	// for those), and the standing status rows, panes and placed rows.
	ModsList = "mods.list"
	// ModsReload reloads one mod, or every mod, of a session.
	ModsReload = "mods.reload"
	// ModsRender runs the ui.render chain for one site and answers the
	// validated tree, or {engine: true} for "draw your own".
	ModsRender = "mods.render"
	// ModsUIEvent raises ui.press, ui.input, ui.select, ui.focus,
	// ui.scroll, ui.key, ui.message or ui.fault from a client.
	ModsUIEvent = "mods.ui_event"
	// ModsPromptEvent raises prompt.edit, prompt.change or
	// prompt.autocomplete for a hooked prompt event.
	ModsPromptEvent = "mods.prompt_event"
	// ModsReply answers a mods.client_call.
	ModsReply = "mods.reply"
	// ModsHotReloadAnswer answers a mods.hot_reload_question.
	ModsHotReloadAnswer = "mods.hot_reload_answer"
	// ModsTest runs a plugin folder's *.test.ts(x) files through the
	// daemon's mod host (sxh plugin test).
	ModsTest = "mods.test"
)
