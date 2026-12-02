-- 0005_workspace_trust.sql — workspace trust decisions (BE-A,
-- backend-audit D4). One row per canonical directory path a human decided
-- about; a decision covers the directory's subdirectories unless a nearer
-- decision exists.
CREATE TABLE workspace_trust (
    path       TEXT PRIMARY KEY,
    trusted    INTEGER NOT NULL,
    decided_by TEXT NOT NULL DEFAULT '',
    decided_at INTEGER NOT NULL
);
