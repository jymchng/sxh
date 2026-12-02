-- Workspace area (BE-D1). Rows go with their session (session.delete).

-- Outcomes of user shell commands that finished while a turn was active.
-- The conversation item is appended when that turn ends (or at the next
-- turn start, or during startup recovery), so it never lands between a
-- tool call and its result.
CREATE TABLE pending_shell_items (
    item_id    TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    content    TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_pending_shell_session ON pending_shell_items(session_id, created_at);

-- On-demand instruction files (path-scoped rules, nested instruction
-- files) activated for a session. Durable so they stay loaded after
-- compaction and daemon restart.
CREATE TABLE instruction_activations (
    session_id   TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    path         TEXT NOT NULL,
    activated_at INTEGER NOT NULL,
    PRIMARY KEY (session_id, path)
);
