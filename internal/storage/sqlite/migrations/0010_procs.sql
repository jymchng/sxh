-- 0010_procs.sql — managed background processes and monitors (BE-E1).
-- Timestamps are INTEGER unix nanoseconds (UTC). Additive only.

CREATE TABLE processes (
    id             TEXT PRIMARY KEY,
    session_id     TEXT NOT NULL REFERENCES sessions(id),
    turn_id        TEXT NOT NULL DEFAULT '',
    call_id        TEXT NOT NULL DEFAULT '',
    name           TEXT NOT NULL DEFAULT '',
    command        TEXT NOT NULL,
    cwd            TEXT NOT NULL,
    started_by     TEXT NOT NULL,             -- agent | user | monitor
    pid            INTEGER NOT NULL,
    pgid           INTEGER NOT NULL,
    start_ticks    INTEGER NOT NULL DEFAULT 0, -- kernel start time of pid (orphan check)
    status         TEXT NOT NULL,             -- running | exited | killed | lost
    exit_code      INTEGER,
    signal         TEXT NOT NULL DEFAULT '',
    detail         TEXT NOT NULL DEFAULT '',
    notify_on_exit INTEGER NOT NULL DEFAULT 0,
    promoted       INTEGER NOT NULL DEFAULT 0,
    log_path       TEXT NOT NULL,
    output_bytes   INTEGER NOT NULL DEFAULT 0,
    started_at     INTEGER NOT NULL,
    ended_at       INTEGER
);
CREATE INDEX idx_processes_session ON processes(session_id, started_at);
CREATE INDEX idx_processes_status ON processes(status);

CREATE TABLE monitors (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL REFERENCES sessions(id),
    turn_id     TEXT NOT NULL DEFAULT '',
    process_id  TEXT NOT NULL,
    command     TEXT NOT NULL DEFAULT '',     -- set for command-based monitors
    description TEXT NOT NULL,
    pattern     TEXT NOT NULL DEFAULT '',     -- optional RE2 line filter
    deadline_at INTEGER,
    state       TEXT NOT NULL,                -- active | ended | failed | stopped | expired
    end_reason  TEXT NOT NULL DEFAULT '',
    end_detail  TEXT NOT NULL DEFAULT '',
    fired_count INTEGER NOT NULL DEFAULT 0,
    line_count  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    ended_at    INTEGER
);
CREATE INDEX idx_monitors_session ON monitors(session_id, created_at);
CREATE INDEX idx_monitors_state ON monitors(state);
