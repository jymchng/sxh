-- 0012_schedules.sql — scheduled/loop turns and session goals (BE-E1).
-- Timestamps are INTEGER unix nanoseconds (UTC). Additive only. Rows go
-- with their session (ON DELETE CASCADE: session.delete).

CREATE TABLE schedules (
    id            TEXT PRIMARY KEY,
    session_id    TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    prompt        TEXT NOT NULL,
    kind          TEXT NOT NULL,              -- recurring | once
    cron          TEXT NOT NULL DEFAULT '',
    interval_ms   INTEGER NOT NULL DEFAULT 0,
    next_run_at   INTEGER,
    enabled       INTEGER NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL,              -- user | agent
    expires_at    INTEGER,
    max_runs      INTEGER NOT NULL DEFAULT 0, -- 0 = unlimited
    run_count     INTEGER NOT NULL DEFAULT 0,
    skipped_count INTEGER NOT NULL DEFAULT 0,
    last_run_at   INTEGER,
    last_turn_id  TEXT NOT NULL DEFAULT '',
    end_reason    TEXT NOT NULL DEFAULT '',   -- '' while live; completed | expired | failed
    end_detail    TEXT NOT NULL DEFAULT '',
    version       INTEGER NOT NULL DEFAULT 1,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    ended_at      INTEGER
);
CREATE INDEX idx_schedules_session ON schedules(session_id, created_at);
CREATE INDEX idx_schedules_due ON schedules(enabled, next_run_at);

CREATE TABLE goals (
    session_id     TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    condition      TEXT NOT NULL,
    max_iterations INTEGER NOT NULL,
    iterations     INTEGER NOT NULL DEFAULT 0,
    evaluations    INTEGER NOT NULL DEFAULT 0,
    set_by         TEXT NOT NULL DEFAULT '',
    last_reason    TEXT NOT NULL DEFAULT '',
    last_turn_id   TEXT NOT NULL DEFAULT '',
    version        INTEGER NOT NULL DEFAULT 1,
    set_at         INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);
