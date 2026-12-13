package state

func init() {
	// The connected editor's selection and at_mentioned notifications:
	// the app shows the composer pill and inserts the mention
	// (app/ide_selection.go).
	Register("ide.selection_changed", reduceNoop)
	Register("ide.at_mentioned", reduceNoop)
}
