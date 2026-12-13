package server

// Features of gap-wave-3 package B (2026-12-13; docs/protocol/turns.md
// "Files changed on disk"):
//   - changed_files_notice: before every model call, a file the session
//     wrote (Write, Edit, `cat`) that changed on disk since is told in
//     the mid-conversation system message (api_system kind
//     changed_files), as Claude Code 2.1.346's edited_text_file; an
//     @file#L mention of some lines keeps it watched (D346-11).
func init() {
	RegisterFeatures("changed_files_notice")
}
