-- 0006_history.sql — rewind (soft-hidden items) and file pre-image
-- snapshots (BE-B). The session lineage columns used by fork were added by
-- migration 0002.

-- Rewind is in place with retained history: items after the boundary get
-- rewound_at (unix nanos) and the id of the rewind operation that hid
-- them. Nothing is deleted; session.unrewind clears both columns again.
ALTER TABLE conversation_items ADD COLUMN rewound_at INTEGER;
ALTER TABLE conversation_items ADD COLUMN rewind_id  TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_items_session_rewound ON conversation_items(session_id, rewound_at);

-- One row per (tool call, path) taken before a write tool runs. The
-- pre-image bytes live in the artifact store (deduplicated by sha256);
-- post_* describes the file right after the tool ran and is what restore
-- compares against to detect later changes.
CREATE TABLE file_snapshots (
    id           TEXT PRIMARY KEY,
    session_id   TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    turn_id      TEXT NOT NULL,
    call_id      TEXT NOT NULL DEFAULT '',
    tool         TEXT NOT NULL DEFAULT '',
    path         TEXT NOT NULL,                 -- workspace-relative, slash separated
    existed      INTEGER NOT NULL,              -- 1 when the file existed before the call
    artifact_id  TEXT NOT NULL DEFAULT '',      -- pre-image bytes ('' when !existed or skipped)
    sha256       TEXT NOT NULL DEFAULT '',      -- pre-image hash
    size         INTEGER NOT NULL DEFAULT 0,
    mode         INTEGER NOT NULL DEFAULT 0,    -- pre-image permission bits
    skipped      TEXT NOT NULL DEFAULT '',      -- why no pre-image was kept (too_large, not_regular, ...)
    post_state   TEXT NOT NULL DEFAULT '',      -- '' unknown | 'file' | 'absent'
    post_sha256  TEXT NOT NULL DEFAULT '',
    item_seq     INTEGER NOT NULL DEFAULT 0,    -- newest conversation seq when the snapshot was taken
    restored_at  INTEGER,                       -- set when a rewind consumed the row
    rewind_id    TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);
CREATE INDEX idx_file_snapshots_session ON file_snapshots(session_id, item_seq);
CREATE INDEX idx_file_snapshots_turn ON file_snapshots(turn_id);
