-- The latest user shell command ("!", session.shell) of each session, for
-- session.overview: a hub row of a session whose last run was a command
-- shows it as Claude Code's agents view shows a shell job (working with
-- its last output line, then done, failed with its exit code, or
-- stopped). One row per session; rows go with their session.
CREATE TABLE shell_jobs (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    shell_id   TEXT NOT NULL,
    command    TEXT NOT NULL,
    state      TEXT NOT NULL,
    exit_code  INTEGER NOT NULL DEFAULT 0,
    signal     TEXT NOT NULL DEFAULT '',
    last_line  TEXT NOT NULL DEFAULT '',
    started_at INTEGER NOT NULL,
    output_at  INTEGER NOT NULL DEFAULT 0,
    ended_at   INTEGER NOT NULL DEFAULT 0
);
