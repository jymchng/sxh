-- 0008_usage.sql — model usage and cost accounting (models/usage workstream).
--
-- One row per completed model call. cost_micro_usd is meaningful only
-- when priced=1 (a price list was configured for the model at call time);
-- unpriced calls keep 0 and are reported as "unpriced", never as free.
-- Rows go with their session (session.delete), so runtime.usage covers
-- the sessions that still exist.
CREATE TABLE usage_records (
    id                 TEXT PRIMARY KEY,
    session_id         TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    turn_id            TEXT NOT NULL DEFAULT '',
    iteration          INTEGER NOT NULL DEFAULT 0,
    provider           TEXT NOT NULL,
    model              TEXT NOT NULL,
    input_tokens       INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    duration_ms        INTEGER NOT NULL DEFAULT 0,
    priced             INTEGER NOT NULL DEFAULT 0,
    cost_micro_usd     INTEGER NOT NULL DEFAULT 0,
    stop_reason        TEXT NOT NULL DEFAULT '',
    created_at         INTEGER NOT NULL
);
CREATE INDEX idx_usage_session ON usage_records(session_id, created_at);
CREATE INDEX idx_usage_created ON usage_records(created_at);

-- Lines changed by file-writing tool calls. known=0 marks a successful
-- write whose line counts could not be derived (totals are then flagged
-- partial instead of being guessed).
CREATE TABLE usage_line_changes (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    turn_id    TEXT NOT NULL DEFAULT '',
    call_id    TEXT NOT NULL DEFAULT '',
    tool       TEXT NOT NULL,
    known      INTEGER NOT NULL DEFAULT 1,
    added      INTEGER NOT NULL DEFAULT 0,
    removed    INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_usage_lines_session ON usage_line_changes(session_id);
