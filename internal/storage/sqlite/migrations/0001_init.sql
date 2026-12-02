-- 0001_init.sql — initial sxh control-plane schema.
-- All timestamps are INTEGER unix nanoseconds (UTC).
-- JSON documents are stored as TEXT.

CREATE TABLE sessions (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    workspace_path  TEXT NOT NULL,
    status          TEXT NOT NULL,
    current_turn_id TEXT NOT NULL DEFAULT '',
    config          TEXT NOT NULL DEFAULT '{}',
    metadata        TEXT NOT NULL DEFAULT '{}',
    version         INTEGER NOT NULL DEFAULT 1,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE INDEX idx_sessions_status ON sessions(status);
CREATE INDEX idx_sessions_updated ON sessions(updated_at);

CREATE TABLE turns (
    id           TEXT PRIMARY KEY,
    session_id   TEXT NOT NULL REFERENCES sessions(id),
    input        TEXT NOT NULL,
    status       TEXT NOT NULL,
    result       TEXT NOT NULL DEFAULT '',
    error        TEXT NOT NULL DEFAULT '',
    execution_id TEXT NOT NULL DEFAULT '',
    started_at   INTEGER,
    completed_at INTEGER,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    metadata     TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_turns_session ON turns(session_id, created_at);
CREATE INDEX idx_turns_status ON turns(status);

CREATE TABLE conversation_items (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id),
    turn_id    TEXT NOT NULL,
    type       TEXT NOT NULL,
    content    TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_items_session_seq ON conversation_items(session_id, seq);
CREATE INDEX idx_items_turn ON conversation_items(turn_id, seq);

-- Monotonic per-scope sequence allocation (events, conversation items).
-- Rows are created lazily; allocation always happens inside the caller's
-- transaction so SQLite's single-writer lock makes it concurrency safe.
CREATE TABLE sequences (
    scope TEXT PRIMARY KEY,
    last  INTEGER NOT NULL
);

CREATE TABLE events (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL,
    type        TEXT NOT NULL,
    version     INTEGER NOT NULL DEFAULT 1,
    sequence    INTEGER NOT NULL,
    occurred_at INTEGER NOT NULL,
    correlation TEXT NOT NULL DEFAULT '',
    causation   TEXT NOT NULL DEFAULT '',
    payload     TEXT NOT NULL DEFAULT '{}'
);
CREATE UNIQUE INDEX idx_events_session_seq ON events(session_id, sequence);
CREATE INDEX idx_events_session_type ON events(session_id, type);
CREATE INDEX idx_events_type ON events(type);

CREATE TABLE outbox (
    id              TEXT PRIMARY KEY,
    session_id      TEXT NOT NULL,
    event_id        TEXT NOT NULL REFERENCES events(id),
    status          TEXT NOT NULL DEFAULT 'pending',
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    delivered_at    INTEGER
);
CREATE INDEX idx_outbox_pending ON outbox(status, next_attempt_at);

CREATE TABLE workers (
    id               TEXT PRIMARY KEY,
    type             TEXT NOT NULL,
    status           TEXT NOT NULL,
    current_execution TEXT NOT NULL DEFAULT '',
    last_heartbeat   INTEGER,
    last_error       TEXT NOT NULL DEFAULT '',
    metadata         TEXT NOT NULL DEFAULT '{}',
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);
CREATE INDEX idx_workers_status ON workers(status);

CREATE TABLE worker_leases (
    id            TEXT PRIMARY KEY,
    execution_id  TEXT NOT NULL UNIQUE,
    worker_id     TEXT NOT NULL,
    fencing_token INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    heartbeat_at  INTEGER NOT NULL,
    created_at    INTEGER NOT NULL
);
CREATE INDEX idx_leases_expiry ON worker_leases(expires_at);

CREATE TABLE approvals (
    id             TEXT PRIMARY KEY,
    session_id     TEXT NOT NULL,
    turn_id        TEXT NOT NULL,
    tool           TEXT NOT NULL,
    operation      TEXT NOT NULL,
    resource       TEXT NOT NULL DEFAULT '',
    state          TEXT NOT NULL,
    requested_by   TEXT NOT NULL DEFAULT '',
    resolved_by    TEXT NOT NULL DEFAULT '',
    resolution_note TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    resolved_at    INTEGER,
    expires_at     INTEGER NOT NULL
);
CREATE INDEX idx_approvals_pending ON approvals(state, expires_at);
CREATE INDEX idx_approvals_session ON approvals(session_id, state);

CREATE TABLE attachments (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL REFERENCES sessions(id),
    client_id   TEXT NOT NULL,
    role        TEXT NOT NULL,
    attached_at INTEGER NOT NULL,
    detached_at INTEGER
);
CREATE INDEX idx_attachments_session ON attachments(session_id, client_id);

CREATE TABLE artifacts (
    id           TEXT PRIMARY KEY,
    session_id   TEXT NOT NULL,
    sha256       TEXT NOT NULL,
    size         INTEGER NOT NULL,
    content_type TEXT NOT NULL DEFAULT '',
    path         TEXT NOT NULL,
    created_at   INTEGER NOT NULL
);
CREATE INDEX idx_artifacts_session ON artifacts(session_id, created_at);
CREATE INDEX idx_artifacts_sha ON artifacts(sha256);

CREATE TABLE checkpoints (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    turn_id    TEXT NOT NULL,
    stage      TEXT NOT NULL,
    state      TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_checkpoints_turn ON checkpoints(turn_id, created_at);

CREATE TABLE idempotency_keys (
    scope      TEXT NOT NULL,
    key        TEXT NOT NULL,
    result     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (scope, key)
);

CREATE TABLE actors (
    id          TEXT PRIMARY KEY,
    kind        TEXT NOT NULL,
    state       TEXT NOT NULL,
    restarts    INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL
);
