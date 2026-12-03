-- 0031_interactions_elicitation.sql — MCP elicitation interactions
-- (EXT-10). An MCP server's elicitation/create request becomes an
-- interaction of kind 'elicitation'. SQLite cannot change a CHECK
-- constraint in place, so the table is rebuilt with the wider kind list.
-- (The number leaves room for parallel branches; numbers are a set, see
-- migrate.go.)
CREATE TABLE interactions_new (
    id              TEXT PRIMARY KEY,
    session_id      TEXT NOT NULL,
    turn_id         TEXT NOT NULL DEFAULT '',
    call_id         TEXT NOT NULL DEFAULT '',
    kind            TEXT NOT NULL CHECK (kind IN ('question', 'plan', 'elicitation')),
    payload         TEXT NOT NULL DEFAULT '{}',
    state           TEXT NOT NULL CHECK (state IN ('PENDING', 'ANSWERED', 'CANCELLED', 'EXPIRED')),
    answer          TEXT NOT NULL DEFAULT '',
    answered_by     TEXT NOT NULL DEFAULT '',
    note            TEXT NOT NULL DEFAULT '',
    item_id         TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    resolved_at     INTEGER,
    expires_at      INTEGER
);
INSERT INTO interactions_new (id, session_id, turn_id, call_id, kind, payload, state, answer,
    answered_by, note, item_id, idempotency_key, created_at, resolved_at, expires_at)
SELECT id, session_id, turn_id, call_id, kind, payload, state, answer,
    answered_by, note, item_id, idempotency_key, created_at, resolved_at, expires_at
FROM interactions;
DROP TRIGGER IF EXISTS trg_interactions_session_delete;
DROP TABLE interactions;
ALTER TABLE interactions_new RENAME TO interactions;
CREATE INDEX idx_interactions_session ON interactions(session_id, created_at);
CREATE INDEX idx_interactions_state ON interactions(state);
CREATE TRIGGER trg_interactions_session_delete AFTER DELETE ON sessions
BEGIN
    DELETE FROM interactions WHERE session_id = OLD.id;
END;
