// Package artifacts implements the content-addressed artifact store. Large
// tool outputs and binaries are stored as files, addressed by their
// SHA-256, deduplicated and written atomically, with the metadata kept in
// SQLite (through [github.com/sxh-io/sxh/internal/storage/sqlite]). Event
// payloads and protocol messages carry references ([Ref]), never raw bytes.
//
// # Usage
//
//	store, err := artifacts.New(dir, repos, 0) // 0 selects the 64 MiB cap
//	ref, err := store.Put(ctx, sessionID, output, "text/plain")
//	// publish ref.Marshal() in events; it contains no filesystem path
//	data, _, err := store.ReadAll(ctx, ref.ID)
//
// # Behaviour and guarantees
//
//   - [Store.Put] rejects payloads larger than [Store.MaxBytes], hashes the
//     data, and returns the existing [Ref] when the same session already
//     stored the same hash (deduplication is per session, by SHA-256).
//     Otherwise the bytes are written to <dir>/<sha[:2]>/<sha> through a
//     temporary file that is synced and renamed into place, so readers
//     never observe a partial file, and only then is the metadata row
//     inserted in a transaction. A crash between the two steps can leave an
//     unreferenced file but never a metadata row without its file. The file
//     itself is shared by sessions that store identical content.
//   - [Store.Open], [Store.ReadAll] and [Store.Verify] resolve an artifact by
//     ID and verify integrity: the SHA-256 is computed while reading and a
//     mismatch surfaces as a read error at EOF, so a tampered or corrupted
//     file is never returned silently. [Store.Open] returns the reader
//     before the whole content has been verified; use ReadAll or Verify
//     when the check must complete.
//   - [Ref.Marshal] renders the protocol-safe reference (id, sha256, size,
//     content_type) and deliberately omits the local path.
//
// The agent loop spills oversized tool output here
// ([github.com/sxh-io/sxh/internal/runtime/agent]), and the daemon builds
// the single [Store] from configuration
// ([github.com/sxh-io/sxh/internal/application]). A Store has no mutable
// in-memory state of its own and is safe for concurrent use.
package artifacts
