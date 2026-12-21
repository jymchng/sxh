package application

import "github.com/sxh-io/sxh/internal/providers"

// ModsIsolationNoteForTest does to req what a model call of the agent
// working in path does (mods_isolate_note.go); the engine's tests use it.
func ModsIsolationNoteForTest(req *providers.Request, path string) {
	addIsolationNote(req, isolationNote(path))
}
