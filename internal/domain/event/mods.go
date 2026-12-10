package event

// Events of the mods area (docs/protocol/mods.md). ModsNotice,
// ModsLog, ModsPlaced and ModsHotReloadQuestion are durable (they are
// transcript rows, or a question the session waits on); the rest are
// live-only.
const (
	// ModsChanged: the loaded set, or what it hooks, changed.
	// Payload: {session_id, mods, sites, keys, prompt_events}.
	ModsChanged = "mods.changed"
	// ModsInvalidate: a cached drawing is stale; ask mods.render again.
	// Payload: {session_id, plugin?, component?, request_id?}.
	ModsInvalidate = "mods.invalidate"
	// ModsNotice (durable): a dim `∷ <plugin>: <text>` transcript row (a
	// load, reload or failure row; a skipped hook).
	ModsNotice = "mods.notice"
	// ModsLog (durable): a $.ui.log line.
	ModsLog = "mods.log"
	// ModsToast: $.ui.toast.
	ModsToast = "mods.toast"
	// ModsStatus: $.ui.status (text absent: removed).
	ModsStatus = "mods.status"
	// ModsPane: $.ui.open / $.ui.close.
	ModsPane = "mods.pane"
	// ModsPlaced (durable): $.ui.place.
	ModsPlaced = "mods.placed"
	// ModsClientCall: the daemon asks an attached client to act
	// (prompt.fill, ui.copy, ...); answered by mods.reply.
	ModsClientCall = "mods.client_call"
	// ModsClientModule: the bundled JavaScript of a Client surface
	// module.
	ModsClientModule = "mods.client_module"
	// ModsHotReloadQuestion (durable): "Turn on the mods Claude writes in
	// this session?"; answered by mods.hot_reload_answer.
	ModsHotReloadQuestion = "mods.hot_reload_question"
	// ModsHotReloadAnswered (durable): the question was answered (by any
	// client); clients close the dialog.
	ModsHotReloadAnswered = "mods.hot_reload_answered"
)

func init() {
	RegisterEphemeral(ModsChanged, ModsInvalidate, ModsToast, ModsStatus, ModsPane, ModsClientCall, ModsClientModule)
}
