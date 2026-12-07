-- Home store (internal/homestore): what the daemon mirrors into the
-- ~/.sxh directory in Claude Code's file shapes. The database stays the
-- source of truth; these rows only say how far each file was written.
--
-- Numbered 0040 to leave 0035-0039 to branches that were in flight when
-- this one was written (migrations apply as a set, by number).

-- One row per session whose transcript file exists: the file
-- (projects/<slug>/<session>.jsonl, or the subagents/ file of a child)
-- and the sequence of the last conversation item written to it.
CREATE TABLE home_transcripts (
    session_id TEXT PRIMARY KEY,
    path       TEXT NOT NULL,
    project    TEXT NOT NULL DEFAULT '',   -- the project path the file is filed under
    item_seq   INTEGER NOT NULL DEFAULT 0,
    title      TEXT NOT NULL DEFAULT '',   -- last custom title written
    mode       TEXT NOT NULL DEFAULT '',   -- last permission mode written
    updated_at INTEGER NOT NULL
);

CREATE TRIGGER trg_home_transcripts_session_delete AFTER DELETE ON sessions
BEGIN
    DELETE FROM home_transcripts WHERE session_id = OLD.id;
END;

-- The files kept under file-history/<session>/: one row per file
-- snapshot (file_snapshots.id) that has a pre-image, naming its backup
-- file <hash of the path>@v<version>. The bytes are the artifact blob of
-- the snapshot (a hard link where the file system allows it).
CREATE TABLE home_file_versions (
    snapshot_id TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL,
    path        TEXT NOT NULL,             -- workspace-relative path of the tracked file
    version     INTEGER NOT NULL,
    backup      TEXT NOT NULL,             -- file name under file-history/<session>/
    created_at  INTEGER NOT NULL
);
CREATE INDEX idx_home_file_versions_session ON home_file_versions(session_id, path);

CREATE TRIGGER trg_home_file_versions_session_delete AFTER DELETE ON sessions
BEGIN
    DELETE FROM home_file_versions WHERE session_id = OLD.id;
END;
